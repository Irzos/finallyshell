package filedrag

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"structs"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"golang.org/x/sys/unix"
)

const Available = true
const NeedsDeferredStart = false

type point struct {
	_    structs.HostLayout
	X, Y float64
}

type rect struct {
	_      structs.HostLayout
	Origin point
	Size   point
}

type filePromise struct {
	entry   Entry
	source  Source
	staging *staging
}

var (
	promiseClass objc.Class
	sessionClass objc.Class
	initMacDrag  = sync.OnceValue(registerPromiseClasses)
	promises     sync.Map // Objective-C delegate -> filePromise
	sessions     sync.Map // Objective-C drag source -> completion
	associate    func(objc.ID, uintptr, objc.ID, uintptr)
	setFrame     func(objc.ID, objc.SEL, rect, objc.ID)
)

func sel(name string) objc.SEL { return objc.RegisterName(name) }
func macString(s string) objc.ID {
	return objc.ID(objc.GetClass("NSString")).Send(sel("stringWithUTF8String:"), s)
}

func registerPromiseClasses() error {
	runtimeLib, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return err
	}
	purego.RegisterLibFunc(&associate, runtimeLib, "objc_setAssociatedObject")
	purego.RegisterLibFunc(&setFrame, runtimeLib, "objc_msgSend")

	promiseClass, err = objc.RegisterClass("FinallyshellFilePromiseDelegate", objc.GetClass("NSObject"),
		[]*objc.Protocol{objc.GetProtocol("NSFilePromiseProviderDelegate")}, nil, []objc.MethodDef{
			{Cmd: sel("filePromiseProvider:fileNameForType:"), Fn: func(self objc.ID, _ objc.SEL, _, _ objc.ID) objc.ID {
				promise, ok := promises.Load(self)
				if !ok {
					return 0
				}
				return macString(promise.(*filePromise).entry.Name)
			}},
			{Cmd: sel("filePromiseProvider:writePromiseToURL:completionHandler:"), Fn: writePromise},
			{Cmd: sel("dealloc"), Fn: func(self objc.ID, _ objc.SEL) {
				promises.Delete(self)
				self.SendSuper(sel("dealloc"))
			}},
		})
	if err != nil {
		return err
	}
	sessionClass, err = objc.RegisterClass("FinallyshellFileDragSource", objc.GetClass("NSObject"),
		[]*objc.Protocol{objc.GetProtocol("NSDraggingSource")}, nil, []objc.MethodDef{
			{Cmd: sel("draggingSession:sourceOperationMaskForDraggingContext:"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID, context uintptr) uintptr {
				if context == 0 { // NSDraggingContextOutsideApplication
					return 1 // NSDragOperationCopy
				}
				return 0
			}},
			{Cmd: sel("draggingSession:endedAtPoint:operation:"), Fn: func(self objc.ID, _ objc.SEL, _ objc.ID, _ point, _ uintptr) {
				if done, ok := sessions.LoadAndDelete(self); ok {
					done.(func(error))(nil)
					self.Send(sel("autorelease"))
				}
			}},
		})
	return err
}

func Start(window uintptr, source Source) error {
	if window == 0 || len(source.Entries) == 0 {
		return os.ErrClosed
	}
	if err := initMacDrag(); err != nil {
		return err
	}
	app := objc.ID(objc.GetClass("NSApplication")).Send(sel("sharedApplication"))
	event := app.Send(sel("currentEvent"))
	if event == 0 || event.Send(sel("type")) != 6 { // NSEventTypeLeftMouseDragged
		source.Done(nil)
		return nil
	}
	view := objc.ID(window).Send(sel("contentView"))
	origin := objc.Send[point](event, sel("locationInWindow"))
	origin = objc.Send[point](view, sel("convertPoint:fromView:"), origin, objc.ID(0))
	items := objc.ID(objc.GetClass("NSMutableArray")).Send(sel("array"))
	image := objc.ID(objc.GetClass("NSImage")).Send(sel("imageNamed:"), macString("NSMultipleDocuments"))
	staged := newStaging()
	for i, entry := range source.Entries {
		delegate := objc.ID(promiseClass).Send(sel("new"))
		promises.Store(delegate, &filePromise{entry: entry, source: source, staging: staged})
		uti := "public.data"
		if entry.Directory {
			uti = "public.folder"
		}
		provider := objc.ID(objc.GetClass("NSFilePromiseProvider")).Send(sel("alloc")).
			Send(sel("initWithFileType:delegate:"), macString(uti), delegate)
		if provider == 0 {
			delegate.Send(sel("release"))
			return errors.New("could not create a file promise")
		}
		// NSFilePromiseProvider's delegate property is weak. Keep its Go
		// state alive for as long as Finder can ask this provider to write.
		associate(provider, uintptr(sel("finallyshellFilePromiseDelegate")), delegate, 1)
		delegate.Send(sel("release"))
		item := objc.ID(objc.GetClass("NSDraggingItem")).Send(sel("alloc")).Send(sel("initWithPasteboardWriter:"), provider)
		provider.Send(sel("release"))
		offset := float64(i%5)*3 - 16
		setFrame(item, sel("setDraggingFrame:contents:"),
			rect{Origin: point{X: origin.X + offset, Y: origin.Y + offset}, Size: point{X: 32, Y: 32}}, image)
		items.Send(sel("addObject:"), item)
		item.Send(sel("release"))
	}
	dragSource := objc.ID(sessionClass).Send(sel("new"))
	sessions.Store(dragSource, source.Done)
	drag := view.Send(sel("beginDraggingSessionWithItems:event:source:"), items, event, dragSource)
	if drag == 0 {
		sessions.Delete(dragSource)
		dragSource.Send(sel("release"))
		return errors.New("could not start the file drag")
	}
	return nil
}

