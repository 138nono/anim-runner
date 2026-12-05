package runner

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

const (
	exitCodeNotFound = 127
	exitCodeNotExec  = 126
)

// ExitInfo holds both the POSIX exit code and, if the child was terminated by a
// signal, that terminating signal so callers can re-raise it cleanly.
type ExitInfo struct {
	Code   int
	Signal syscall.Signal
}

// ExitInfoFromError maps a command start/wait error to a POSIX-compatible exit
// code and optional terminating signal.
func ExitInfoFromError(err error) ExitInfo {
	if err == nil {
		return ExitInfo{Code: 0}
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitInfoFromExitError(exitErr)
	}

	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return ExitInfo{Code: exitCodeNotFound}
	}
	if errors.Is(err, os.ErrPermission) {
		return ExitInfo{Code: exitCodeNotExec}
	}
	return ExitInfo{Code: 1}
}

// ExitCodeFromError maps a command start/wait error to a POSIX-compatible exit code.
func ExitCodeFromError(err error) int {
	return ExitInfoFromError(err).Code
}
