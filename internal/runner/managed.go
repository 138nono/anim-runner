//go:build unix

package runner

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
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

// Animations bundles pre-baked animations for each lifecycle state and optional log triggers.
type Animations struct {
	Running     *renderer.PrebakedAnimation
	LongRunning *renderer.PrebakedAnimation
	Success     *renderer.PrebakedAnimation
	Failure     *renderer.PrebakedAnimation
	Triggers    []*renderer.PrebakedAnimation
}

func (a Animations) triggerAt(idx int) *renderer.PrebakedAnimation {
	if idx >= 0 && idx < len(a.Triggers) && a.Triggers[idx] != nil {
		return a.Triggers[idx]
	}
	if a.LongRunning != nil {
		return a.LongRunning
	}
	return a.Running
}

func (a Animations) forState(s state.State) *renderer.PrebakedAnimation {
	switch s {
	case state.LongRunning:
		return a.LongRunning
	case state.Success:
		return a.Success
	case state.Failure:
		return a.Failure
	default:
		return a.Running
	}
}

func (a Animations) maxRows() int {
	m := 0
	for _, anim := range []*renderer.PrebakedAnimation{a.Running, a.LongRunning, a.Success, a.Failure} {
		if anim != nil && anim.Rows > m {
			m = anim.Rows
		}
	}
	for _, anim := range a.Triggers {
		if anim != nil && anim.Rows > m {
			m = anim.Rows
		}
	}
	return m
}

func (a Animations) cleanupSequence() string {
	for _, anim := range []*renderer.PrebakedAnimation{a.Running, a.LongRunning, a.Success, a.Failure} {
		if seq := anim.CleanupSequence(); seq != "" {
			return seq
		}
	}
	for _, anim := range a.Triggers {
		if seq := anim.CleanupSequence(); seq != "" {
			return seq
		}
	}
	return ""
}

// ManagedConfig configures Managed PTY execution.
type ManagedConfig struct {
	Stdin      *os.File
	Out        io.Writer
	WarnOut    io.Writer
	TTYFD      uintptr
	HasTTYFD   bool
	Width      int
	Height     int
	Timing     state.Timing
	Anims      Animations
	LogRules   []state.TriggerRule
	LogMatcher *state.LogMatcher
	Notify     NotifyConfig
}

// RunManaged executes the command inside a Linux PTY while rendering
// bottom-anchored animations and streaming child output above.
// If PTY startup fails, it falls back to Passthrough Mode so execution is never blocked.
func RunManaged(ctx context.Context, command string, args []string, cfg ManagedConfig, fallbackIO PassthroughIO) int {
	return RunManagedResult(ctx, command, args, cfg, fallbackIO).Code
}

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

