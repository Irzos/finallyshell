package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"finallyshell/locales"

	"github.com/egoist/mygo/transfer"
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

func TestFileDragDownloadSelection(t *testing.T) {
	a, p, tt, s, remote := newSearchFixture(t)
	if err := os.Mkdir(filepath.Join(remote, "src", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	tt.ClickAt(rowCenter(t, tt, "alpha.txt"))
	x, y := rowCenter(t, tt, "src")
	tt.ClickAtWith(ui.Cmd, x, y)
	if len(s.files.chosenNames()) != 2 {
		t.Fatalf("selected files = %v", s.files.chosenNames())
	}
	tt.SetClipboard("existing clipboard")
	x, y = fileDownloadHandleCenter(t, tt, "alpha.txt")
	tt.Press(x, y)
	if len(a.transfers.jobs) != 0 {
		t.Fatal("pressing the handle without dragging started a transfer")
	}
	tt.Move(x+8, y)
	if len(a.transfers.jobs) != 1 || a.fileDrag == nil {
		t.Fatal("dragging the handle did not queue preparation")
	}
	d := a.fileDrag
	p.until(t, "the drag's local files", d.job.finished)
	if d.job.state != transferDone || d.job.done != d.job.total {
		t.Fatalf("preparation state = %v, bytes = %d/%d, error = %v", d.job.state, d.job.done, d.job.total, d.job.err)
	}
	tt.Frame()
	if !tt.HasText(locales.DragDownloadReady()) || d.native {
		t.Fatal("the held gesture did not reach the ready state")
	}
	staged := d.dir
	paths, err := d.data.Files()
	if err != nil || !slices.Equal(paths, []string{filepath.Join(staged, "src"), filepath.Join(staged, "alpha.txt")}) {
		t.Fatalf("offered paths = %q, error = %v", paths, err)
	}
	if info, err := os.Stat(filepath.Join(staged, "src", "empty")); err != nil || !info.IsDir() {
		t.Fatalf("empty remote directory was not staged: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(staged, "src", "main.go")); err != nil || string(got) != "package main\n" {
		t.Fatalf("staged file content = %q, error = %v", got, err)
	}
	tt.Move(x+16, y)
	if a.fileDrag != d || !d.native {
		t.Fatal("continuing the original gesture did not start a native drag")
	}
	if got := tt.Clipboard(); got != "existing clipboard" {
		t.Fatalf("dragging changed the clipboard to %q", got)
	}
	if !a.transfers.isDragDownloadFile(paths[0]) || len(s.files.chosenNames()) != 2 {
		t.Fatal("the export lost its source identity or changed the selection")
	}
	got, err := os.ReadFile(filepath.Join(staged, "alpha.txt"))
	if err != nil || string(got) != strings.Repeat("a", 300) {
		t.Fatalf("staged alpha.txt has %d bytes, error = %v", len(got), err)
	}
	a.finishFileDownloadDrag(d, transfer.Result{Operation: transfer.Copy})
	tt.Key(ui.Modifiers(0), ui.KeyEscape) // end the tester's native session
	if _, err := os.Stat(paths[0]); err != nil {
		t.Fatalf("the file manager's source did not survive completion: %v", err)
	}
	x, y = tableRowCenter(t, tt, "alpha.txt")
	tt.DropFiles(x, y, paths[1])
	if len(a.transfers.jobs) != 1 {
		t.Fatal("dropping the temporary file back into the app queued an upload")
	}
}

func TestFileDragDownloadCancel(t *testing.T) {
	a, p, tt, _, _ := newSearchFixture(t)
	x, y := fileDownloadHandleCenter(t, tt, "alpha.txt")
	tt.Press(x, y)
	tt.Move(x+8, y)
	d := a.fileDrag
	if d == nil || d.job.id == 0 {
		t.Fatal("preparation did not start")
	}
	dir := d.job.copyDir
	tt.Release(x+8, y)
	p.until(t, "canceled preparation", d.job.finished)
	if a.fileDrag != nil || d.job.state != transferCanceled {
		t.Fatalf("early release left active drag %v and transfer state %v", a.fileDrag, d.job.state)
	}
	a.transfers.clipboardIO.Wait()
	assertClipboardDirRemoved(t, dir)

	tt.Press(x, y)
	tt.Move(x+8, y)
	d = a.fileDrag
	p.until(t, "the drag to prepare", d.job.finished)
	tt.Frame()
	dir = d.dir
	tt.Move(x+16, y)
	if !d.native {
		t.Fatal("the native drag did not start")
	}
	tt.Key(0, ui.KeyEscape)
	if a.fileDrag != nil || d.job.state != transferCanceled {
		t.Fatal("canceling the native drag left a live drag or a completed transfer")
	}
	a.transfers.clipboardIO.Wait()
	assertClipboardDirRemoved(t, dir)
}
