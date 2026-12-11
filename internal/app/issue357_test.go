package app

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"finallyshell/internal/sshtest"
	"finallyshell/locales"

	"github.com/egoist/mygo/ui"
	"github.com/pkg/sftp"
)

const issue357Archive = "order-sys-test.tar.gz"

func TestIssue357SFTP(t *testing.T) {
	for _, scenario := range []string{"shell_exit", "transport_drop"} {
		t.Run(scenario, func(t *testing.T) {
			home := filepath.ToSlash(t.TempDir())
			var armed atomic.Bool
			var srv *sshtest.Server
			srv = sshtest.StartSFTPWithReplyHook(t, home, func() {
				if !armed.CompareAndSwap(true, false) {
					return
				}
				if scenario == "shell_exit" {
					srv.EndShell(0)
					return
				}
				srv.DropConnections()
			})
			t.Setenv("FINALLYSHELL_TEST_SSH", "tester:"+sshtest.Password+"@"+srv.Addr())
			a, p, s := connectTestServer(t)
			defer a.CloseAll()
			p.until(t, "SFTP", func() bool { return s.sftp != nil && !s.files.loading })
			want := seedIssue357Archive(t, s, 1<<20)
			checkIssue357Download(t, a, p, s, want)
			if s.status != statusConnected {
				t.Fatalf("baseline terminal: %s", s.statusText())
			}
			t.Log("baseline downloaded with matching SHA-256 and terminal still connected")

			armed.Store(true)
			if scenario == "shell_exit" {
				checkIssue357Download(t, a, p, s, want)
				p.until(t, "terminal disconnected", func() bool { return s.status == statusClosed })
				t.Logf("only the shell channel closed: terminal %q, archive SHA-256 still matches", s.statusText())
				return
			}

			dst := t.TempDir()
			a.download(s, []string{issue357Archive}, dst)
			job := a.transfers.jobs[len(a.transfers.jobs)-1]
			p.until(t, "failed transfer and closed terminal", func() bool { return job.finished() && s.status == statusClosed })
			if job.state != transferFailed || !errors.Is(job.err, sftp.ErrSSHFxConnectionLost) || job.done != 0 {
				t.Fatalf("state %v, error %v, transferred %d bytes", job.state, job.err, job.done)
			}
			if _, err := os.Stat(filepath.Join(dst, issue357Archive)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected local archive: %v", err)
			}
			a.bottomTab = tabTransfers
			tt := ui.NewTester(a.View, 1280, 820)
			tt.Frame()
			message := locales.TransferFailed("connection lost")
			if !tt.HasText(message) || !tt.HasText(s.statusText()) {
				t.Fatalf("missing transfer or terminal message: %q / %q", message, s.statusText())
			}
			t.Logf("SSH transport closed before first transfer reply: %q, terminal %q, %d bytes", message, s.statusText(), job.done)
		})
	}
}

func TestIssue357OpenSSH(t *testing.T) {
	a, p, s := connectTestServer(t)
	defer a.CloseAll()
	p.until(t, "OpenSSH SFTP", func() bool { return s.sftp != nil && !s.files.loading })
	want, err := hex.DecodeString(os.Getenv("FINALLYSHELL_ISSUE357_SHA256"))
	if err != nil || len(want) != sha256.Size {
		t.Fatal("set FINALLYSHELL_ISSUE357_SHA256 to the hash of the archive in the remote home directory")
	}
	for i := 1; i <= 5; i++ {
		t.Logf("starting download %d", i)
		checkIssue357Download(t, a, p, s, want)
		if s.status != statusConnected {
			t.Fatalf("download %d: terminal %q", i, s.statusText())
		}
		t.Logf("download %d: archive SHA-256 matches, terminal connected", i)
	}
	s.term().Send([]byte("echo issue-357-$((40+2))\r"))
	p.until(t, "shell responds after the downloads", func() bool {
		return s.term() != nil && strings.Contains(s.term().Text(), "issue-357-42")
	})
}

func checkIssue357Download(t *testing.T, a *App, p *fakePlatform, s *Session, want []byte) {
	t.Helper()
	dst := t.TempDir()
	a.download(s, []string{issue357Archive}, dst)
	job := a.transfers.jobs[len(a.transfers.jobs)-1]
	p.until(t, "downloaded archive", job.finished)
	if job.state != transferDone {
		t.Fatalf("download failed at %d bytes: %v (terminal %q)", job.done, job.err, s.statusText())
	}
	f, err := os.Open(filepath.Join(dst, issue357Archive))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		t.Fatal(err)
	}
	if got := h.Sum(nil); !bytes.Equal(got, want) {
		t.Fatalf("download SHA-256 %x, want %x", got, want)
	}
}

func seedIssue357Archive(t *testing.T, s *Session, size int64) []byte {
	t.Helper()
	f, err := s.sftp.Create(path.Join(s.files.cwd, issue357Archive))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha256.New()
	z, err := gzip.NewWriterLevel(io.MultiWriter(h, f), gzip.NoCompression)
	if err != nil {
		t.Fatal(err)
	}
	a := tar.NewWriter(z)
	if err := a.WriteHeader(&tar.Header{Name: "payload.bin", Size: size, Mode: 0o644}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.CopyN(a, rand.NewChaCha8([32]byte{}), size); err != nil {
		t.Fatal(err)
	}
	for _, w := range []io.Closer{a, z, f} {
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return h.Sum(nil)
}
