package app

import (
	"bytes"
	"crypto/sha256"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"finallyshell/internal/config"
	"finallyshell/internal/diag357"
	"finallyshell/internal/sshtest"
	"finallyshell/locales"

	"github.com/egoist/mygo/ui"
)

func diagApp(t *testing.T) (*App, *fakePlatform, *Session, *sshtest.Server, string) {
	t.Helper()
	home := filepath.ToSlash(t.TempDir())
	srv := sshtest.StartSFTP(t, home)
	a, p := testApp(t)
	l, err := diag357.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a.Diagnostics = l
	t.Cleanup(func() { l.Close() })
	t.Cleanup(a.CloseAll)
	a.settings.SetKeepAliveInterval(0)
	h := &config.Host{ID: "357", Addr: srv.Host, Port: srv.Port, User: "diagnostic-fixture", Auth: config.AuthPassword}
	a.hosts.Add(h)
	s := connectQuiet(t, a, p, h)
	p.until(t, "SFTP", func() bool { return s.sftp != nil && !s.files.loading })
	a.reconnect(s)
	p.until(t, "known host", func() bool {
		return s.hostKeyQ != nil || s.status == statusFailed || s.status == statusConnected && s.sftp != nil && !s.files.loading
	})
	if s.status != statusConnected || s.hostKeyQ != nil || s.trace == nil {
		t.Fatal("reconnect failed", s.err)
	}
	a.bottomTab = tabTransfers
	p.tt = ui.NewTester(a.View, 1294, 754)
	p.tt.Frame()
	p.SetLocale("zh-Hans")
	p.tt.Frame()
	return a, p, s, srv, home
}

func diagWait(t *testing.T, p *fakePlatform, done func() bool) {
	t.Helper()
	timeout := time.After(2 * time.Minute)
	frame := time.NewTicker(time.Second / 60)
	defer frame.Stop()
	for !done() {
		select {
		case fn := <-p.posts:
			fn()
		case <-frame.C:
			p.tt.Frame()
		case <-timeout:
			t.Fatal("diagnostic transfer timeout")
		}
	}
}

func diagLog(t *testing.T, a *App) string {
	t.Helper()
	raw, err := os.ReadFile(a.Diagnostics.Path())
	if err != nil {
		t.Fatal(err)
	}
	str := string(raw)
	for _, private := range []string{"diagnostic-fixture", "357-secret-name.", "127.0.0.1", sshtest.Password, "TestDiagnostic", "SHA256:"} {
		if strings.Contains(str, private) {
			t.Fatalf("private data in log (%q)", private)
		}
	}
	return str
}

