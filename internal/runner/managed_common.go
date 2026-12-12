package runner

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/138nono/anim-runner/internal/renderer"
	"github.com/138nono/anim-runner/internal/state"
	"github.com/138nono/anim-runner/internal/terminal"
)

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

// RunManaged executes the command inside a platform PTY (POSIX PTY on Unix,
// ConPTY on Windows) while rendering bottom-anchored animations and streaming
// child output above. If PTY startup fails, it falls back to Passthrough Mode
// so execution is never blocked.
func RunManaged(ctx context.Context, command string, args []string, cfg ManagedConfig, fallbackIO PassthroughIO) int {
	return RunManagedResult(ctx, command, args, cfg, fallbackIO).Code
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

func computeManagedDimensions(termW, termH, footerRows int) (cols, rows int) {
	cols = termW
	if cols <= 0 {
		cols = terminal.DefaultWidth
	}
	rows = termH - footerRows
	if rows < 4 {
		rows = termH
	}
	if rows <= 0 {
		rows = terminal.DefaultHeight
	}
	return cols, rows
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
