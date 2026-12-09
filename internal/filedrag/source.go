// Package filedrag gives desktop file managers files whose contents are
// prepared after a drop.
package filedrag

import (
	"context"
	"sync"
)

type Entry struct {
	Name      string // slash-separated path relative to the exported selection
	Size      int64  // negative when unknown
	Directory bool
}

// Source describes the selection at the start of the drag. Stage is called
// at most once, when the destination accepts the drop and requests contents.
// It supplies a private directory containing the selected files.
type Source struct {
	Entries  []Entry
	Describe func(context.Context) ([]Entry, error)
	Stage    func(func(string, error))
	Done     func(error)
}

type staging struct {
	start sync.Once
	done  chan struct{}
	dir   string
	err   error
}

func newStaging() *staging { return &staging{done: make(chan struct{})} }

func (s *staging) prepare(source Source) {
	s.start.Do(func() {
		source.Stage(func(dir string, err error) {
			s.dir, s.err = dir, err
			close(s.done)
		})
	})
}
