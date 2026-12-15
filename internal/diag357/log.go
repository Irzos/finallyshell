// Package diag357 records a small set of connection and transfer events for
// the issue 357 test build. Never log payloads, addresses or remote text.
package diag357

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/pkg/sftp"
)

const version = "0.6.0-diag.357.3"

func header() string {
	return fmt.Sprintf("finallyshell=%s go=%s os=%s arch=%s", version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
}

type Log struct {
	f       *os.File
	started time.Time
	next    atomic.Int64
	failed  atomic.Bool
}

// Open creates one file per run. A connection ID only has meaning in that file.
func Open(dir string) (*Log, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	start := time.Now()
	f, err := os.CreateTemp(dir, "357-"+start.Format("20060102-150405")+"-*.log")
	if err != nil {
		return nil, err
	}
	l := &Log{f: f, started: start}
	if _, err = fmt.Fprintf(f, "%s started=%s\n", header(), start.UTC().Format(time.RFC3339Nano)); err != nil {
		f.Close()
		return nil, err
	}
	return l, nil
}

func (l *Log) Path() string { return l.f.Name() }

func (l *Log) Close() error { return l.f.Close() }

func (l *Log) Failed() bool { return l.failed.Load() }

type observation struct {
	seq          uint64
	when         time.Time
	rx, tx, idle int64
}

type record struct {
	seq  uint64
	line string
}

type Connection struct {
	log    *Log
	id     int64
	rx, tx atomic.Int64
	lastRx atomic.Int64
	mu     sync.Mutex
	seq    uint64
	events []record
}

func (l *Log) Connection() *Connection {
	if l == nil {
		return nil
	}
	return &Connection{log: l, id: l.next.Add(1)}
}

// Several events often have the same Windows timestamp. Assign a sequence
// before closing the socket or formatting an error. Disk writes can finish
// in a different order and must not define the observed order.
func (c *Connection) observe() observation {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq++
	now := time.Now()
	idle := int64(-1)
	if rx := c.lastRx.Load(); rx != 0 {
		idle = max(0, (now.Sub(c.log.started) - time.Duration(rx)).Milliseconds())
	}
	return observation{c.seq, now, c.rx.Load(), c.tx.Load(), idle}
}

func (c *Connection) at(o observation, event, detail string) record {
	l := c.log
	line := fmt.Sprintf("+%dus conn=%d seq=%d rx=%d tx=%d rx_idle_ms=%d %s %s", o.when.Sub(l.started).Microseconds(), c.id, o.seq, o.rx, o.tx, o.idle, event, detail)
	rec := record{o.seq, strings.TrimSpace(line)}
	// Only connection events are shared between jobs. Retain the login
	// and bound the history of long sessions with repeated rekeys.
	if !strings.HasPrefix(event, "download.") {
		c.mu.Lock()
		if len(c.events) == 24 {
			c.events = slices.Delete(c.events, 4, 5)
		}
		c.events = append(c.events, rec)
		c.mu.Unlock()
	}
	if _, err := fmt.Fprintln(l.f, rec.line); err != nil {
		l.failed.Store(true)
	}
	return rec
}

func (c *Connection) Event(event, detail string) {
	if c != nil {
		c.at(c.observe(), event, detail)
	}
}

func (c *Connection) Result(event string, err error) {
	if c != nil {
		c.at(c.observe(), event, Reason(err))
	}
}

// Reason accepts only known categories. Even a disconnect or file error
// can contain sensitive information in its full message.
func Reason(err error) string {
	if err == nil {
		return "ok"
	}
	var code syscall.Errno
	switch {
	case errors.As(err, &code):
		return fmt.Sprintf("os_error=%d", uint64(code))
	case errors.Is(err, net.ErrClosed):
		return "net.ErrClosed"
	case errors.Is(err, io.EOF):
		return "EOF"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "unexpected_EOF"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded):
		return "deadline_exceeded"
	case errors.Is(err, sftp.ErrSSHFxConnectionLost):
		return "sftp_connection_lost"
	case errors.Is(err, io.ErrClosedPipe):
		return "closed_pipe"
	}
	msg := err.Error()
	var reason uint32
	if n, _ := fmt.Sscanf(msg, "ssh: disconnect, reason %d:", &reason); n == 1 {
		return fmt.Sprintf("peer_disconnect=%d", reason)
	}
	for _, p := range []string{
		"cipher: message authentication failed", "chacha20poly1305: message authentication failed", "ssh: MAC failure",
		"ssh: remote side wrote too much", "ssh: invalid window update", "ssh: invalid packet length",
		"ssh: max packet length exceeded", "ssh: incoming packet exceeds maximum payload size",
		"ssh: wrong packet length", "ssh: unexpected message type", "ssh: invalid channel",
		"ssh: duplicate response", "ssh: handshake failed", "ssh: zero length packet",
		"ssh: invalid padding", "ssh: illegal padding", "ssh: empty packet", "ssh: got bogus newkeys message", "ssh: disconnect", "ssh: short read", "sid not found",
	} {
		if strings.HasPrefix(msg, p) {
			return p
		}
	}
	return fmt.Sprintf("other(%T)", err)
}

