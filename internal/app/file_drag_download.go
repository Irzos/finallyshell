package app

import (
	"context"
	"errors"

	"finallyshell/internal/filedrag"
	"finallyshell/internal/icons"
	"finallyshell/internal/remotefs"
	"finallyshell/locales"

	"github.com/egoist/mygo/ui"
)

const dragDownloadTempPrefix = "drag-"

type fileDownloadDrag struct {
	job       *transferJob
	from, row string
	window    WindowKind
	press     ui.Point
	entries   []filedrag.Entry
	native    bool
}

func (a *App) fileDownloadHandle(c *ui.Context, s *Session, name string, chosen bool) {
	from, window := s.files.cwd, a.here()
	if s.sftp == nil || from == "" {
		return
	}
	color := theme.TextMuted
	if chosen {
		color = theme.AccentText
	}
	label := locales.DragDownload()
	handle := ui.Box(c.Key(from)).Size(19, 18).Center().Shrink(0).Radius(4).
		Cursor(ui.CursorGrab).Label(label).Tooltip(label)
	if handle.Hovered() {
		handle.Background(color.Alpha(0.13))
	}
	handle.Children(func() { ui.Icon(c, icons.Get("download")).FontSize(12).TextColor(color) })
	handle.HandleInput(func(ev ui.InputEvent) bool {
		return a.fileDownloadInput(s, from, name, window, ev)
	})
}

func (a *App) fileDownloadInput(s *Session, from, name string, window WindowKind, ev ui.InputEvent) bool {
	d := a.fileDrag
	if ev.Kind == ui.InputPointerDown && ev.Button == 0 && d == nil {
		if s.sftp == nil || s.files.cwd != from {
			return false
		}
		var names []string
		var entries []filedrag.Entry
		multi := s.files.chosen.Has(name)
		for _, e := range s.files.rows() {
			if e.Name == name || multi && s.files.chosen.Has(e.Name) {
				names = append(names, e.Name)
				entries = append(entries, filedrag.Entry{Name: e.Name, Size: e.Size, Directory: e.IsDir()})
			}
		}
		srcs := remoteFileSources(from, names)
		if len(srcs) == 0 {
			a.notify(locales.BadFileName())
			return true
		}
		t := &transferJob{sess: s, sftp: s.sftp, dir: download, src: srcs[0], srcs: srcs}
		a.fileDrag = &fileDownloadDrag{job: t, from: from, row: name, window: window,
			press: ui.Point{X: ev.X, Y: ev.Y}, entries: entries}
		return true
	}
	if d == nil || d.job.sess != s || d.from != from || d.row != name || d.window != window {
		return false
	}
	switch ev.Kind {
	case ui.InputPointerMove:
		dx, dy := ev.X-d.press.X, ev.Y-d.press.Y
		if !d.native && dx*dx+dy*dy >= 25 {
			if d.job.sftp != s.sftp || s.files.cwd != from {
				a.fileDrag = nil
			} else {
				a.startFileDownloadDrag(d)
			}
		}
		return true
	case ui.InputPointerUp:
		if ev.Button == 0 && !d.native {
			a.fileDrag = nil
			return true
		}
	}
	return false
}

func (a *App) startFileDownloadDrag(d *fileDownloadDrag) {
	t := d.job
	d.native = true
	finish := func(err error) {
		if a.fileDrag == d {
			a.fileDrag = nil
		}
		if err != nil {
			a.notifyFileDragError(t, err)
		}
	}
	source := filedrag.Source{
		Entries: d.entries,
		Describe: func(ctx context.Context) ([]filedrag.Entry, error) {
			info, err := remotefs.ListDownloadEntries(ctx, t.sftp, t.srcs)
			if err != nil {
				return nil, err
			}
			entries := make([]filedrag.Entry, 0, len(info))
			for _, e := range info {
				entries = append(entries, filedrag.Entry{Name: e.Name, Directory: e.IsDir(), Size: e.Size})
			}
			return entries, nil
		},
		Stage: func(done func(string, error)) {
			a.post(func() {
				if t.sess.sftp != t.sftp {
					done("", errors.New(locales.NotConnected()))
					return
				}
				t.dragResult = done
				a.enqueue(t)
			})
		},
		Done: func(err error) { a.post(func() { finish(err) }) },
	}
	if err := a.plat.StartFileDrag(d.window, source); err != nil {
		finish(err)
	}
}

func (a *App) notifyFileDragError(t *transferJob, err error) {
	a.inWindowOf(t.sess, func() {
		a.notify(locales.TransferFailed(transferErrorText(err)))
	})
}

func (q *transferQueue) finishDragPreparation(t *transferJob, err error) {
	dir := t.copyDir
	t.copyDir = ""
	if err != nil {
		q.removeClipboardDir(dir)
		dir = ""
	} else {
		q.retainClipboardDir(dir)
	}
	t.dragResult(dir, err)
}
