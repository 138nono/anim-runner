//go:build unix

package main

import (
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/138nono/anim-runner/internal/runner"
	"github.com/138nono/anim-runner/internal/terminal"
)

func reraiseSignal(sig syscall.Signal) {
	if sig == 0 {
		return
	}
	// Re-raise the child's terminating signal after terminal restoration so parent
	// shells observe WIFSIGNALED (e.g. aborting `for` loops on Ctrl+C).
	signal.Reset(sig)
	_ = syscall.Kill(os.Getpid(), sig)
	// Allow the kernel to deliver the process-directed signal before falling back
	// to os.Exit in case the signal is ignored.
	time.Sleep(100 * time.Millisecond)
}

func previewInterruptSignals() []os.Signal {
	return []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}
}

func exitInfoFromSignal(sig os.Signal) runner.ExitInfo {
	if sysSig, ok := sig.(syscall.Signal); ok && sysSig > 0 {
		return runner.ExitInfo{
			Code:   128 + int(sysSig),
			Signal: sysSig,
		}
	}
	return runner.ExitInfo{
		Code:   128 + int(syscall.SIGINT),
		Signal: syscall.SIGINT,
	}
}

func watchPreviewTerminal(ttyFD uintptr, hasTTY bool, footer *terminal.FooterRegion) func() {
	contCh := make(chan os.Signal, 2)
	signal.Notify(contCh, syscall.SIGCONT)

	var winchCh chan os.Signal
	if hasTTY {
		winchCh = make(chan os.Signal, 2)
		signal.Notify(winchCh, syscall.SIGWINCH)
	}

	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-winchCh:
				w, _ := terminal.Size(ttyFD)
				footer.SetWidth(w)
			case <-contCh:
				if hasTTY {
					w, _ := terminal.Size(ttyFD)
					footer.SetWidth(w)
				}
				footer.Resume()
			case <-done:
				return
			}
		}
	}()

	return func() {
		close(done)
		signal.Stop(contCh)
		if winchCh != nil {
			signal.Stop(winchCh)
		}
		wg.Wait()
	}
}
