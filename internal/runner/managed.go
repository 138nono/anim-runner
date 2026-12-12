//go:build unix

package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/138nono/anim-runner/internal/renderer"
	"github.com/138nono/anim-runner/internal/state"
	"github.com/138nono/anim-runner/internal/terminal"
	"github.com/creack/pty"
)

const ptyDrainTimeout = 100 * time.Millisecond

// RunManagedResult runs in Managed PTY Mode and returns full ExitInfo including
// any terminating signal so the caller can preserve WIFSIGNALED semantics.
func RunManagedResult(ctx context.Context, command string, args []string, cfg ManagedConfig, fallbackIO PassthroughIO) ExitInfo {
	out := cfg.Out
	if out == nil {
		out = os.Stdout
	}

	termW, termH := cfg.Width, cfg.Height
	if cfg.HasTTYFD && terminal.IsTerminal(cfg.TTYFD) {
		termW, termH = terminal.Size(cfg.TTYFD)
	}
	if termW <= 0 {
		termW = terminal.DefaultWidth
	}
	if termH <= 0 {
		termH = terminal.DefaultHeight
	}

	// Reserve space for the tallest state's animation + blank separator + pending line.
	footerRows := 0
	if maxR := cfg.Anims.maxRows(); maxR > 0 {
		footerRows = maxR + 2
	}

	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Env = append(os.Environ(), "ANIM_RUNNER_ACTIVE=1")
	ptmx, err := pty.StartWithSize(cmd, computePTYSize(termW, termH, footerRows))
	if err != nil {
		// Fall back transparently if PTY cannot be allocated.
		return RunPassthroughResult(ctx, command, args, fallbackIO)
	}

	footer := terminal.NewFooterRegion(out, termW)
	footer.SetCleanupSequence(cfg.Anims.cleanupSequence())
	_ = footer.Start()
	defer footer.Restore()

	var stdinGuard *terminal.InputGuard
	var stdinFwd *stdinForwarder
	if cfg.Stdin != nil {
		stdinFD := cfg.Stdin.Fd()
		if terminal.IsTerminal(stdinFD) {
			guard := terminal.NewInputGuard(stdinFD)
			if err := guard.Enable(); err == nil {
				stdinGuard = guard
				stdinFwd = newStdinForwarder(cfg.Stdin, ptmx)
			} else {
				_, _ = fmt.Fprintf(resolveWarnOut(cfg.WarnOut, fallbackIO.Stderr),
					"anim-runner: warning: failed to configure terminal input mode: %v (disabling stdin forwarding)\n", err)
			}
		} else {
			stdinFwd = newStdinForwarder(cfg.Stdin, ptmx)
		}
	}
	defer stdinGuard.Close()
	defer stdinFwd.Stop()
	stdinFwd.Start()

	cmdLabel := formatCommandLabel(command, args)
	notifyCmdLabel := formatNotifyCommand(command, args)
	startTime := time.Now()

	var interrupted atomic.Bool
	var childExited atomic.Bool
	var childStopped atomic.Bool
	sigCh := make(chan os.Signal, 4)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT, syscall.SIGHUP)
	interruptCh := make(chan struct{})
	var interruptOnce sync.Once

	tstpCh := make(chan os.Signal, 2)
	signal.Notify(tstpCh, syscall.SIGTSTP)

	contCh := make(chan os.Signal, 2)
	signal.Notify(contCh, syscall.SIGCONT)

	sigDone := make(chan struct{})
	var wg sync.WaitGroup

	// Signal forwarding and job-control (SIGTSTP / SIGCONT) goroutine.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case sig := <-sigCh:
				interrupted.Store(true)
				interruptOnce.Do(func() { close(interruptCh) })
				forwardSignalToChild(cmd.Process, sig)
				if childStopped.Swap(false) {
					forwardSignalToChild(cmd.Process, syscall.SIGCONT)
				}
			case <-tstpCh:
				if interrupted.Load() || childExited.Load() {
					continue
				}
				stdinFwd.Pause()
				// The child runs in its own PTY session (orphaned pgrp), where
				// SIG_DFL SIGTSTP is ignored by POSIX; use SIGSTOP so it pauses.
				childStopped.Store(true)
				forwardSignalToChild(cmd.Process, syscall.SIGSTOP)
				footer.Suspend()
				stdinGuard.Restore()
				// Go's runtime keeps its signal handler installed for SIGTSTP
				// even after signal.Reset (and treats default SIGTSTP as _SigIgn),
				// so self-stop using uncatchable SIGSTOP instead.
				_ = syscall.Kill(os.Getpid(), syscall.SIGSTOP)
			case <-contCh:
				if childExited.Load() {
					continue
				}
				if interrupted.Load() {
					if childStopped.Swap(false) {
						forwardSignalToChild(cmd.Process, syscall.SIGCONT)
					}
					continue
				}
				// Re-apply input mode, sync PTY size, and redraw footer cleanly after fg.
				stdinReady := true
				if stdinGuard != nil {
					if err := stdinGuard.Enable(); err != nil {
						stdinReady = false
					} else {
						stdinReady = stdinGuard.Active()
					}
				}
				if cfg.HasTTYFD && terminal.IsTerminal(cfg.TTYFD) {
					w, h := terminal.Size(cfg.TTYFD)
					footer.SetWidth(w)
					_ = pty.Setsize(ptmx, computePTYSize(w, h, footerRows))
				}
				if !cfg.HasTTYFD || terminal.IsForegroundTTY(cfg.TTYFD) {
					footer.Resume()
				}
				childStopped.Store(false)
				forwardSignalToChild(cmd.Process, syscall.SIGCONT)
				if stdinReady {
					stdinFwd.Start()
				}
			case <-sigDone:
				return
			}
		}
	}()

	// Window resize (SIGWINCH) goroutine when attached to a live TTY.
	var winchCh chan os.Signal
	if cfg.HasTTYFD && terminal.IsTerminal(cfg.TTYFD) {
		winchCh = make(chan os.Signal, 2)
		signal.Notify(winchCh, syscall.SIGWINCH)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-winchCh:
					w, h := terminal.Size(cfg.TTYFD)
					footer.SetWidth(w)
					_ = pty.Setsize(ptmx, computePTYSize(w, h, footerRows))
				case <-sigDone:
					return
				}
			}
		}()
	}

	logMatcher := cfg.LogMatcher
	if logMatcher == nil && len(cfg.LogRules) > 0 {
		lm, lmErr := state.NewLogMatcher(cfg.LogRules)
		if lmErr != nil {
			_, _ = fmt.Fprintf(resolveWarnOut(cfg.WarnOut, fallbackIO.Stderr), "anim-runner: warning: invalid log_rules: %v (disabling log triggers)\n", lmErr)
		} else {
			logMatcher = lm
		}
	}
	triggerCh := make(chan struct{}, 1)

	// PTY output reader goroutine.
	readDone := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(readDone)
		buf := make([]byte, 4096)
		for {
			n, rerr := ptmx.Read(buf)
			if n > 0 {
				if logMatcher != nil && logMatcher.Feed(buf[:n]) {
					select {
					case triggerCh <- struct{}{}:
					default:
					}
				}
				_ = footer.WriteOutput(buf[:n])
			}
			// On Linux, closing the PTY slave raises syscall.EIO on master reads;
			// flush any trailing unterminated log line before ending the stream.
			if rerr != nil {
				if logMatcher != nil && logMatcher.Flush() {
					select {
					case triggerCh <- struct{}{}:
					default:
					}
				}
				return
			}
		}
	}()

	notifyProto := terminal.NotifyOff
	if cfg.Notify.Protocol != terminal.NotifyOff && hasAnyNotifyTrigger(cfg.Notify, cfg.LogRules) {
		notifyProto = terminal.ResolveNotifyMode(cfg.Notify.Protocol, nil)
	}

	// Running-state animation loop goroutine (transitions to log_rules or long_running).
	stopRunning := make(chan struct{})
	var animWG sync.WaitGroup
	animWG.Add(1)
	go func() {
		defer animWG.Done()
		runAnimationLoop(ctx, stopRunning, interruptCh, triggerCh, &childExited, logMatcher, footer, cfg.Anims, cmdLabel, notifyCmdLabel, startTime, cfg.Timing.LongRunningAfter, notifyProto, cfg.Notify.OnLongRunning)
	}()

	waitErr := cmd.Wait()
	childElapsed := time.Since(startTime)
	childExited.Store(true)
	exitInfo := ExitInfoFromError(waitErr)

	// Stop forwarding stdin and restore TTY input mode immediately after child
	// exit so no keystrokes are consumed during completion display.
	stdinFwd.Stop()
	stdinGuard.Close()

	// Drain remaining PTY output cleanly, then close ptmx so reader cannot leak.
	select {
	case <-readDone:
	case <-time.After(ptyDrainTimeout):
	}
	_ = ptmx.Close()

	// Ensure minimum running display time unless interrupted.
	if !interrupted.Load() && ctx.Err() == nil {
		if rem := state.RemainingMinRunning(time.Since(startTime), cfg.Timing.MinRunning); rem > 0 {
			sleepOrCancel(ctx, rem, interruptCh)
		}
	}

	close(stopRunning)
	animWG.Wait()

	finalState := state.FromExitCode(exitInfo.Code)
	finalAnim := cfg.Anims.forState(finalState)
	elapsed := time.Since(startTime)

	// Play completion animation briefly unless interrupted.
	if !interrupted.Load() && ctx.Err() == nil && cfg.Timing.FinalDisplay > 0 {
		playCompletion(ctx, interruptCh, footer, finalAnim, finalState, cmdLabel, elapsed, exitInfo.Code, cfg.Timing.FinalDisplay)
	}

	// Leave the final static frame and status text cleanly in scrollback history.
	finalStatus := state.FormatStatus(finalState, cmdLabel, time.Since(startTime), exitInfo.Code)
	var finalFrame renderer.PrebakedFrame
	if finalAnim != nil {
		finalFrame = finalAnim.FinalFrame()
	}
	finalLines := renderer.ComposeFinalLines(finalFrame, finalStatus, footer.Width())
	footer.Finish(finalLines)

	// Emit opt-in completion notification after final frame & cursor restoration.
	if !interrupted.Load() && ctx.Err() == nil && cfg.Notify.OnComplete && notifyProto != terminal.NotifyOff && childElapsed >= cfg.Notify.MinDuration {
		notifyMsg := "anim-runner: " + state.FormatStatus(finalState, notifyCmdLabel, childElapsed, exitInfo.Code)
		footer.WriteNotification(terminal.FormatNotification(notifyProto, notifyMsg))
	}

	// Shut down signal/resize/reader goroutines cleanly before unregistering signal
	// handlers so no in-flight handler interacts with stopped channels.
	close(sigDone)
	wg.Wait()
	signal.Stop(sigCh)
	signal.Stop(tstpCh)
	signal.Stop(contCh)
	if winchCh != nil {
		signal.Stop(winchCh)
	}

	return exitInfo
}

func forwardSignalToChild(proc *os.Process, sig os.Signal) {
	if proc == nil {
		return
	}
	if sysSig, ok := sig.(syscall.Signal); ok {
		if err := syscall.Kill(-proc.Pid, sysSig); err == nil {
			return
		}
	}
	_ = proc.Signal(sig)
}

func computePTYSize(termW, termH, footerRows int) *pty.Winsize {
	cols, rows := computeManagedDimensions(termW, termH, footerRows)
	return &pty.Winsize{
		Cols: clampUint16(cols),
		Rows: clampUint16(rows),
	}
}

func clampUint16(v int) uint16 {
	if v < 1 {
		return 1
	}
	if v > 65535 {
		return 65535
	}
	return uint16(v)
}
