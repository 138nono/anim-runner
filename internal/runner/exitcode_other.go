//go:build !unix

package runner

import "os/exec"

func exitInfoFromExitError(exitErr *exec.ExitError) ExitInfo {
	if code := exitErr.ExitCode(); code >= 0 {
		return ExitInfo{Code: code}
	}
	return ExitInfo{Code: 1}
}
