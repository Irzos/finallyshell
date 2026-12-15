package main

import (
	"finallyshell/internal/config"
	"os"
	"path/filepath"
	"testing"
)

func TestDiagnostic357Profile(t *testing.T) {
	root := t.TempDir()
	official := filepath.Join(root, "finallyshell")
	t.Setenv("FINALLYSHELL_DIR", official)
	if err := config.SaveSettings(config.Settings{KeepAliveSeconds: 83}); err != nil {
		t.Fatal(err)
	}
	l, err := openDiagnostic(root)
	if err != nil {
		t.Fatal(err)
	}
	if config.Dir() != filepath.Join(root, "finallyshell-357") || config.LoadSettings().KeepAliveInterval() != 0 {
		t.Fatal("diagnostic profile")
	}
	if err := config.SaveSettings(config.Settings{KeepAliveSeconds: 19}); err != nil {
		t.Fatal(err)
	}
	l.Close()
	next, err := openDiagnostic(root)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if config.LoadSettings().KeepAliveInterval() != 19 || l.Path() == next.Path() {
		t.Fatal("did not preserve settings or create a new log")
	}
	if err := os.Setenv("FINALLYSHELL_DIR", official); err != nil {
		t.Fatal(err)
	}
	if config.LoadSettings().KeepAliveInterval() != 83 {
		t.Fatal("modified the installed profile")
	}
}
