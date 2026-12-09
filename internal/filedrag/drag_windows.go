package filedrag

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

const Available = true
const NeedsDeferredStart = true

const (
	ok             = 0
	noInterface    = 0x80004002
	notImplemented = 0x80004001
	failed         = 0x80004005
	badFormat      = 0x80040064
	dragDrop       = 0x00040100
	dragCancel     = 0x00040101
	dragCursors    = 0x00040102
	memHandle      = 1
	fileStream     = 4
)

var (
	ole32   = syscall.NewLazyDLL("ole32.dll")
	shell32 = syscall.NewLazyDLL("shell32.dll")
	shlwapi = syscall.NewLazyDLL("shlwapi.dll")
	kernel  = syscall.NewLazyDLL("kernel32.dll")
	user    = syscall.NewLazyDLL("user32.dll")

	oleInit         = ole32.NewProc("OleInitialize")
	oleUninit       = ole32.NewProc("OleUninitialize")
	doDragDrop      = ole32.NewProc("DoDragDrop")
	enumFormats     = shell32.NewProc("SHCreateStdEnumFmtEtc")
	openStream      = shlwapi.NewProc("SHCreateStreamOnFileEx")
	globalAlloc     = kernel.NewProc("GlobalAlloc")
	globalLock      = kernel.NewProc("GlobalLock")
	globalUnlock    = kernel.NewProc("GlobalUnlock")
	globalFree      = kernel.NewProc("GlobalFree")
	registerFormat  = user.NewProc("RegisterClipboardFormatW")
	releaseCapture  = user.NewProc("ReleaseCapture")
	getAsyncKey     = user.NewProc("GetAsyncKeyState")
	waitMessage     = user.NewProc("MsgWaitForMultipleObjectsEx")
	peekMessage     = user.NewProc("PeekMessageW")
	translate       = user.NewProc("TranslateMessage")
	dispatch        = user.NewProc("DispatchMessageW")
	postQuit        = user.NewProc("PostQuitMessage")
	descriptors     uint16
	contents        uint16
	inDragLoop      uint16
	dataMethods     [12]uintptr
	sourceMethods   [5]uintptr
	winDragObjects  sync.Map
	winDragPointers sync.Map
	initWinDrag     = sync.OnceValue(initOLEDrag)
)

type guid struct {
	a    uint32
	b, c uint16
	d    [8]byte
}

