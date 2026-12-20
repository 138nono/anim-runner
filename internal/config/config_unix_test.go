//go:build unix

package config

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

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
