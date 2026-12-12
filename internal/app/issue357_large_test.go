package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"finallyshell/internal/config"
	"finallyshell/internal/sshtest"

	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

// TestIssue357LargeDownload downloads a large file again and again, as the
// reporter of issue 357 does, and records why the SSH connection ended
// when it ends: the error of client.Wait, which the app does not show.
//
// FINALLYSHELL_ISSUE357_SIZE (bytes) turns it on with an in-process
// server. With FINALLYSHELL_TEST_SSH it downloads issue357Archive from
// that server instead, checked against FINALLYSHELL_ISSUE357_SHA256.
// FINALLYSHELL_ISSUE357_SEED (bytes) has the test upload such a file there
// first. FINALLYSHELL_ISSUE357_ROUNDS is how many downloads (3).
func TestIssue357LargeDownload(t *testing.T) {
	rounds := 3
	if n, err := strconv.Atoi(os.Getenv("FINALLYSHELL_ISSUE357_ROUNDS")); err == nil && n > 0 {
		rounds = n
	}
	var (
		a    *App
		p    *fakePlatform
		s    *Session
		want []byte
	)
	if os.Getenv("FINALLYSHELL_TEST_SSH") != "" {
		a, p, s = connectTestServer(t)
		p.until(t, "SFTP", func() bool { return s.sftp != nil && !s.files.loading })
		// The reporter reconnects to a known host. Do that before any
		// large upload too, so a rekey cannot trigger issue 360.
		a.reconnect(s)
		p.until(t, "reconnect", func() bool {
			return s.hostKeyQ != nil || s.status == statusFailed || s.status == statusConnected && s.sftp != nil && !s.files.loading
		})
		if s.status != statusConnected || s.hostKeyQ != nil {
			t.Fatalf("reconnect: %s, %v, prompt=%t", s.statusText(), s.err, s.hostKeyQ != nil)
		}
		if seed, err := strconv.ParseInt(os.Getenv("FINALLYSHELL_ISSUE357_SEED"), 10, 64); err == nil && seed > 0 {
			start := time.Now()
			f, err := s.sftp.Create(path.Join(s.files.cwd, issue357Archive))
			if err != nil {
				t.Fatal(err)
			}
			h := sha256.New()
			if _, err := f.ReadFrom(io.TeeReader(io.LimitReader(rand.NewChaCha8([32]byte{9}), seed), h)); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			want = h.Sum(nil)
			t.Logf("uploaded %d bytes in %s", seed, time.Since(start).Round(time.Millisecond))
		} else if want, err = hex.DecodeString(os.Getenv("FINALLYSHELL_ISSUE357_SHA256")); err != nil || len(want) != sha256.Size {
			t.Fatal("set FINALLYSHELL_ISSUE357_SHA256 to the hash of the archive in the remote home directory")
		}
	} else {
		size, err := strconv.ParseInt(os.Getenv("FINALLYSHELL_ISSUE357_SIZE"), 10, 64)
		if err != nil || size <= 0 {
			t.Skip("set FINALLYSHELL_ISSUE357_SIZE or FINALLYSHELL_TEST_SSH")
		}
		home := filepath.ToSlash(t.TempDir())
		want = writeLargeIssue357File(t, filepath.Join(home, issue357Archive), size)
		srv := sshtest.StartSFTP(t, home)
		a, p = testApp(t)
		h := &config.Host{ID: "issue357", Addr: srv.Host, Port: srv.Port, User: "tester", Auth: config.AuthPassword}
		a.hosts.Add(h)
		s = connectQuiet(t, a, p, h)
	}
	defer a.CloseAll()
	p.until(t, "SFTP", func() bool { return s.sftp != nil && !s.files.loading })

	a.bottomTab = tabTransfers
	p.tt = ui.NewTester(a.View, 1294, 754)
	p.tt.Frame()
	client := s.client
	if meta, ok := client.Conn.(ssh.AlgorithmsConnMetadata); ok {
		t.Logf("server=%s, download cipher=%s, keepalive=%v", client.ServerVersion(), meta.Algorithms().Read.Cipher, a.keepAlive())
	}
	ended := make(chan error, 1)
	go func() { ended <- client.Wait() }()
	connected := time.Now()

	for i := 1; i <= rounds; i++ {
		dst := t.TempDir()
		start := time.Now()
		a.download(s, []string{issue357Archive}, dst)
		job := a.transfers.jobs[len(a.transfers.jobs)-1]
		frame := time.NewTicker(time.Second / 60)
		deadline := time.After(10 * time.Minute)
		for !job.finished() {
			select {
			case fn := <-p.posts:
				fn()
			case <-frame.C:
				p.tt.Frame()
			case <-deadline:
				t.Fatalf("download %d stalled at %d bytes, session %q", i, job.done, s.statusText())
			}
			if s.hostKeyQ != nil {
				t.Fatalf("unexpected host key prompt at %d bytes", job.done)
			}
		}
		frame.Stop()
		elapsed := time.Since(start)
		if job.state != transferDone || s.status != statusConnected {
			var why error
			timeout := time.After(5 * time.Second)
		drain:
			for why == nil || s.status == statusConnected {
				select {
				case fn := <-p.posts:
					fn()
				case why = <-ended:
				case <-timeout:
					break drain
				}
			}
			t.Fatalf("download %d failed after %s at %d of %d bytes: transfer %v, session %q, SSH Wait=%v, elapsed=%s",
				i, elapsed.Round(time.Millisecond), job.done, job.total, job.err, s.statusText(), why, time.Since(connected).Round(time.Millisecond))
		}
		if !connectionAlive(client) {
			t.Fatalf("SSH probe failed after download %d", i)
		}
		got := issue357FileHash(t, filepath.Join(dst, issue357Archive))
		if !bytes.Equal(got, want) {
			t.Fatalf("download %d: SHA-256 %x, want %x", i, got, want)
		}
		os.RemoveAll(dst)
		t.Logf("download %d: %d bytes in %s (%.0f MB/s), SHA-256 matches", i, job.total, elapsed.Round(time.Millisecond), float64(job.total)/elapsed.Seconds()/1e6)
	}
	select {
	case err := <-ended:
		t.Fatalf("the connection ended after the downloads: %v", err)
	default:
	}
}

func writeLargeIssue357File(t *testing.T, name string, size int64) []byte {
	t.Helper()
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	if _, err := io.CopyBuffer(io.MultiWriter(f, h), io.LimitReader(rand.NewChaCha8([32]byte{9}), size), make([]byte, 1<<20)); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return h.Sum(nil)
}
