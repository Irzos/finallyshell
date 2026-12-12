package app

import (
	"bytes"

	"os"
	"path/filepath"
	"testing"
	"time"

	"finallyshell/internal/config"
	"finallyshell/internal/sshtest"
)

// Withhold only the replies to keepalive@openssh.com. The test server
// keeps serving reads and never initiates a disconnect. Set
// FINALLYSHELL_ISSUE357_KEEPALIVE=default for the full timeout, or
// use 1 for a one-second interval and start downloading immediately.
func TestIssue357ActiveKeepAlive(t *testing.T) {
	timing := os.Getenv("FINALLYSHELL_ISSUE357_KEEPALIVE")
	if timing == "" {
		t.Skip("requires a 512 MiB fixture and real keepalive timers")
	}
	home := filepath.ToSlash(t.TempDir())
	const large = "large.tar.gz"
	want := writeLargeIssue357File(t, filepath.Join(home, large), 512<<20)
	small := writeLargeIssue357File(t, filepath.Join(home, issue357Archive), 16<<10)
	for _, mode := range []string{"respond", "silent", "off"} {
		t.Run(mode, func(t *testing.T) {
			// Keep the transfer in flight longer than the four-second short test.
			var writes int
			srv := sshtest.StartSFTPWithReplyHook(t, home, func() {
				writes++
				if writes%32 == 0 {
					time.Sleep(10 * time.Millisecond)
				}
			})
			a, p := testApp(t)
			defer a.CloseAll()
			if mode != "respond" {
				srv.StopAnswering()
			}
			fullTimeout := mode == "silent" && timing == "default"
			switch {
			case mode == "off":
				a.settings.SetKeepAliveInterval(0)
			case !fullTimeout:
				a.settings.SetKeepAliveInterval(1)
			}
			h := &config.Host{ID: "issue357", Addr: srv.Host, Port: srv.Port, User: "tester", Auth: config.AuthPassword}
			a.hosts.Add(h)
			s := connectQuiet(t, a, p, h)
			login := time.Now()
			ended := make(chan error, 1)
			client := s.client
			go func() { ended <- client.Wait() }()
			p.until(t, "SFTP", func() bool { return s.sftp != nil && !s.files.loading })
			checkIssue357Download(t, a, p, s, small)
			t.Logf("16 KiB SHA-256 matches, keepalive=%v", a.keepAlive())
			if fullTimeout {
				// Start a second before the third timeout at 30*3+15 seconds.
				holdIssue357(p, time.Until(login.Add(104*time.Second)))
			}
			start := time.Now()
			dst := t.TempDir()
			a.download(s, []string{large}, dst)
			job := a.transfers.jobs[len(a.transfers.jobs)-1]
			waitIssue357(t, p, time.Minute, job.finished)
			elapsed, age := time.Since(start), time.Since(login)
			if s.hostKeyQ != nil {
				t.Fatal("unexpected prompt")
			}
			if job.state != transferDone || s.status != statusConnected || !bytes.Equal(issue357FileHash(t, filepath.Join(dst, large)), want) {
				t.Fatalf("transfer %v, session %s at %d", job.err, s.statusText(), job.done)
			}
			t.Logf("512 MiB SHA-256 matches after %v, SSH connected for %v", elapsed, age)
			if mode == "silent" {
				if n := srv.KeepAlives(); n != 1 {
					t.Fatalf("keepalive requests %v", n)
				}
				select {
				case err := <-ended:
					t.Fatalf("connection ended during download %v", err)
				default:
				}
			}
		})
	}
}
