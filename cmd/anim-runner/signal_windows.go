//go:build windows

package main

import (
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/138nono/anim-runner/internal/runner"
	"github.com/138nono/anim-runner/internal/terminal"
)

const previewResizePollInterval = 100 * time.Millisecond

func reraiseSignal(syscall.Signal) {
	// Windows does not use POSIX signal re-raising.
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

func watchPreviewTerminal(ttyFD uintptr, hasTTY bool, footer *terminal.FooterRegion) func() {
	if !hasTTY || !terminal.IsTerminal(ttyFD) {
		return func() {}
	}

	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		prevW, _ := terminal.Size(ttyFD)
		ticker := time.NewTicker(previewResizePollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				w, _ := terminal.Size(ttyFD)
				if w != prevW {
					prevW = w
					footer.SetWidth(w)
				}
			case <-done:
				return
			}
		}
	}()

	return func() {
		close(done)
		wg.Wait()
	}
}
