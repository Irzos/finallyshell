package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"finallyshell/locales"

	"github.com/egoist/mygo/ui"
)

func fileDownloadHandleCenter(t *testing.T, tt *ui.Tester, name string) (float32, float32) {
	t.Helper()
	row, ok := tt.AccessByRole(ui.RoleRow, name)
	if !ok {
		t.Fatalf("no table row %q", name)
	}
	for _, control := range tt.AccessAll() {
		r := control.Bounds
		x, y := r.X+r.W/2, r.Y+r.H/2
		if control.Name == locales.DragDownload() && rectHas(row.Bounds, ui.Point{X: x, Y: y}) {
			return x, y
		}
	}
	t.Fatalf("no download drag handle for %q", name)
	return 0, 0
}

func TestFileDragDownloadStartsAfterDrop(t *testing.T) {
	a, p, tt, s, remote := newSearchFixture(t)
	if err := os.Mkdir(filepath.Join(remote, "src", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	tt.ClickAt(rowCenter(t, tt, "alpha.txt"))
	x, y := rowCenter(t, tt, "src")
	tt.ClickAtWith(ui.Cmd, x, y)
	tt.SetClipboard("existing clipboard")
	x, y = fileDownloadHandleCenter(t, tt, "alpha.txt")
	tt.Press(x, y)
	if p.dragSource != nil {
		t.Fatal("a press alone started a drag")
	}
	tt.Move(x+8, y)
	drag := p.dragSource
	if drag == nil || len(drag.Entries) != 2 || len(a.transfers.jobs) != 0 {
		t.Fatal("the gesture should offer the selection without downloading it")
	}
	entries, err := drag.Describe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name)
	}
	if !slices.Equal(names, []string{"src", "src/empty", "src/main.go", "alpha.txt"}) || len(a.transfers.jobs) != 0 {
		t.Fatalf("describing the selection returned %v and queued %d jobs", names, len(a.transfers.jobs))
	}
	// Finder can request writing after the native drag has ended.
	drag.Done(nil)
	p.until(t, "the drag to end", func() bool { return a.fileDrag == nil })
	var dir string
	var stageErr error
	accepted := false
	drag.Stage(func(root string, err error) { dir, stageErr, accepted = root, err, true })
	p.until(t, "the dropped files", func() bool { return accepted })
	if stageErr != nil || len(a.transfers.jobs) != 1 {
		t.Fatalf("staging after drop: %v, %d jobs", stageErr, len(a.transfers.jobs))
	}
	job := a.transfers.jobs[0]
	if job.state != transferDone || job.done != job.total || job.done == 0 {
		t.Fatalf("download state = %v, progress = %d/%d", job.state, job.done, job.total)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "src", "main.go")); err != nil || string(got) != "package main\n" {
		t.Fatalf("staged file content = %q, error = %v", got, err)
	}
	if info, err := os.Stat(filepath.Join(dir, "src", "empty")); err != nil || !info.IsDir() {
		t.Fatalf("empty remote directory was not staged: %v", err)
	}
	if tt.Clipboard() != "existing clipboard" || len(s.files.chosenNames()) != 2 {
		t.Fatal("the drag changed the clipboard or selection")
	}
}

func TestFileDragDownloadCancelBeforeDrop(t *testing.T) {
	a, p, tt, _, _ := newSearchFixture(t)
	x, y := fileDownloadHandleCenter(t, tt, "alpha.txt")
	tt.Press(x, y)
	tt.Move(x+8, y)
	if p.dragSource == nil {
		t.Fatal("the native drag did not start")
	}
	p.dragSource.Done(nil)
	p.until(t, "canceled drag", func() bool { return a.fileDrag == nil })
	tt.Release(x+8, y)
	if len(a.transfers.jobs) != 0 || a.transfers.clipboardRoot != "" {
		t.Fatal("a canceled drag started a download")
	}
}
