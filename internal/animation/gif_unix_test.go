//go:build unix

package animation

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestDecodeFile_RejectsFIFOWithoutBlocking(t *testing.T) {
	dir := t.TempDir()
	fifoPath := filepath.Join(dir, "pipe.gif")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}

	_, err := DecodeFile(fifoPath, DefaultOptions())
	if err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("DecodeFile(FIFO) error = %v, want 'not a regular file'", err)
	}
}