var (
	iidUnknown = guid{d: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidData    = guid{a: 0x10e, d: iidUnknown.d}
	iidDrop    = guid{a: 0x121, d: iidUnknown.d}
)

type formatEtc struct {
	format uint16
	device uintptr
	aspect uint32
	index  int32
	medium uint32
}

type stgMedium struct {
	medium  uint32
	handle  uintptr
	release uintptr
}

type windowsDrag struct {
	vtable    *[12]uintptr
	refs      atomic.Int32
	source    Source
	ctx       context.Context
	cancel    context.CancelFunc
	listReady chan struct{}
	entries   []Entry
	listErr   error
	released  bool
	staging   *staging
	err       error
}

type windowsDropSource struct {
	vtable *[5]uintptr
	refs   atomic.Int32
	drag   *windowsDrag
}

func ptr[T any](p uintptr) *T { return (*T)(*(*unsafe.Pointer)(unsafe.Pointer(&p))) }

func fromData(p uintptr) *windowsDrag {
	v, _ := winDragObjects.Load(p)
	return v.(*windowsDrag)
}

func fromSource(p uintptr) *windowsDropSource {
	v, _ := winDragPointers.Load(p)
	return v.(*windowsDropSource)
}

func queryInterface(self, id, out uintptr, want guid, refs *atomic.Int32) uintptr {
	*ptr[uintptr](out) = 0
	if got := *ptr[guid](id); got != want && got != iidUnknown {
		return noInterface
	}
	refs.Add(1)
	*ptr[uintptr](out) = self
	return ok
}

func releaseInterface(self uintptr, objects *sync.Map, refs *atomic.Int32) uintptr {
	n := refs.Add(-1)
	if n == 0 {
		objects.Delete(self)
	}
	return uintptr(n)
}

func initOLEDrag() error {
	if err := enumFormats.Find(); err != nil {
		return err
	}
	if err := openStream.Find(); err != nil {
		return err
	}
	formats := map[string]*uint16{
		"FileGroupDescriptorW": &descriptors,
		"FileContents":         &contents,
		"InShellDragLoop":      &inDragLoop,
	}
	for name, format := range formats {
		n, _ := syscall.UTF16PtrFromString(name)
		v, _, err := registerFormat.Call(uintptr(unsafe.Pointer(n)))
		if v == 0 {
			return fmt.Errorf("register %s: %w", name, err)
		}
		*format = uint16(v)
	}
	dataMethods = [12]uintptr{
		syscall.NewCallback(func(self, iid, out uintptr) uintptr {
			return queryInterface(self, iid, out, iidData, &fromData(self).refs)
		}),
		syscall.NewCallback(func(self uintptr) uintptr { return uintptr(fromData(self).refs.Add(1)) }),
		syscall.NewCallback(func(self uintptr) uintptr {
			d := fromData(self)
			n := releaseInterface(self, &winDragObjects, &d.refs)
			if n == 0 {
				d.cancel()
			}
			return n
		}),
		syscall.NewCallback(func(self, format, medium uintptr) uintptr {
			return fromData(self).getData(*ptr[formatEtc](format), ptr[stgMedium](medium))
		}),
		syscall.NewCallback(func(_, _, _ uintptr) uintptr { return notImplemented }), // GetDataHere
		syscall.NewCallback(func(_, format uintptr) uintptr { return queryFormat(*ptr[formatEtc](format)) }),
		syscall.NewCallback(func(_, _, out uintptr) uintptr {
			ptr[formatEtc](out).device = 0
			return notImplemented
		}),
		syscall.NewCallback(func(_, _, _, _ uintptr) uintptr { return notImplemented }), // SetData
		syscall.NewCallback(func(_, direction, out uintptr) uintptr {
			*ptr[uintptr](out) = 0
			if direction != 1 {
				return notImplemented
			}
			formats := [...]formatEtc{
				{format: descriptors, aspect: 1, index: -1, medium: memHandle},
				{format: contents, aspect: 1, index: -1, medium: fileStream},
				{format: inDragLoop, aspect: 1, index: -1, medium: memHandle},
			}
			hr, _, _ := enumFormats.Call(uintptr(len(formats)), uintptr(unsafe.Pointer(&formats[0])), out)
			return hr
		}),
		syscall.NewCallback(func(_, _, _, _, _ uintptr) uintptr { return notImplemented }),
		syscall.NewCallback(func(_, _ uintptr) uintptr { return notImplemented }),
		syscall.NewCallback(func(_, _ uintptr) uintptr { return notImplemented }),
	}
	sourceMethods = [5]uintptr{
		syscall.NewCallback(func(self, iid, out uintptr) uintptr {
			return queryInterface(self, iid, out, iidDrop, &fromSource(self).refs)
		}),
		syscall.NewCallback(func(self uintptr) uintptr { return uintptr(fromSource(self).refs.Add(1)) }),
		syscall.NewCallback(func(self uintptr) uintptr { return releaseInterface(self, &winDragPointers, &fromSource(self).refs) }),
		syscall.NewCallback(func(self, escape, keys uintptr) uintptr {
			if escape != 0 {
				return dragCancel
			}
			if keys&1 == 0 { // MK_LBUTTON
				fromSource(self).drag.released = true
				return dragDrop
			}
			return ok
		}),
		syscall.NewCallback(func(_, _ uintptr) uintptr { return dragCursors }),
	}
	return nil
}

func queryFormat(f formatEtc) uintptr {
	if f.aspect != 1 || f.device != 0 {
		return badFormat
	}
	switch f.format {
	case descriptors, inDragLoop:
		if f.index == -1 && f.medium&memHandle != 0 {
			return ok
		}
	case contents:
		if f.index >= -1 && f.medium&fileStream != 0 {
			return ok
		}
	}
	return badFormat
}

func (d *windowsDrag) list() error {
	if d.listReady == nil {
		d.listReady = make(chan struct{})
		if slices.ContainsFunc(d.source.Entries, func(e Entry) bool { return e.Directory }) {
			go func() {
				d.entries, d.listErr = d.source.Describe(d.ctx)
				close(d.listReady)
			}()
		} else {
			d.entries = d.source.Entries
			close(d.listReady)
		}
	}
	if !pumpOLEUntil(d.listReady) {
		return context.Canceled
	}
	return d.listErr
}

func (d *windowsDrag) getData(f formatEtc, medium *stgMedium) uintptr {
	*medium = stgMedium{}
	if queryFormat(f) != ok || f.format == contents && !d.released {
		return badFormat
	}
	if f.format == inDragLoop {
		var value [4]byte
		if !d.released {
			binary.LittleEndian.PutUint32(value[:], 1)
		}
		return setGlobalData(medium, value[:])
	}
	if err := d.list(); err != nil {
		d.err = err
		return failed
	}
	if f.format == descriptors {
		b, err := windowsDescriptors(d.entries)
		if err != nil {
			d.err = err
			return failed
		}
		return setGlobalData(medium, b)
	}
	if f.index < 0 || int(f.index) >= len(d.entries) || d.entries[f.index].Directory {
		return badFormat
	}
	d.staging.prepare(d.source)
	if !pumpOLEUntil(d.staging.done) {
		return failed
	}
	if d.staging.err != nil {
		// The canceled or failed transfer is already visible in the queue.
		return failed
	}
	name := filepath.Join(d.staging.dir, filepath.FromSlash(d.entries[f.index].Name))
	path, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		d.err = err
		return failed
	}
	var stream uintptr
	hr, _, _ := openStream.Call(uintptr(unsafe.Pointer(path)), 0x40, 0, 0, 0,
		uintptr(unsafe.Pointer(&stream))) // STGM_READ | STGM_SHARE_DENY_NONE
	if int32(hr) < 0 || stream == 0 {
		d.err = fmt.Errorf("open %s for Explorer: HRESULT 0x%08x", name, uint32(hr))
		return failed
	}
	*medium = stgMedium{medium: fileStream, handle: stream}
	return ok
}

