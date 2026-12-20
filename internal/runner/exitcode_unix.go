//go:build unix

package runner

import (
	"os"
	"os/exec"
	"syscall"
)

const exitCodeSignalOffset = 128

// ExitInfoFromSignal maps a terminating OS signal to ExitInfo preserving
// both the 128+signum exit code and Signal for WIFSIGNALED re-raising.
func ExitInfoFromSignal(sig os.Signal) ExitInfo {
	if sysSig, ok := sig.(syscall.Signal); ok && sysSig > 0 {
		return ExitInfo{
			Code:   exitCodeSignalOffset + int(sysSig),
			Signal: sysSig,
		}
	}
	return ExitInfo{
		Code:   exitCodeSignalOffset + int(syscall.SIGINT),
		Signal: syscall.SIGINT,
	}
}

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
