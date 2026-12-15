//go:build issue357

package app

import (
	"crypto/sha256"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"finallyshell/internal/sshtest"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Use a disposable local server on the Windows 11 ARM runner, on which
// the Windows x64 GUI can run but a nested Ubuntu VM is not assumed.
func TestNativeLoopback357(t *testing.T) {
	exe := os.Getenv("FS357_CLIENT")
	if exe == "" {
		t.Skip("no native test executable")
	}
	home := t.TempDir()
	out, err := os.Create(filepath.Join(home, "test357.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	_, err = io.CopyN(io.MultiWriter(out, h), rand.NewChaCha8([32]byte{17}), 500<<20)
	if err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	server := sshtest.StartSFTP(t, filepath.ToSlash(home))
	var line string
	// Obtain the ephemeral host key only from this process's loopback fixture.
	c, err := ssh.Dial("tcp", server.Addr(), &ssh.ClientConfig{User: "fsrepro", Auth: []ssh.AuthMethod{ssh.Password(sshtest.Password)}, HostKeyCallback: func(name string, remote net.Addr, key ssh.PublicKey) error {
		if name != server.Addr() || remote.String() != server.Addr() {
			return fmt.Errorf("wrong private fixture")
		}
		line = knownhosts.Line([]string{name}, key) + "\n"
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	for _, tc := range []struct{ name, trace, reconnect, control, rounds string }{
		{"baseline", "0", "no", "", "5"},
		{"fresh", "1", "yes", "", "5"},
		{"reuse", "1", "no", "", "5"},
		{"integrity", "1", "no", "integrity", "1"},
		{"deadline", "1", "no", "deadline", "1"},
		{"session", "1", "no", "session", "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "known_hosts"), []byte(line), 0600); err != nil {
				t.Fatal(err)
			}
			child := exec.Command(exe)
			child.Env = append(os.Environ(), "FINALLYSHELL_DIR="+dir, "FS357_IP="+server.Host, "FS357_PORT="+strconv.Itoa(server.Port), "FS357_PASSWORD="+sshtest.Password, "FS357_ROUNDS="+tc.rounds, "FS357_HASH="+fmt.Sprintf("%x", h.Sum(nil)), "FS357_TRACE="+tc.trace, "FS357_RECONNECT="+tc.reconnect, "FS357_CONTROL="+tc.control)
			output, err := child.CombinedOutput()
			t.Logf("%s", output)
			if tc.control != "" {
				if e, ok := err.(*exec.ExitError); ok && e.ExitCode() == 3 {
					return
				}
				t.Fatalf("control did not match: %v", err)
			}
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
