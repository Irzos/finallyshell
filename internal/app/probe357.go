//go:build issue357

package app

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"finallyshell/internal/config"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// Probe357 runs only in the disposable test build. It starts from the
// real application's ready callback, after the main window is created.
// The fixture's host key must already be in the test known_hosts.
func (a *App) Probe357() {
	log.SetFlags(log.Ltime | log.Lmicroseconds | log.LUTC)
	ip := net.ParseIP(os.Getenv("FS357_IP"))
	rounds, _ := strconv.Atoi(os.Getenv("FS357_ROUNDS"))
	port, _ := strconv.Atoi(os.Getenv("FS357_PORT"))
	if ip == nil || (!ip.IsLoopback() && !ip.IsPrivate()) || rounds < 1 || port <= 0 || os.Getenv("FINALLYSHELL_DIR") == "" || os.Getenv("FS357_PASSWORD") == "" || len(os.Getenv("FS357_HASH")) != 64 {
		log.Fatal("invalid fixture")
	}
	a.settings.SetKeepAliveInterval(0)
	a.saveHosts = func(*config.Store) error { return nil }
	h := &config.Host{ID: "fixture357", Name: "Test host", User: "fsrepro", Addr: ip.String(), Port: port, Auth: config.AuthPassword, NoMonitor: os.Getenv("FS357_MONITOR") == "off"}
	a.passwords[h.ID] = os.Getenv("FS357_PASSWORD")
	a.hosts.Add(h)
	a.openSession(h)
	s := a.current()
	a.bottomTab = tabTransfers
	log.Printf("native GUI, %s %s/%s GOMAXPROCS=%d keepalive=%s monitor=%t", runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.GOMAXPROCS(0), a.keepAlive().Interval, execAllowed(h))
	go func() {
		if err := a.run357(s, rounds); err != nil {
			if errors.Is(err, errControl357) {
				log.Print("EXPECTED synthetic interruption; not a spontaneous disconnect")
				time.Sleep(300 * time.Millisecond)
				os.Exit(3)
			}
			log.Printf("FAIL: %v", err)
			// Let any outstanding Wait and event callbacks log before teardown.
			time.Sleep(3 * time.Second)
			os.Exit(1)
		}
		log.Printf("PASS: %d downloads", rounds)
		a.post(func() { a.CloseAll(); os.Exit(0) })
	}()
}

var errControl357 = errors.New("matched control")

// UI state is read and updated on the event thread. Do not join a
// worker or read the file on that thread.
func (a *App) run357(s *Session, rounds int) error {
	ui := func(f func()) {
		ready := make(chan struct{})
		a.post(func() { defer close(ready); f() })
		<-ready
	}
	wait := func(d time.Duration, f func() bool) error {
		end := time.Now().Add(d)
		for time.Now().Before(end) {
			var done bool
			var err error
			ui(func() {
				done = f()
				switch {
				case s.hostKeyQ != nil:
					err = errors.New("unexpected trust prompt")
				case s.status == statusFailed || s.status == statusClosed:
					err = fmt.Errorf("terminal ended: %v, status=%s", s.err, s.statusText())
				case s.files.err != nil:
					err = fmt.Errorf("file listing: %w", s.files.err)
				}
			})
			if err != nil || done {
				return err
			}
			time.Sleep(20 * time.Millisecond)
		}
		return errors.New("test timed out")
	}
	const name = "test357.tar.gz"
	var client *ssh.Client
	var sshEnd chan error
	control := os.Getenv("FS357_CONTROL")
	for round := 1; round <= rounds; round++ {
		if round == 1 || os.Getenv("FS357_RECONNECT") == "yes" {
			if round > 1 {
				ui(func() { a.reconnect(s) })
			}
			if err := wait(30*time.Second, func() bool { return s.status == statusConnected && s.sftp != nil && !s.files.loading }); err != nil {
				return err
			}
			ui(func() {
				client = s.client
				c, sc := s.client, s.sftp
				ended := make(chan error, 1)
				sshEnd = ended
				go func() { err := c.Wait(); log.Printf("ssh.Wait=%v", err); ended <- err }()
				go func() { log.Printf("sftp.Wait=%v", sc.Wait()) }()
			})
			meta := client.Conn.(ssh.AlgorithmsConnMetadata)
			log.Printf("ready server=%s cipher=%s", client.ServerVersion(), meta.Algorithms().Read.Cipher)
		}
		dst, err := os.MkdirTemp(os.Getenv("FINALLYSHELL_DIR"), "download-")
		if err != nil {
			return err
		}
		var job *transferJob
		start := time.Now()
		ui(func() {
			before := len(a.transfers.jobs)
			a.download(s, []string{name}, dst)
			if len(a.transfers.jobs) > before {
				job = a.transfers.jobs[before]
			}
		})
		if job == nil {
			return errors.New("no transfer enqueued")
		}
		canceled := false
		err = wait(140*time.Second, func() bool {
			if control == "session" && !canceled && job.done >= 32<<20 {
				log.Printf("SYNTHETIC cancel session context at progress=%d", job.done)
				canceled = true
				s.cancel()
			}
			return job.finished()
		})
		elapsed := time.Since(start)
		if control != "" {
			var why error
			select {
			case why = <-sshEnd:
			case <-time.After(3 * time.Second):
				return errors.New("SSH did not terminate in control")
			}
			matched := false
			for i := 0; i < 100 && !matched; i++ {
				ui(func() {
					matched = s.status == statusClosed && errors.Is(s.err, errConnectionLost) && job.state == transferFailed && errors.Is(job.err, sftp.ErrSSHFxConnectionLost)
				})
				if !matched {
					time.Sleep(20 * time.Millisecond)
				}
			}
			ui(func() {
				log.Printf("control=%s terminal=%q SFTP=%v reported=%d elapsed=%s SSH=%v", control, s.statusText(), job.err, job.done, elapsed, why)
			})
			if !matched {
				return errors.New("both UI errors required in control")
			}
			switch control {
			case "integrity":
				matched = why != nil && strings.Contains(why.Error(), "message authentication failed")
			case "deadline":
				matched = errors.Is(why, os.ErrDeadlineExceeded)
			case "session":
				matched = errors.Is(why, net.ErrClosed)
			default:
				matched = false
			}
			if !matched {
				return errors.New("unexpected cause in control")
			}
			return errControl357
		}
		var done int64
		var monitor bool
		ui(func() {
			done = job.done
			monitor = s.stats.OK
			if job.state != transferDone || err != nil {
				err = fmt.Errorf("round=%d status=%q transfer=%v state=%d done=%d elapsed=%v detail=%v", round, s.statusText(), job.err, job.state, done, elapsed, err)
			}
		})
		if err != nil {
			return err
		}
		if !connectionAlive(client) {
			return errors.New("post-download SSH probe failed")
		}
		f, err := os.Open(filepath.Join(dst, name))
		if err != nil {
			return err
		}
		hash := sha256.New()
		size, err := io.Copy(hash, f)
		f.Close()
		if err != nil {
			return err
		}
		if fmt.Sprintf("%x", hash.Sum(nil)) != os.Getenv("FS357_HASH") || size != done {
			return errors.New("bad download")
		}
		log.Printf("round=%d bytes=%d elapsed=%.3fs throughput=%.2f MB/s SHA256=ok ssh=ok stats=%t", round, size, elapsed.Seconds(), float64(size)/elapsed.Seconds()/1e6, monitor)
		if err := os.RemoveAll(dst); err != nil {
			return err
		}
	}
	return nil
}