func TestDiagnostic357AB(t *testing.T) {
	a, p, s, _, home := diagApp(t)
	tt := p.tt
	if err := tt.Click(locales.DiagRevealLog()); err != nil {
		t.Fatal(err)
	}
	if len(p.shown) != 1 || p.shown[0] != a.Diagnostics.Path() {
		t.Fatal("wrong log")
	}
	saveShot(t, tt, "diagnostic357.png")
	const name = "357-secret-name.bin"
	size := int64(3 << 20)
	if os.Getenv("CHECK_357_FULL") == "yes" {
		size = 500 << 20
	}
	f, err := os.Create(filepath.Join(home, name))
	if err != nil {
		t.Fatal(err)
	}
	want := sha256.New()
	if _, err = io.CopyN(io.MultiWriter(f, want), rand.NewChaCha8([32]byte{77}), size); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	for i, limited := range []bool{false, true, false} {
		if i > 0 {
			if err := tt.Click(locales.DiagDownloadLimit()); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		if a.transfers.limitNew != limited {
			t.Fatalf("round %d: toggle did not change", i+1)
		}
		dir := t.TempDir()
		started := time.Now()
		a.download(s, []string{name}, dir)
		j := a.transfers.jobs[i]
		if j.limit != limited || j.trace != s.trace {
			t.Fatal("wrong job settings")
		}
		diagWait(t, p, j.finished)
		elapsed := time.Since(started)
		if j.state != transferDone || j.done != size || s.status != statusConnected || !connectionAlive(s.client) {
			t.Fatal("download failed", j.state, j.err)
		}
		opened, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		got := sha256.New()
		_, err = io.Copy(got, opened)
		opened.Close()
		if err != nil || !bytes.Equal(want.Sum(nil), got.Sum(nil)) {
			t.Fatal("checksum mismatch", err)
		}
		t.Logf("round %d limited=%t bytes=%d %.2f MB/s, SHA-256 and SSH probe passed", i+1, limited, size, float64(size)/elapsed.Seconds()/1e6)
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	str := diagLog(t, a)
	if strings.Count(str, "cap_MBps=10") != 1 || strings.Count(str, "cap_MBps=0") != 2 || strings.Count(str, "result=ok") != 3 || !strings.Contains(str, "keepalive=0s") || !strings.Contains(str, "conn=2") {
		t.Fatal(str)
	}
	t.Log(str)
}

func TestDiagnostic357FailureAndRetry(t *testing.T) {
	a, p, s, srv, home := diagApp(t)
	const name = "357-secret-name.dat"
	if err := os.WriteFile(filepath.Join(home, name), bytes.Repeat([]byte{77}, 5<<20), 0600); err != nil {
		t.Fatal(err)
	}
	if err := p.tt.Click(locales.DiagDownloadLimit()); err != nil {
		t.Fatal(err)
	}
	a.download(s, []string{name}, t.TempDir())
	j := a.transfers.jobs[0]
	diagWait(t, p, func() bool { return j.done > 0 || j.finished() })
	if j.finished() {
		t.Fatal("job already finished")
	}
	if err := p.tt.Click(locales.DiagDownloadLimit()); err != nil {
		t.Fatal(err)
	}
	if !j.limit || a.transfers.limitNew {
		t.Fatal("active job should retain its mode")
	}
	srv.DropConnections()
	diagWait(t, p, func() bool {
		return j.finished() && s.status == statusClosed && strings.Count(diagLog(t, a), "ssh.Wait") >= 2
	})
	if j.state != transferFailed {
		t.Fatal(j.state, j.err)
	}
	p.tt.Frame()
	if j.failureReport == nil {
		t.Fatal("no record for failed download")
	}
	saveShot(t, p.tt, "failure-copy.png")
	if err := p.tt.Click(locales.DiagCopy()); err != nil {
		t.Fatal(err)
	}
	// A drop can reach an in-flight read (connection lost) or the
	// next request's write (EOF). Check what this job actually returned.
	reason := diag357.Reason(j.err)
	if reason != "sftp_connection_lost" && reason != "EOF" && reason != "net.ErrClosed" && !strings.HasPrefix(reason, "os_error=") {
		t.Fatalf("unexpected transfer failure %v (%s)", j.err, reason)
	}
	clip := p.tt.Clipboard()
	if !strings.Contains(clip, "conn=2 ") || !strings.Contains(clip, "ssh.Wait") || !strings.Contains(clip, "terminal.lost") || !strings.Contains(clip, "result="+reason) {
		t.Fatal(clip)
	}
	for _, omit := range []string{"conn=1 ", name, "diagnostic-fixture", home, "127.0.0.1", sshtest.Password, "SHA256:"} {
		if strings.Contains(clip, omit) {
			t.Fatal("unexpected data in copied report")
		}
	}
	t.Logf("copied diagnostics:\n%s", clip)
	old := s.trace
	a.reconnect(s)
	p.until(t, "reconnect", func() bool { return s.status == statusConnected && s.sftp != nil && !s.files.loading })
	p.tt.Frame()
	if err := p.tt.Click(locales.DiagCopy()); err != nil {
		t.Fatal(err)
	}
	if clip = p.tt.Clipboard(); strings.Contains(clip, "conn=3 ") || !strings.Contains(clip, "conn=2 ") {
		t.Fatal(clip)
	}
	a.retry(j)
	diagWait(t, p, j.finished)
	if j.failureReport != nil {
		t.Fatal("stale record after retry")
	}
	if j.state != transferDone || j.trace == old || j.limit || j.trace != s.trace {
		t.Fatal("retry did not use new connection or speed setting", j.err)
	}
	str := diagLog(t, a)
	if !strings.Contains(str, "tcp.Close") || !strings.Contains(str, "tcp.Read") || !strings.Contains(str, "sftp.Wait") || !strings.Contains(str, "conn=3") || !strings.Contains(str, "result="+reason) || !strings.Contains(str, "result=ok") {
		t.Fatal(str)
	}
	t.Log(str)
}
