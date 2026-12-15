//go:build issue357

package sshx

import (
	"log"
	"net"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
)

// dial357 can leave the complete dial path unchanged. With tracing,
// only the TCP connection is wrapped. The two synthetic controls
// require an explicit choice and only exist in this tagged build.
func dial357(addr string, cfg *ssh.ClientConfig) (*ssh.Client, error) {
	if os.Getenv("FS357_TRACE") != "1" {
		return ssh.Dial("tcp", addr, cfg)
	}
	raw, err := net.DialTimeout("tcp", addr, cfg.Timeout)
	if err != nil {
		return nil, err
	}
	sock := &observer357{Conn: raw, start: time.Now(), id: next357.Add(1), control: os.Getenv("FS357_CONTROL")}
	c, ch, r, err := ssh.NewClientConn(sock, addr, cfg)
	if err != nil {
		return nil, err
	}
	return ssh.NewClient(c, ch, r), nil
}

var next357 atomic.Int64

type observer357 struct {
	net.Conn
	id      int64
	start   time.Time
	rx, tx  atomic.Int64
	closed  atomic.Bool
	control string
}

func (c *observer357) Read(p []byte) (int, error) {
	n, e := c.Conn.Read(p)
	rx := c.rx.Add(int64(n))
	// Calibrate the evidence collected on an otherwise healthy stream.
	// Never change traffic sent to the test peer.
	if c.control != "" && rx >= 48<<20 && e == nil && n >= 1024 {
		switch c.control {
		case "integrity":
			log.Printf("SYNTHETIC received-buffer bit flip after TCP read at rx=%d", rx)
			p[n/2] ^= 1
		case "deadline":
			log.Printf("SYNTHETIC set expired read deadline at rx=%d", rx)
			if err := c.SetReadDeadline(time.Now().Add(-time.Second)); err != nil {
				log.Fatal(err)
			}
		}
		c.control = ""
	}
	if e != nil {
		log.Printf("tcp.Read conn=%d +%v rx=%d err=%v", c.id, time.Since(c.start), rx, e)
	}
	return n, e
}

func (c *observer357) Write(p []byte) (int, error) {
	n, e := c.Conn.Write(p)
	tx := c.tx.Add(int64(n))
	if e != nil {
		log.Printf("tcp.Write conn=%d +%v tx=%d err=%v", c.id, time.Since(c.start), tx, e)
	}
	return n, e
}

func (c *observer357) Close() error {
	if c.closed.Swap(true) {
		return c.Conn.Close()
	}
	elapsed := time.Since(c.start)
	var pcs [12]uintptr
	n := runtime.Callers(2, pcs[:])
	err := c.Conn.Close()
	frames := runtime.CallersFrames(pcs[:n])
	var stack []string
	for {
		f, more := frames.Next()
		stack = append(stack, f.Function)
		if !more {
			break
		}
	}
	log.Printf("tcp.Close conn=%d +%v rx=%d tx=%d by %s", c.id, elapsed, c.rx.Load(), c.tx.Load(), strings.Join(stack, " <- "))
	return err
}
