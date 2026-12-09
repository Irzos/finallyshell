package app

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"finallyshell/internal/icons"
	"finallyshell/locales"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

const dragDownloadTempPrefix = "drag-"

// fileDownloadDrag follows one press on a file's download handle. The
// native drag can start while the same press is held, once the queue has
// prepared the local files. The rest of the row still moves remote files.
type fileDownloadDrag struct {
	job       *transferJob
	from, row string
	press     ui.Point
	dir       string
	data      transfer.Data
	native    bool
}

func (a *App) fileDownloadHandle(c *ui.Context, s *Session, name string, chosen bool) {
	from := s.files.cwd
	if s.sftp == nil || from == "" {
		return
	}
	d := a.fileDrag
	ownsDrag := d != nil && d.job.sess == s && d.from == from && d.row == name
	color := theme.TextMuted
	if chosen {
		color = theme.AccentText
	}
	label := locales.DragDownload()
	handle := ui.Box(c.Key(from)).Size(19, 18).Center().Shrink(0).Radius(4).
		Cursor(ui.CursorGrab).Label(label).Tooltip(label)
	if handle.Hovered() || ownsDrag {
		handle.Background(color.Alpha(0.13))
	}
	handle.Children(func() { ui.Icon(c, icons.Get("download")).FontSize(12).TextColor(color) })
	handle.HandleInput(func(ev ui.InputEvent) bool {
		return a.fileDownloadInput(s, from, name, ev)
	})
	if ownsDrag && d.dir != "" {
		handle.DragDataFrom(func() transfer.Data {
			if a.fileDrag != d {
				return transfer.Data{}
			}
			d.native = true
			a.redraw()
			return d.data
		}, transfer.DragOptions{Operations: transfer.Copy, Done: func(result transfer.Result) {
			a.finishFileDownloadDrag(d, result)
		}})
	}
}

func (a *App) fileDownloadInput(s *Session, from, name string, ev ui.InputEvent) bool {
	d := a.fileDrag
	if ev.Kind == ui.InputPointerDown && ev.Button == 0 && d == nil {
		if s.sftp == nil || s.files.cwd != from {
			return false
		}
		names := []string{name}
		if s.files.chosen.Has(name) {
			names = s.files.chosenNames()
		}
		srcs := remoteFileSources(from, names)
		if len(srcs) == 0 {
			a.notify(locales.BadFileName())
			return true
		}
		t := &transferJob{sess: s, sftp: s.sftp, dir: download, src: srcs[0], srcs: srcs}
		d = &fileDownloadDrag{job: t, from: from, row: name, press: ui.Point{X: ev.X, Y: ev.Y}}
		t.drag, a.fileDrag = d, d
		return true
	}
	if d == nil || d.job.sess != s || d.from != from || d.row != name {
		return false
	}
	switch ev.Kind {
	case ui.InputPointerMove:
		dx, dy := ev.X-d.press.X, ev.Y-d.press.Y
		if d.job.id == 0 && dx*dx+dy*dy >= 25 {
			if d.job.sftp != s.sftp || s.files.cwd != from {
				a.cancelFileDownloadDrag(d)
				return true
			}
			a.enqueue(d.job)
		}
		return true
	case ui.InputPointerUp:
		if ev.Button == 0 && !d.native {
			a.cancelFileDownloadDrag(d)
			return true
		}
	}
	return false
}

func (a *App) fileDownloadHint(c *ui.Context, s *Session) string {
	d := a.fileDrag
	if d == nil || d.job.sess != s || d.native {
		return ""
	}
	if s.sftp != d.job.sftp || s.files.cwd != d.from || c.KeyDown(ui.KeyEscape) {
		a.cancelFileDownloadDrag(d)
		return ""
	}
	if d.dir != "" {
		return locales.DragDownloadReady()
	}
	if d.job.id != 0 && !d.job.finished() {
		return locales.DragDownloadPreparing()
	}
	return ""
}

func (a *App) finishDragPreparation(ctx context.Context, t *transferJob, paths []string, err error) error {
	d, q := t.drag, &a.transfers
	dir := t.copyDir
	t.copyDir = ""
	if a.fileDrag != d || ctx.Err() != nil {
		err = context.Canceled
	}
	if err == nil {
		d.data, err = transfer.FileData(paths...)
	}
	if err != nil {
		q.removeClipboardDir(dir)
		if !errors.Is(err, context.Canceled) {
			a.notifyFileDragError(t, err)
		}
		return err
	}
	q.retainClipboardDir(dir)
	d.dir = dir
	return nil
}

func (a *App) cancelFileDownloadDrag(d *fileDownloadDrag) {
	if d.job.id != 0 && !d.job.finished() {
		a.cancelTransfer(d.job)
	}
	a.finishFileDownloadDrag(d, transfer.Result{Canceled: true})
}

func (a *App) finishFileDownloadDrag(d *fileDownloadDrag, result transfer.Result) {
	if a.fileDrag != d {
		return
	}
	a.fileDrag = nil
	if result.Operation != transfer.Copy {
		a.transfers.releaseClipboardDir(d.dir)
		if d.job.state == transferDone {
			d.job.state = transferCanceled
		}
		if result.Err != nil {
			d.job.state, d.job.err = transferFailed, result.Err
			a.notifyFileDragError(d.job, result.Err)
		}
	}
	// Some file managers read the source paths after reporting the drop.
	// Keep the successful copies alive until the app cleans up its staging root.
	d.dir, d.data = "", transfer.Data{}
	if d.native {
		a.redraw()
	}
}

// isDragDownloadFile rejects an outgoing drop back onto this app, even if
// the platform delivers it after the source's Done callback has run.
func (q *transferQueue) isDragDownloadFile(file string) bool {
	return strings.HasPrefix(filepath.Base(filepath.Dir(file)), dragDownloadTempPrefix) &&
		q.clipboardSource(file) != ""
}

func (a *App) notifyFileDragError(t *transferJob, err error) {
	a.inWindowOf(t.sess, func() {
		a.notify(locales.TransferFailed(transferErrorText(err)))
	})
}
