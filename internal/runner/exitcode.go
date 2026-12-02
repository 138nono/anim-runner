package runner

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

const (
	exitCodeNotFound     = 127
	exitCodeNotExec      = 126
	exitCodeSignalOffset = 128
)

// ExitCodeFromError maps a command start/wait error to a POSIX-compatible exit code.
func ExitCodeFromError(err error) int {
	if err == nil {
		return 0
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok {
			if ws.Signaled() {
				return exitCodeSignalOffset + int(ws.Signal())
			}
			return ws.ExitStatus()
		}
		if code := exitErr.ExitCode(); code >= 0 {
			return code
		}
		return 1
	}

	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return exitCodeNotFound
	}
	if errors.Is(err, os.ErrPermission) {
		return exitCodeNotExec
	}
	return 1
}
