package runner

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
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
	streams = streams.withDefaults()

	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Env = append(os.Environ(), "ANIM_RUNNER_ACTIVE=1")
	cmd.Stdin = streams.Stdin
	cmd.Stdout = streams.Stdout
	cmd.Stderr = streams.Stderr

	if err := cmd.Start(); err != nil {
		_, _ = fmt.Fprintf(streams.Stderr, "anim-runner: %v\n", err)
		return ExitCodeFromError(err)
	}

	sigCh := make(chan os.Signal, 4)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	done := make(chan struct{})

	go func() {
		for {
			select {
			case sig := <-sigCh:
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

	return ExitCodeFromError(err)
}
