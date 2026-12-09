package filedrag

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

func TestFilePromiseWritesRequestedDestination(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
		t.Fatal(err)
	}
	if err := initMacDrag(); err != nil {
		t.Fatal(err)
	}
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(sel("new"))
	defer pool.Send(sel("drain"))

	staged, dest := t.TempDir(), t.TempDir()
	sourceDir := filepath.Join(staged, "remote")
	if err := os.MkdirAll(filepath.Join(sourceDir, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "content.txt"), []byte("from SFTP"), 0o644); err != nil {
		t.Fatal(err)
	}
	stages := 0
	delegate := objc.ID(promiseClass).Send(sel("new"))
	defer delegate.Send(sel("release"))
	promises.Store(delegate, &filePromise{
		entry:   Entry{Name: "remote", Directory: true},
		staging: newStaging(),
		source: Source{Stage: func(done func(string, error)) {
			stages++
			done(staged, nil)
		}},
	})
	provider := objc.ID(objc.GetClass("NSFilePromiseProvider")).Send(sel("alloc")).
		Send(sel("initWithFileType:delegate:"), macString("public.folder"), delegate)
	defer provider.Send(sel("release"))
	name := delegate.Send(sel("filePromiseProvider:fileNameForType:"), provider, macString("public.folder"))
	if got := objc.Send[string](name, sel("UTF8String")); got != "remote" || stages != 0 {
		t.Fatalf("promise name = %q, staged %d times", got, stages)
	}

	requested := filepath.Join(dest, "remote renamed by Finder")
	url := objc.ID(objc.GetClass("NSURL")).Send(sel("fileURLWithPath:"), macString(requested))
	responses := make(chan string, 1)
	reply := objc.NewBlock(func(_ objc.Block, err objc.ID) {
		detail := ""
		if err != 0 {
			detail = objc.Send[string](err.Send(sel("localizedDescription")), sel("UTF8String"))
		}
		responses <- detail
	})
	defer reply.Release()
	delegate.Send(sel("filePromiseProvider:writePromiseToURL:completionHandler:"), provider, url, reply)
	select {
	case err := <-responses:
		if err != "" {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("AppKit file promise did not call its completion handler")
	}
	if b, err := os.ReadFile(filepath.Join(requested, "content.txt")); err != nil || string(b) != "from SFTP" {
		t.Fatalf("destination content = %q, error = %v", b, err)
	}
	if info, err := os.Stat(filepath.Join(requested, "empty")); err != nil || !info.IsDir() {
		t.Fatalf("empty directory was lost: %v", err)
	}
	if stages != 1 {
		t.Fatalf("staged %d times after AppKit's write request", stages)
	}
}
