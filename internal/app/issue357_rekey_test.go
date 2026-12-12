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
	"finallyshell/internal/sshtest"
	"finallyshell/locales"

	"github.com/egoist/mygo/ui"
)

// TestIssue357RekeyAfterFirstTrust follows a connection whose host key the
// user trusts for the first time, to a server that exchanges keys again
// every MiB (OpenSSH's RekeyLimit 1M). Each rekey shows the trusted key
// again and holds the whole connection until the prompt is answered.
func TestIssue357RekeyAfterFirstTrust(t *testing.T) {
	const archiveSize = 8 << 20
	for _, answer := range []string{"trust", "reject", "unanswered"} {
		t.Run(answer, func(t *testing.T) {
			home := filepath.ToSlash(t.TempDir())
			want := writeIssue357Archive(t, filepath.Join(home, issue357Archive), archiveSize)
			srv := sshtest.StartSFTPRekeying(t, home, 1<<20)
			a, p := testApp(t)
			defer a.CloseAll()
			// The default 30 s keepalive, with each second 100 ms long.
			a.keepAliveUnit = 100 * time.Millisecond
			h := &config.Host{ID: "issue357", Addr: srv.Host, Port: srv.Port, User: "tester", Auth: config.AuthPassword}
			a.hosts.Add(h)
			a.passwords[h.ID] = sshtest.Password
			a.openSession(h)
			s := a.current()
			first := answerFirstHostKey(t, p, s)
			p.until(t, "SFTP", func() bool { return s.sftp != nil && !s.files.loading || s.status != statusConnected })
			if s.status != statusConnected {
				t.Fatalf("login: %s", s.statusText())
			}

			dst := t.TempDir()
			start := time.Now()
			a.download(s, []string{issue357Archive}, dst)
			job := a.transfers.jobs[len(a.transfers.jobs)-1]
			prompts := 0
			for !job.finished() {
				p.until(t, "a prompt or the end of the download", func() bool { return s.hostKeyQ != nil || job.finished() })
				q := s.hostKeyQ
				if q == nil {
					break
				}
				prompts++
				if q.Fingerprint != first {
					t.Fatalf("rekey asked about %s, the first login trusted %s", q.Fingerprint, first)
				}
				t.Logf("prompt %d during the download for the key trusted at login, %d of %d bytes done", prompts, job.done, archiveSize)
				switch answer {
				case "trust":
					q.Answer <- true
					s.hostKeyQ = nil
				case "reject":
					// Reject, Escape and a click outside the dialog all send false (dialogs.go).
					q.Answer <- false
					s.hostKeyQ = nil
				case "unanswered":
					// Three keepalives of 30 "seconds" go unanswered within 105 of them, 10.5 s here.
					served := srv.KeepAlives()
					holdIssue357(p, 15*time.Second)
					if job.finished() || s.status != statusConnected || srv.KeepAlives() != served {
						t.Fatalf("after the keepalive gave up: transfer %v, session %q, keepalives %d -> %d", job.state, s.statusText(), served, srv.KeepAlives())
					}
					t.Logf("the keepalive closed the client after %s, yet the session still shows %q and the transfer is stuck at %d bytes: the key exchange is blocked in the host key callback", time.Since(start).Round(time.Second), s.statusText(), job.done)
					if os.Getenv("FINALLYSHELL_ISSUE357_LONG") == "" {
						t.Log("set FINALLYSHELL_ISSUE357_LONG=1 to wait for the 5 min host key timeout")
						return
					}
					waitIssue357(t, p, 5*time.Minute+20*time.Second, func() bool { return job.finished() && s.status == statusClosed })
				}
			}
			waitIssue357(t, p, 20*time.Second, func() bool { return job.finished() && (answer == "trust" || s.status == statusClosed) })
			elapsed := time.Since(start).Round(10 * time.Millisecond)

			known, err := os.ReadFile(filepath.Join(config.Dir(), "known_hosts"))
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Count(strings.TrimSpace(string(known)), "\n") + 1
			a.bottomTab = tabTransfers
			tt := ui.NewTester(a.View, 1280, 820)
			tt.Frame()

			switch answer {
			case "trust":
				if job.state != transferDone || s.status != statusConnected {
					t.Fatalf("transfer %v (%v), session %q", job.state, job.err, s.statusText())
				}
				got := issue357FileHash(t, filepath.Join(dst, issue357Archive))
				if !bytes.Equal(got, want) {
					t.Fatalf("SHA-256 %x, want %x", got, want)
				}
				if prompts < 2 || lines != prompts+1 {
					t.Fatalf("%d prompts, %d known_hosts lines", prompts, lines)
				}
				t.Logf("download finished after %d prompts for the same key in %s, known_hosts now holds %d identical entries", prompts, elapsed, lines)
			default:
				if prompts != 1 || job.state != transferFailed || s.status != statusClosed {
					t.Fatalf("%d prompts, transfer %v (%v), session %q", prompts, job.state, job.err, s.statusText())
				}
				msg := locales.TransferFailed(transferErrorText(job.err))
				if !tt.HasText(msg) || !tt.HasText(s.statusText()) {
					t.Fatalf("missing %q or %q on screen", msg, s.statusText())
				}
				if lines != 1 {
					t.Fatalf("known_hosts has %d lines", lines)
				}
				t.Logf("after %s: %q, session %q, %d of %d bytes", elapsed, msg, s.statusText(), job.done, archiveSize)
				// The key is saved, so connecting again asks nothing and the download goes through.
				a.reconnect(s)
				p.until(t, "the second connection", func() bool {
					return s.hostKeyQ != nil || s.status == statusFailed || s.status == statusConnected && s.sftp != nil && !s.files.loading
				})
				if s.hostKeyQ != nil || s.status != statusConnected {
					t.Fatalf("second connection: prompt %v, %q", s.hostKeyQ, s.statusText())
				}
				dst2 := t.TempDir()
				a.download(s, []string{issue357Archive}, dst2)
				job2 := a.transfers.jobs[len(a.transfers.jobs)-1]
				p.until(t, "the second download", func() bool { return job2.finished() || s.hostKeyQ != nil })
				if s.hostKeyQ != nil || job2.state != transferDone {
					t.Fatalf("second download: prompt %v, transfer %v (%v)", s.hostKeyQ, job2.state, job2.err)
				}
				t.Log("after reconnecting with the saved key, rekeys pass without a prompt and the download completes")
			}
		})
	}
}