func writePromise(delegate objc.ID, _ objc.SEL, _ objc.ID, url objc.ID, completion objc.Block) {
	value, ok := promises.Load(delegate)
	if !ok {
		callPromiseReply(completion, macFileError(os.ErrClosed))
		return
	}
	promise := value.(*filePromise)
	reply := completion.Copy()
	url.Send(sel("retain"))
	promise.staging.prepare(promise.source)
	go func() {
		<-promise.staging.done
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(sel("new"))
		defer pool.Send(sel("drain"))
		defer url.Send(sel("release"))
		defer reply.Release()
		err := promise.staging.err
		if err == nil {
			err = coordinateFileWrite(url, filepath.Join(promise.staging.dir, promise.entry.Name))
		}
		callPromiseReply(reply, macFileError(err))
	}()
}

func callPromiseReply(block objc.Block, err objc.ID) {
	// A platform block's third pointer is its invoke function.
	layout := *(**[3]uintptr)(unsafe.Pointer(&block))
	purego.SyscallN(layout[2], uintptr(block), uintptr(err))
}

func macFileError(err error) objc.ID {
	if err == nil {
		return 0
	}
	info := objc.ID(objc.GetClass("NSDictionary")).Send(sel("dictionaryWithObject:forKey:"),
		macString(err.Error()), macString("NSLocalizedDescription"))
	return objc.ID(objc.GetClass("NSError")).Send(sel("errorWithDomain:code:userInfo:"),
		macString("dev.finallyshell.file-drag"), 1, info)
}

func coordinateFileWrite(url objc.ID, src string) error {
	coordinator := objc.ID(objc.GetClass("NSFileCoordinator")).Send(sel("alloc")).
		Send(sel("initWithFilePresenter:"), objc.ID(0))
	defer coordinator.Send(sel("release"))
	var err error
	var nativeErr objc.ID
	writer := objc.NewBlock(func(_ objc.Block, destination objc.ID) {
		path := objc.Send[string](destination, sel("fileSystemRepresentation"))
		err = installPromisedFile(src, path)
	})
	defer writer.Release()
	coordinator.Send(sel("coordinateWritingItemAtURL:options:error:byAccessor:"), url, uintptr(0),
		uintptr(unsafe.Pointer(&nativeErr)), writer)
	if nativeErr != 0 {
		detail := objc.Send[string](nativeErr.Send(sel("localizedDescription")), sel("UTF8String"))
		return fmt.Errorf("could not coordinate the destination file: %s", detail)
	}
	return err
}

// Copy into a temporary sibling first and publish atomically. The target
// can be on a different volume from the original download's staging area.
func installPromisedFile(src, dst string) error {
	if !filepath.IsAbs(dst) {
		return os.ErrInvalid
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dst), ".finallyshell-drop-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	staged := filepath.Join(tmp, "item")
	manager := objc.ID(objc.GetClass("NSFileManager")).Send(sel("defaultManager"))
	var copyErr objc.ID
	if manager.Send(sel("copyItemAtPath:toPath:error:"), macString(src), macString(staged),
		uintptr(unsafe.Pointer(&copyErr))) == 0 {
		if copyErr != 0 {
			return errors.New(objc.Send[string](copyErr.Send(sel("localizedDescription")), sel("UTF8String")))
		}
		return errors.New("could not copy the downloaded file")
	}
	if err := unix.RenamexNp(staged, dst, unix.RENAME_EXCL); err != nil {
		return &os.PathError{Op: "rename", Path: dst, Err: err}
	}
	return nil
}
