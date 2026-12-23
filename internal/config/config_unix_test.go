//go:build unix

package config

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestLoad_RejectsFIFOWithoutBlockingAndAllowsSymlink(t *testing.T) {
	dir := t.TempDir()
	fifoPath := filepath.Join(dir, "pipe.toml")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}

	if _, err := Load(fifoPath); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("Load(FIFO) error = %v, want 'not a regular file'", err)
	}

	realCfg := filepath.Join(dir, "real.toml")
	if err := os.WriteFile(realCfg, []byte("[default]\nheight = 8\n"), 0o600); err != nil {
		t.Fatalf("write real.toml: %v", err)
	}
	linkCfg := filepath.Join(dir, "link.toml")
	if err := os.Symlink(realCfg, linkCfg); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	cfg, err := Load(linkCfg)
	if err != nil {
		t.Fatalf("Load(symlink) error = %v", err)
	}
	if cfg.Default.Height != 8 {
		t.Errorf("Load(symlink) Height = %d, want 8", cfg.Default.Height)
	}
}

func TestCheckGIFPaths_RejectsFIFO(t *testing.T) {
	dir := t.TempDir()
	fifoPath := filepath.Join(dir, "pipe.gif")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}

	raw := `
[default]
running_gif = "pipe.gif"
`
	cfg, err := Parse([]byte(raw), dir)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	issues := cfg.CheckGIFPaths()
	if len(issues) != 1 {
		t.Fatalf("CheckGIFPaths() returned %d issues (%v), want 1", len(issues), issues)
	}
	if !strings.Contains(issues[0], "not a regular file") {
		t.Errorf("issue = %q, want 'not a regular file'", issues[0])
	}
}