// answerFirstHostKey trusts the key asked about at login and returns its
// fingerprint.
func answerFirstHostKey(t *testing.T, p *fakePlatform, s *Session) string {
	t.Helper()
	p.until(t, "the host key question", func() bool { return s.hostKeyQ != nil || s.status == statusFailed })
	if s.status == statusFailed {
		t.Fatal(describeError(s.err))
	}
	fp := s.hostKeyQ.Fingerprint
	s.hostKeyQ.Answer <- true
	s.hostKeyQ = nil
	p.until(t, "the shell", func() bool { return s.status == statusConnected || s.status == statusFailed })
	return fp
}

// waitIssue357 is p.until with a longer deadline.
func waitIssue357(t *testing.T, p *fakePlatform, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.After(d)
	for !cond() {
		select {
		case fn := <-p.posts:
			fn()
		case <-time.After(20 * time.Millisecond):
		case <-deadline:
			t.Fatalf("still waiting after %s", d)
		}
	}
}

func writeIssue357Archive(t *testing.T, name string, size int64) []byte {
	t.Helper()
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	if _, err := io.CopyN(io.MultiWriter(f, h), rand.NewChaCha8([32]byte{3, 5, 7}), size); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return h.Sum(nil)
}

func issue357FileHash(t *testing.T, name string) []byte {
	t.Helper()
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		t.Fatal(err)
	}
	return h.Sum(nil)
}

// holdIssue357 runs the UI thread's posts for d.
func holdIssue357(p *fakePlatform, d time.Duration) {
	end := time.After(d)
	for {
		select {
		case fn := <-p.posts:
			fn()
		case <-end:
			return
		}
	}
}
