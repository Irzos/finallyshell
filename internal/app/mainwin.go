package app

import "slices"

// The app's main windows share one App. Each has a mainWin, the state of
// its own: its rows of the session list, the one selected, the page of
// its left panel, the tab of its bottom panel, the dialogs raised in it.
// App embeds the mainWin in use, so the views and what they call read
// a.sessions and a.active as those of their window: WindowView builds a
// window's view with its mainWin in use, and App.in runs anything else
// there, as what a goroutine posts for a session (inWindowOf).
//
// A session is a row of one window. What means every session, as quitting
// or a setting applied to the terminals that are open, goes over
// everySession, and what asks whether a session is still open, as a
// goroutine's answer does, asks isOpen, not the window in use.

// newMainWin is the state a main window opens with.
func newMainWin() *mainWin {
	return &mainWin{
		active:   -1,
		connTree: managerState{row: -1, win: WindowMain},
		start:    startState{row: -1},
	}
}

// in runs fn with w in use, and the window that was in use again after:
// fn's a.sessions, a.active and the rest are w's.
func (a *App) in(w *mainWin, fn func()) {
	if w == nil || w == a.mainWin {
		fn()
		return
	}
	prev := a.mainWin
	a.mainWin = w
	defer func() { a.mainWin = prev }()
	fn()
}

// winOf is the window whose list has the row s, a session, a new tab or a
// panel row: nil when s is closed.
func (a *App) winOf(s *Session) *mainWin {
	if s == nil {
		return nil
	}
	for _, w := range a.wins {
		if slices.Contains(w.sessions, s) {
			return w
		}
	}
	return nil
}

// isOpen tells whether s is a row of a window, whichever is in use.
func (a *App) isOpen(s *Session) bool { return a.winOf(s) != nil }

// inWindowOf runs fn with s's window in use, as work for s that changes
// what its window shows: its rows, the one selected, a dialog. For a
// closed session it runs in the window in use, where fn finds s gone.
func (a *App) inWindowOf(s *Session, fn func()) { a.in(a.winOf(s), fn) }

// everySession is the rows of every window, in the windows' order and
// each window's own: new tabs and panel rows included.
func (a *App) everySession() []*Session {
	if len(a.wins) == 1 {
		return a.wins[0].sessions
	}
	var out []*Session
	for _, w := range a.wins {
		out = append(out, w.sessions...)
	}
	return out
}
