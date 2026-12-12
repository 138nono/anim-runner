//go:build !unix && !windows

package main

import (
	"os"
	"syscall"

	"github.com/138nono/anim-runner/internal/runner"
	"github.com/138nono/anim-runner/internal/terminal"
)

func reraiseSignal(syscall.Signal) {
	// Non-Unix platforms (e.g. Windows) do not use POSIX signal re-raising.
}

func previewInterruptSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM}
}

func exitInfoFromSignal(sig os.Signal) runner.ExitInfo {
	if sig == syscall.SIGTERM {
		return runner.ExitInfo{Code: 143}
	}
	return runner.ExitInfo{Code: 130}
}

func watchPreviewTerminal(uintptr, bool, *terminal.FooterRegion) func() {
	return func() {}
}
