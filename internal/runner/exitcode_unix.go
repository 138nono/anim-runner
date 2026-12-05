//go:build unix

package runner

import (
	"os/exec"
	"syscall"
)

const exitCodeSignalOffset = 128

func exitInfoFromExitError(exitErr *exec.ExitError) ExitInfo {
	if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok {
		if ws.Signaled() {
			sig := ws.Signal()
			return ExitInfo{
				Code:   exitCodeSignalOffset + int(sig),
				Signal: sig,
			}
		}
		return ExitInfo{Code: ws.ExitStatus()}
	}
	if code := exitErr.ExitCode(); code >= 0 {
		return ExitInfo{Code: code}
	}
	return ExitInfo{Code: 1}
}