type socket struct {
	net.Conn
	trace       *Connection
	read, write atomic.Bool
	closing     sync.Once
}

func (c *Connection) Wrap(raw net.Conn) net.Conn {
	if c == nil {
		return raw
	}
	return &socket{Conn: raw, trace: c}
}

func (s *socket) Read(p []byte) (int, error) {
	n, err := s.Conn.Read(p)
	if n > 0 {
		s.trace.rx.Add(int64(n))
		s.trace.lastRx.Store(int64(time.Since(s.trace.log.started)))
	}
	if err != nil && !s.read.Swap(true) {
		s.trace.Result("tcp.Read", err)
	}
	return n, err
}

func (s *socket) Write(p []byte) (int, error) {
	n, err := s.Conn.Write(p)
	if n > 0 {
		s.trace.tx.Add(int64(n))
	}
	if err != nil && !s.write.Swap(true) {
		s.trace.Result("tcp.Write", err)
	}
	return n, err
}

func (s *socket) Close() error {
	var start observation
	s.closing.Do(func() { start = s.trace.observe() })
	if start.seq == 0 {
		return s.Conn.Close()
	}
	var pcs [18]uintptr
	n := runtime.Callers(2, pcs[:])
	err := s.Conn.Close()
	frames := runtime.CallersFrames(pcs[:n])
	var names []string
	for {
		f, more := frames.Next()
		if strings.HasPrefix(f.Function, "golang.org/x/crypto/ssh.") || strings.HasPrefix(f.Function, "finallyshell/") {
			names = append(names, fmt.Sprintf("%s:%d", f.Function, f.Line))
		}
		if !more || len(names) == 5 {
			break
		}
	}
	s.trace.at(start, "tcp.Close", strings.Join(names, " <- "))
	return err
}

// Download is private to one ordinary SFTP download job. Its progress hook
// runs under the existing transfer counter's lock, including folder jobs.
type Download struct {
	c           *Connection
	job         int64
	start, next time.Time
	first, last record
	progressed  time.Time
	maxGap      time.Duration
	done        int64
	limit       bool
}

func (c *Connection) Begin(job int64, limit bool) *Download {
	if c == nil {
		return nil
	}
	seen := c.observe()
	d := &Download{c: c, job: job, start: seen.when, limit: limit}
	rate := 0
	if limit {
		rate = 10
	}
	d.progressed = d.start
	d.first = c.at(seen, "download.start", fmt.Sprintf("job=%d cap_MBps=%d", job, rate))
	return d
}

// Pace disk consumption at 10,000,000 bytes/s, leaving the normal read
// pipeline and SSH window intact. Do not accumulate credits during stalls.
func (d *Download) Progress(ctx context.Context, done int64) {
	delta := done - d.done
	d.done = done
	now := time.Now()
	if delta > 0 {
		if !d.progressed.IsZero() {
			d.maxGap = max(d.maxGap, now.Sub(d.progressed))
		}
		d.progressed = now
	}
	if !d.limit || delta <= 0 {
		return
	}
	if d.next.IsZero() || now.Sub(d.next) > 50*time.Millisecond {
		d.next = now
	}
	d.next = d.next.Add(time.Duration(delta) * 100 * time.Nanosecond)
	if left := time.Until(d.next); left > 0 {
		timer := time.NewTimer(left)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (d *Download) Finish(err error) {
	seen := d.c.observe()
	elapsed := seen.when.Sub(d.start)
	d.maxGap = max(d.maxGap, seen.when.Sub(d.progressed))
	d.last = d.c.at(seen, "download.end", fmt.Sprintf("job=%d written=%d elapsed_ms=%d avg_MBps=%.2f max_progress_gap_ms=%d result=%s", d.job, d.done, elapsed.Milliseconds(), float64(d.done)/max(elapsed.Seconds(), 1e-6)/1e6, d.maxGap.Milliseconds(), Reason(err)))
}

// Report is called on the UI thread only after Finish and only when the
// user requests it. A late SSH error may arrive after the worker returns.
func (d *Download) Report() string {
	c := d.c
	c.mu.Lock()
	rows := slices.Clone(c.events)
	c.mu.Unlock()
	rows = append(rows, d.first, d.last)
	slices.SortStableFunc(rows, func(a, b record) int { return cmp.Compare(a.seq, b.seq) })
	var out strings.Builder
	out.WriteString(header())
	for _, rec := range rows {
		out.WriteByte('\n')
		out.WriteString(rec.line)
	}
	return out.String()
}
