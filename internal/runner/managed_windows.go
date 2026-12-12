//go:build windows

package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/138nono/anim-runner/internal/renderer"
	"github.com/138nono/anim-runner/internal/state"
	"github.com/138nono/anim-runner/internal/terminal"
)

const (
	windowsResizePollInterval  = 100 * time.Millisecond
	windowsPTYDrainIdleTimeout = 250 * time.Millisecond
	windowsPTYDrainMaxTimeout  = 2 * time.Second
	windowsPTYDrainPollTick    = 25 * time.Millisecond
)

// RunManagedResult runs the command inside a Windows ConPTY while rendering
// bottom-anchored animations and streaming normalized child output above.
// If ConPTY or Virtual Terminal console output is unavailable, it falls back
// transparently to Passthrough Mode so child execution is never blocked.
func RunManagedResult(ctx context.Context, command string, args []string, cfg ManagedConfig, fallbackIO PassthroughIO) ExitInfo {
	out := cfg.Out
	if out == nil {
		out = os.Stdout
	}

	hasTTY := cfg.HasTTYFD && terminal.IsTerminal(cfg.TTYFD)
	termW, termH := cfg.Width, cfg.Height
	if hasTTY {
		termW, termH = terminal.Size(cfg.TTYFD)
	}
	if termW <= 0 {
		termW = terminal.DefaultWidth
	}
	if termH <= 0 {
		termH = terminal.DefaultHeight
	}

	// Ensure Virtual Terminal output processing is enabled before drawing ANSI/Sixel.
	var outGuard *terminal.OutputGuard
	if hasTTY {
		outGuard = terminal.NewOutputGuard(cfg.TTYFD)
		if err := outGuard.Enable(); err != nil {
			return RunPassthroughResult(ctx, command, args, fallbackIO)
		}
		defer outGuard.Restore()
	}

	// Reserve space for the tallest state's animation + blank separator + pending line.
	footerRows := 0
	if maxR := cfg.Anims.maxRows(); maxR > 0 {
		footerRows = maxR + 2
	}

	initialCoord := computeConPTYCoord(termW, termH, footerRows)
	proc, err := startConPTY(command, args, initialCoord)
	if err != nil {
		if outGuard != nil {
			outGuard.Restore()
		}
		// Never fall back to Passthrough when rejecting unsafe .bat/.cmd arguments
		// (BatBadBut mitigation): fail explicitly instead of bypassing validation.
		if errors.Is(err, errUnsafeBatchArg) {
			_, _ = fmt.Fprintf(resolveWarnOut(cfg.WarnOut, fallbackIO.Stderr), "anim-runner: %v\n", err)
			return ExitInfo{Code: 1}
		}
		return RunPassthroughResult(ctx, command, args, fallbackIO)
	}
	defer proc.Close()

	// Register signal handling before mutating console input/cursor state so an
	// early Ctrl+C still triggers clean terminal restoration.
	sigCh := make(chan os.Signal, 4)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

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
				stdinFwd = newStdinForwarder(cfg.Stdin, proc.WriteInput)
			} else {
				_, _ = fmt.Fprintf(resolveWarnOut(cfg.WarnOut, fallbackIO.Stderr),
					"anim-runner: warning: failed to configure console input mode: %v (disabling stdin forwarding)\n", err)
			}
		} else {
			stdinFwd = newStdinForwarder(cfg.Stdin, proc.WriteInput)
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
	var ctrlCCount atomic.Int32
	interruptCh := make(chan struct{})
	var interruptOnce sync.Once

	sigDone := make(chan struct{})
	var wg sync.WaitGroup

	filter := newConPTYOutputFilter(int(initialCoord.Y), func() {
		_, _ = proc.WriteInput([]byte("\x1b[1;1R"))
	})

	// Signal and context cancellation goroutine.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case sig := <-sigCh:
				interrupted.Store(true)
				interruptOnce.Do(func() { close(interruptCh) })
				if childExited.Load() {
					continue
				}
				if sig == syscall.SIGTERM {
					proc.Terminate(143)
					continue
				}
				// First Ctrl+C sends ETX (0x03) to ConPTY so the child receives
				// CTRL_C_EVENT gracefully; a second Ctrl+C force-terminates the job.
				if ctrlCCount.Add(1) == 1 {
					if err := proc.SendCtrlC(); err != nil {
						proc.Terminate(130)
					}
				} else {
					proc.Terminate(130)
				}
			case <-ctx.Done():
				interrupted.Store(true)
				interruptOnce.Do(func() { close(interruptCh) })
				if !childExited.Load() {
					proc.Terminate(130)
				}
				return
			case <-sigDone:
				return
			}
		}
	}()

	// Window resize polling goroutine (Windows has no SIGWINCH).
	if hasTTY {
		wg.Add(1)
		go func() {
			defer wg.Done()
			prevW, prevH := termW, termH
			ticker := time.NewTicker(windowsResizePollInterval)
			defer ticker.Stop()
			for {
				select {
				case <-ticker.C:
					w, h := terminal.Size(cfg.TTYFD)
					if w != prevW || h != prevH {
						prevW, prevH = w, h
						footer.SetWidth(w)
						newCoord := computeConPTYCoord(w, h, footerRows)
						if proc.Resize(newCoord) == nil {
							filter.SetRows(int(newCoord.Y))
						}
					}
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

	// ConPTY output reader goroutine with VT normalization filter.
	var lastOutputNano atomic.Int64
	lastOutputNano.Store(time.Now().UnixNano())
	readDone := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(readDone)

		buf := make([]byte, 4096)
		for {
			n, rerr := proc.Read(buf)
			if n > 0 {
				lastOutputNano.Store(time.Now().UnixNano())
				cleaned := filter.Filter(buf[:n])
				if len(cleaned) > 0 {
					if logMatcher != nil && logMatcher.Feed(cleaned) {
						select {
						case triggerCh <- struct{}{}:
						default:
						}
					}
					_ = footer.WriteOutput(cleaned)
				}
			}
			if rerr != nil {
				if flushed := filter.Flush(); len(flushed) > 0 {
					if logMatcher != nil && logMatcher.Feed(flushed) {
						select {
						case triggerCh <- struct{}{}:
						default:
						}
					}
					_ = footer.WriteOutput(flushed)
				}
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

	// Running-state animation loop goroutine.
	stopRunning := make(chan struct{})
	var animWG sync.WaitGroup
	animWG.Add(1)
	go func() {
		defer animWG.Done()
		runAnimationLoop(ctx, stopRunning, interruptCh, triggerCh, &childExited, logMatcher, footer, cfg.Anims, cmdLabel, notifyCmdLabel, startTime, cfg.Timing.LongRunningAfter, notifyProto, cfg.Notify.OnLongRunning)
	}()

	exitCode, waitErr := proc.Wait()
	childElapsed := time.Since(startTime)
	childExited.Store(true)
	if waitErr != nil && exitCode == 0 {
		exitCode = 1
	}
	exitInfo := ExitInfo{Code: exitCode}

	// Close the ConPTY input pipe first so any blocked WriteInput unblocks
	// immediately, then stop stdin forwarding and restore console input mode.
	proc.CloseInput()
	stdinFwd.Stop()
	stdinGuard.Close()

	// Close the pseudo console while the output reader is still active so ConPTY
	// flushes buffered output cleanly. Wait using an idle timeout (reset on each
	// read chunk) capped by a hard maximum so large trailing logs are preserved
	// while lingering descendant handles cannot hang shutdown.
	conptyClosed := proc.ClosePseudoConsoleAsync()
	waitForConPTYDrain(readDone, &lastOutputNano)

	// Guarantee the output reader goroutine exits before wg.Wait().
	select {
	case <-readDone:
	default:
		proc.CloseOutput()
		<-readDone
	}
	select {
	case <-conptyClosed:
	case <-time.After(windowsPTYDrainIdleTimeout):
	}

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

	close(sigDone)
	wg.Wait()
	signal.Stop(sigCh)
	proc.Close()

	return exitInfo
}

func waitForConPTYDrain(readDone <-chan struct{}, lastOutputNano *atomic.Int64) {
	now := time.Now()
	// Anchor idle timer at child exit so a long quiet run still gets a full idle window.
	if lastOutputNano.Load() < now.UnixNano() {
		lastOutputNano.Store(now.UnixNano())
	}
	hardDeadline := now.Add(windowsPTYDrainMaxTimeout)
	ticker := time.NewTicker(windowsPTYDrainPollTick)
	defer ticker.Stop()

	for {
		select {
		case <-readDone:
			return
		case t := <-ticker.C:
			if t.After(hardDeadline) {
				return
			}
			last := time.Unix(0, lastOutputNano.Load())
			if t.Sub(last) >= windowsPTYDrainIdleTimeout {
				return
			}
		}
	}
}
