package runner

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
)

// PassthroughIO holds the standard streams for Passthrough Mode.
type PassthroughIO struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

func (p PassthroughIO) withDefaults() PassthroughIO {
	if p.Stdin == nil {
		p.Stdin = os.Stdin
	}
	if p.Stdout == nil {
		p.Stdout = os.Stdout
	}
	if p.Stderr == nil {
		p.Stderr = os.Stderr
	}
	return p
}

// RunPassthrough executes the command directly without PTY or animation control,
// preserving stdin/stdout/stderr transparency and returning the exact exit code.
func RunPassthrough(ctx context.Context, command string, args []string, streams PassthroughIO) int {
	return RunPassthroughResult(ctx, command, args, streams).Code
}

// RunPassthroughResult executes the command directly and returns full ExitInfo
// including any terminating signal.
func RunPassthroughResult(ctx context.Context, command string, args []string, streams PassthroughIO) ExitInfo {
	streams = streams.withDefaults()

	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Env = append(os.Environ(), "ANIM_RUNNER_ACTIVE=1")
	cmd.Stdin = streams.Stdin
	cmd.Stdout = streams.Stdout
	cmd.Stderr = streams.Stderr

	if err := cmd.Start(); err != nil {
		_, _ = fmt.Fprintf(streams.Stderr, "anim-runner: %v\n", err)
		return ExitInfoFromError(err)
	}

	// Catch SIGINT so anim-runner waits for the child to exit cleanly, but do NOT
	// forward SIGINT: in Passthrough Mode the child shares the foreground process
	// group and already receives Ctrl+C directly from the terminal driver.
	// Forward SIGTERM and SIGHUP, which may be directed specifically at anim-runner.
	sigCh := make(chan os.Signal, 4)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case sig := <-sigCh:
				if sig == syscall.SIGINT {
					continue
				}
				if cmd.Process != nil {
					_ = cmd.Process.Signal(sig)
				}
			case <-done:
				return
			}
		}
	}()

	err := cmd.Wait()
	close(done)
	signal.Stop(sigCh)
	wg.Wait()

	return ExitInfoFromError(err)
}
