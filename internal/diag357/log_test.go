package diag357

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pkg/sftp"
)

func TestPacing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		d := Download{limit: true}
		start := time.Now()
		for i := int64(1); i <= 100; i++ {
			d.Progress(ctx, i*100000)
		}
		if delta := time.Since(start); delta != time.Second {
			t.Fatalf("10 MB took %s", delta)
		}
		time.Sleep(2 * time.Second)
		d.Progress(ctx, 10100000)
		if delta := time.Since(start); delta != 3010*time.Millisecond {
			t.Fatal("accumulated credit during a stall", delta)
		}
		cancel()
		start = time.Now()
		d.Progress(ctx, 10200000)
		if time.Since(start) != 0 {
			t.Fatal("cancel was delayed")
		}
		plain := Download{}
		plain.Progress(context.Background(), 20000000)
		if time.Since(start) != 0 {
			t.Fatal("unlimited mode waited")
		}
	})
}

func TestPrivateLog(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	c := l.Connection()
	for _, e := range []struct {
		err  error
		want string
	}{
		{io.ErrUnexpectedEOF, "unexpected_EOF"},
		{net.ErrClosed, "net.ErrClosed"},
		{&net.OpError{Op: "read", Net: "tcp", Addr: &net.IPAddr{IP: net.ParseIP("203.0.113.5")}, Err: syscall.Errno(10054)}, "os_error=10054"},
		{errors.New("ssh: disconnect, reason 11: secret-sentinel"), "peer_disconnect=11"},
		{errors.New("cipher: message authentication failed"), "cipher: message authentication failed"},
		{fmt.Errorf("cannot open private /secret-sentinel: %w", context.Canceled), "canceled"},
	} {
		if got := Reason(e.err); got != e.want {
			t.Errorf("wanted %s got %s", e.want, got)
		}
		c.Result("fixture", e.err)
	}
	c.Result("fixture", errors.New("secret-sentinel"))
	raw, err := os.ReadFile(l.Path())
	if err != nil || strings.Contains(string(raw), "secret-sentinel") || strings.Contains(string(raw), "203.0.113.5") {
		t.Fatal("error details were not redacted", err)
	}
}

func TestCopyContainsOnlyThisAttempt(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	c := l.Connection()
	c.Event("connect", "keepalive=0s")
	for range 42 {
		c.Event("hostkey.check", "")
	}
	delayed := c.observe()
	d := c.Begin(7, false)
	other := c.Begin(8, true)
	d.Progress(context.Background(), 1<<20)
	other.Finish(os.ErrPermission)
	d.Finish(sftp.ErrSSHFxConnectionLost)
	// The mux can report the actual error after the transfer was marked failed.
	c.Result("ssh.Wait", errors.New("cipher: message authentication failed (secret-sentinel)"))
	delayed.when = d.start
	c.at(delayed, "tcp.Read", "before")
	report := d.Report()
	if strings.Contains(report, "job=8") || strings.Contains(report, "secret-sentinel") || strings.Count(report, "job=7 ") != 2 {
		t.Fatal(report)
	}
	if !strings.Contains(report, "written=1048576 ") || !strings.Contains(report, "ssh.Wait cipher: message authentication failed") || !strings.Contains(report, "keepalive=0s") {
		t.Fatal(report)
	}
	if len(c.events) > 24 || strings.Index(report, "tcp.Read") > strings.Index(report, "download.start") {
		t.Fatal(report)
	}
}

func TestReasons357(t *testing.T) {
	for _, x := range []struct {
		err  error
		want string
	}{
		{&net.OpError{Op: "read", Net: "tcp", Err: os.ErrDeadlineExceeded}, "deadline_exceeded"},
		{fmt.Errorf("secret: %w", io.ErrUnexpectedEOF), "unexpected_EOF"},
		{&net.OpError{Op: "write", Net: "tcp", Err: os.NewSyscallError("WSASend", syscall.Errno(10053))}, "os_error=10053"},
		{fmt.Errorf("unexpected: %w", net.ErrClosed), "net.ErrClosed"},
	} {
		if got := Reason(x.err); got != x.want {
			t.Errorf("got %s, want %s", got, x.want)
		}
	}
}

// closeWakesReader models a raw close which finishes after the read it woke.
type closeWakesReader struct {
	net.Conn
	beforeReturn func()
}

func (conn *closeWakesReader) Close() error { conn.beforeReturn(); return nil }

func TestDiagnostic357CloseBeforeRead(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	c := l.Connection()
	d := c.Begin(1, false)
	socket := c.Wrap(&closeWakesReader{beforeReturn: func() { c.Result("tcp.Read", net.ErrClosed) }})
	if err := socket.Close(); err != nil {
		t.Fatal(err)
	}
	d.Finish(sftp.ErrSSHFxConnectionLost)
	report := d.Report()
	lines := strings.Split(report, "\n")
	if len(lines) != 5 || !strings.Contains(lines[2], "seq=2 ") || !strings.Contains(lines[2], "tcp.Close") || !strings.Contains(lines[3], "seq=3 ") || !strings.Contains(lines[3], "tcp.Read net.ErrClosed") {
		t.Fatal(report)
	}
}

func TestDiagnostic357ReadBeforeClose(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	c := l.Connection()
	d := c.Begin(1, false)
	a, b := net.Pipe()
	socket := c.Wrap(a)
	b.Close()
	if _, err := socket.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	socket.Close()
	socket.Close()
	d.Finish(sftp.ErrSSHFxConnectionLost)
	report := d.Report()
	lines := strings.Split(report, "\n")
	if len(lines) != 5 || !strings.Contains(lines[2], "seq=2 ") || !strings.Contains(lines[2], "tcp.Read EOF") || !strings.Contains(lines[3], "seq=3 ") || !strings.Contains(lines[3], "tcp.Close") {
		t.Fatal(report)
	}
}
