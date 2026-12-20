//go:build !unix

package runner

import (
	"os"
	"os/exec"
	"syscall"
)

// ExitInfoFromSignal maps a terminating OS signal to a POSIX-compatible exit code.
func ExitInfoFromSignal(sig os.Signal) ExitInfo {
	if sig == syscall.SIGTERM {
		return ExitInfo{Code: 143}
	}
	return ExitInfo{Code: 130}
}

func exitInfoFromExitError(exitErr *exec.ExitError) ExitInfo {
	if code := exitErr.ExitCode(); code >= 0 {
		return ExitInfo{Code: code}
	}
	return ExitInfo{Code: 1}
}
