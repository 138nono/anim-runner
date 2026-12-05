//go:build unix

package main

import (
	"os"
	"os/signal"
	"syscall"
	"time"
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