func setGlobalData(medium *stgMedium, b []byte) uintptr {
	h, _, _ := globalAlloc.Call(2, uintptr(len(b))) // GMEM_MOVEABLE
	if h == 0 {
		return failed
	}
	p, _, _ := globalLock.Call(h)
	if p == 0 {
		globalFree.Call(h)
		return failed
	}
	copy(unsafe.Slice(ptr[byte](p), len(b)), b)
	globalUnlock.Call(h)
	*medium = stgMedium{medium: memHandle, handle: h}
	return ok
}

type winMessage struct {
	window         uintptr
	message        uint32
	wparam, lparam uintptr
	time           uint32
	x, y           int32
	private        uint32
}

// OLE may ask for a stream on the UI thread. Dispatch pending messages
// while the SFTP queue works, so transfer progress and cancel still work.
func pumpOLEUntil(done <-chan struct{}) bool {
	for {
		select {
		case <-done:
			return true
		default:
		}
		waitMessage.Call(0, 0, 25, 0x04ff, 4) // QS_ALLINPUT | MWMO_INPUTAVAILABLE
		var m winMessage
		for {
			n, _, _ := peekMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1)
			if n == 0 {
				break
			}
			if m.message == 0x12 { // WM_QUIT
				postQuit.Call(m.wparam)
				return false
			}
			translate.Call(uintptr(unsafe.Pointer(&m)))
			dispatch.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
}

func Start(window uintptr, source Source) error {
	if window == 0 {
		return os.ErrClosed
	}
	keys, _, _ := getAsyncKey.Call(1) // VK_LBUTTON
	if keys&0x8000 == 0 {
		source.Done(nil)
		return nil
	}
	if err := initWinDrag(); err != nil {
		return err
	}
	hr, _, _ := oleInit.Call(0)
	if int32(hr) < 0 {
		return fmt.Errorf("initialize OLE file drag: HRESULT 0x%08x", uint32(hr))
	}
	defer oleUninit.Call()
	ctx, cancel := context.WithCancel(context.Background())
	d := &windowsDrag{vtable: &dataMethods, source: source, ctx: ctx, cancel: cancel, staging: newStaging()}
	p := &windowsDropSource{vtable: &sourceMethods, drag: d}
	d.refs.Store(1)
	p.refs.Store(1)
	hData, hSource := uintptr(unsafe.Pointer(d)), uintptr(unsafe.Pointer(p))
	winDragObjects.Store(hData, d)
	winDragPointers.Store(hSource, p)
	defer func() {
		if releaseInterface(hData, &winDragObjects, &d.refs) == 0 {
			cancel()
		}
	}()
	defer releaseInterface(hSource, &winDragPointers, &p.refs)
	releaseCapture.Call()
	var effect uint32
	hr, _, _ = doDragDrop.Call(hData, hSource, 1, uintptr(unsafe.Pointer(&effect))) // DROPEFFECT_COPY
	if int32(hr) < 0 {
		return fmt.Errorf("Windows file drag: HRESULT 0x%08x", uint32(hr))
	}
	if d.err != nil && !errors.Is(d.err, context.Canceled) {
		return d.err
	}
	source.Done(nil)
	return nil
}