func runAnimationLoop(
	ctx context.Context,
	stop <-chan struct{},
	interrupt <-chan struct{},
	trigger <-chan struct{},
	childExited *atomic.Bool,
	logMatcher *state.LogMatcher,
	footer *terminal.FooterRegion,
	anims Animations,
	cmdLabel string,
	notifyCmdLabel string,
	startTime time.Time,
	longRunningAfter time.Duration,
	notifyProto terminal.NotifyMode,
	notifyOnLongRunning bool,
) {
	activeState := state.Running
	activeAnim := anims.Running
	activeTriggerIdx := -1
	activeTriggerLabel := ""
	frameIdx := 0
	longRunningNotified := false

	drainLogNotifications := func(elapsed time.Duration) {
		if logMatcher == nil || notifyProto == terminal.NotifyOff {
			return
		}
		for _, rule := range logMatcher.DrainNotifications() {
			notifyMsg := "anim-runner: " + state.FormatStatusWithLabel(rule.EffectiveLabel(), notifyCmdLabel, elapsed)
			footer.WriteNotification(terminal.FormatNotification(notifyProto, notifyMsg))
		}
	}

	for {
		elapsed := time.Since(startTime)
		// Any rule recorded in logMatcher was matched while reading child output;
		// always reflect it without re-checking childExited to avoid scheduling races.
		if logMatcher != nil {
			if idx, rule, ok := logMatcher.Active(); ok && idx != activeTriggerIdx {
				activeTriggerIdx = idx
				activeTriggerLabel = rule.EffectiveLabel()
				activeAnim = anims.triggerAt(idx)
				frameIdx = 0
			}
			drainLogNotifications(elapsed)
		}

		if activeTriggerIdx < 0 && activeState == state.Running && !childExited.Load() && longRunningAfter > 0 && elapsed >= longRunningAfter && anims.LongRunning != nil {
			activeState = state.LongRunning
			activeAnim = anims.LongRunning
			frameIdx = 0
		}

		if notifyOnLongRunning && notifyProto != terminal.NotifyOff && !longRunningNotified && !childExited.Load() && longRunningAfter > 0 && elapsed >= longRunningAfter {
			longRunningNotified = true
			notifyMsg := "anim-runner: " + state.FormatStatus(state.LongRunning, notifyCmdLabel, elapsed, 0)
			footer.WriteNotification(terminal.FormatNotification(notifyProto, notifyMsg))
		}

		var frame renderer.PrebakedFrame
		delay := 100 * time.Millisecond
		if activeAnim != nil && len(activeAnim.Frames) > 0 {
			frame = activeAnim.FrameAt(frameIdx)
			if frame.Delay > 0 {
				delay = frame.Delay
			}
			frameIdx++
		}

		// Clamp frame sleep so slow-frame running/trigger GIFs wake promptly at longRunningAfter.
		needLongRunningVisual := activeTriggerIdx < 0 && activeState == state.Running && anims.LongRunning != nil
		needLongRunningNotify := notifyOnLongRunning && notifyProto != terminal.NotifyOff && !longRunningNotified
		if !childExited.Load() && longRunningAfter > 0 && elapsed < longRunningAfter && (needLongRunningVisual || needLongRunningNotify) {
			if untilSwitch := longRunningAfter - elapsed; untilSwitch < delay {
				delay = untilSwitch
			}
		}

		var status string
		if activeTriggerIdx >= 0 {
			status = state.FormatStatusWithLabel(activeTriggerLabel, cmdLabel, elapsed)
		} else {
			status = state.FormatStatus(activeState, cmdLabel, elapsed, 0)
		}
		lines := renderer.ComposeLines(frame, status, footer.Width())
		footer.RenderFooter(lines)

		timer := time.NewTimer(delay)
		select {
		case <-stop:
			timer.Stop()
			// Drain any log_rules notifications captured before PTY EOF so fast commands
			// (e.g. MinRunning == 0) never drop a matched rule notification.
			drainLogNotifications(time.Since(startTime))
			return
		case <-interrupt:
			timer.Stop()
			return
		case <-ctx.Done():
			timer.Stop()
			return
		case <-trigger:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func playCompletion(
	ctx context.Context,
	interrupt <-chan struct{},
	footer *terminal.FooterRegion,
	anim *renderer.PrebakedAnimation,
	st state.State,
	cmdLabel string,
	elapsed time.Duration,
	exitCode int,
	duration time.Duration,
) {
	deadline := time.Now().Add(duration)
	status := state.FormatStatus(st, cmdLabel, elapsed, exitCode)

	if anim == nil || len(anim.Frames) == 0 {
		footer.RenderFooter(renderer.ComposeLines(renderer.PrebakedFrame{}, status, footer.Width()))
		sleepOrCancel(ctx, duration, interrupt)
		return
	}

	frameIdx := 0
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return
		}
		frame := anim.FrameAt(frameIdx)
		frameIdx++
		footer.RenderFooter(renderer.ComposeLines(frame, status, footer.Width()))

		wait := frame.Delay
		if wait <= 0 {
			wait = 100 * time.Millisecond
		}
		if wait > remaining {
			wait = remaining
		}
		if !sleepOrCancel(ctx, wait, interrupt) {
			return
		}
	}
}

func sleepOrCancel(ctx context.Context, d time.Duration, interrupt <-chan struct{}) bool {
	if d <= 0 {
		return true
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-interrupt:
		return false
	case <-ctx.Done():
		return false
	}
}

func resolveWarnOut(primary, fallback io.Writer) io.Writer {
	if primary != nil {
		return primary
	}
	if fallback != nil {
		return fallback
	}
	return os.Stderr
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
	cols := termW
	if cols <= 0 {
		cols = terminal.DefaultWidth
	}
	rows := termH - footerRows
	if rows < 4 {
		rows = termH
	}
	if rows <= 0 {
		rows = terminal.DefaultHeight
	}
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

func formatCommandLabel(command string, args []string) string {
	if len(args) == 0 {
		return command
	}
	return command + " " + strings.Join(args, " ")
}

// formatNotifyCommand builds a compact, secret-safe command label for OS
// desktop notifications by keeping only the command basename and an optional
// safe subcommand token (never exposing flags, URLs, tokens, or script bodies).
func formatNotifyCommand(command string, args []string) string {
	base := strings.TrimSpace(command)
	if base != "" {
		base = filepath.Base(base)
	}
	if len(args) > 0 && isSafeNotifySubcommand(args[0]) {
		return base + " " + args[0]
	}
	return base
}

func isSafeNotifySubcommand(arg string) bool {
	if arg == "" || len(arg) > 32 || strings.HasPrefix(arg, "-") {
		return false
	}
	for i := 0; i < len(arg); i++ {
		c := arg[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if !isAlpha && !isDigit && c != '_' && c != '-' {
			return false
		}
	}
	return true
}
