package filedrag

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"unsafe"
)

func TestOLEFileContentsWaitsForRelease(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := initWinDrag(); err != nil {
		t.Fatal(err)
	}
	if hr, _, _ := oleInit.Call(0); int32(hr) < 0 {
		t.Fatalf("OleInitialize = %#x", hr)
	}
	defer oleUninit.Call()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "report.txt"), []byte("after the drop"), 0o644); err != nil {
		t.Fatal(err)
	}
	staged := 0
	d := &windowsDrag{
		ctx: context.Background(),
		source: Source{
			Entries: []Entry{{Name: "report.txt", Size: 14}},
			Stage: func(done func(string, error)) {
				staged++
				done(dir, nil)
			},
		},
		staging: newStaging(),
	}
	var m stgMedium
	descriptor := formatEtc{format: descriptors, aspect: 1, index: -1, medium: memHandle}
	if hr := d.getData(descriptor, &m); hr != ok {
		t.Fatalf("describing the drag failed: %#x", hr)
	}
	releaseMedium := ole32.NewProc("ReleaseStgMedium")
	releaseMedium.Call(uintptr(unsafe.Pointer(&m)))
	file := formatEtc{format: contents, aspect: 1, index: 0, medium: fileStream}
	if hr := d.getData(file, &m); hr != badFormat || staged != 0 {
		t.Fatalf("pre-release FileContents = %#x, staged %d times", hr, staged)
	}

	d.released = true
	for range 2 {
		if hr := d.getData(file, &m); hr != ok || m.medium != fileStream {
			t.Fatalf("post-release FileContents = %#x, stream type = %d", hr, m.medium)
		}
		var buf [14]byte
		var n uint32
		vtable := *ptr[*[4]uintptr](m.handle)
		hr, _, _ := syscall.SyscallN(vtable[3], m.handle, uintptr(unsafe.Pointer(&buf[0])),
			uintptr(len(buf)), uintptr(unsafe.Pointer(&n))) // IStream::Read
		releaseMedium.Call(uintptr(unsafe.Pointer(&m)))
		if int32(hr) < 0 || n != uint32(len(buf)) || string(buf[:]) != "after the drop" {
			t.Fatalf("IStream::Read = %#x, %d bytes: %q", hr, n, buf)
		}
	}
	if staged != 1 {
		t.Fatalf("the same drop started %d downloads", staged)
	}
}
