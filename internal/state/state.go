package state

import (
	"fmt"
	"strings"
	"time"
)

// State represents the execution lifecycle phase of a wrapped command.
type State string

const (
	Running     State = "running"
	LongRunning State = "long_running"
	Success     State = "success"
	Failure     State = "failure"
)

const (
	// DefaultMinRunningDuration prevents flicker on very fast commands.
	DefaultMinRunningDuration = 250 * time.Millisecond
	// DefaultFinalDisplayDuration keeps the completion animation playing briefly before settling.
	DefaultFinalDisplayDuration = 450 * time.Millisecond
	// DefaultLongRunningAfter switches from running to long_running after this elapsed time.
	DefaultLongRunningAfter = 5 * time.Second
)

// Timing configures lifecycle display durations.
type Timing struct {
	MinRunning       time.Duration
	FinalDisplay     time.Duration
	LongRunningAfter time.Duration
}

// DefaultTiming returns the standard display durations for interactive runs.
func DefaultTiming() Timing {
	return Timing{
		MinRunning:       DefaultMinRunningDuration,
		FinalDisplay:     DefaultFinalDisplayDuration,
		LongRunningAfter: DefaultLongRunningAfter,
	}
}

// All returns all supported lifecycle states in display order.
func All() []State {
	return []State{Running, LongRunning, Success, Failure}
}

// Parse converts a state name string to a validated State.
func Parse(raw string) (State, error) {
	s := State(strings.ToLower(strings.TrimSpace(raw)))
	if !s.Valid() {
		return "", fmt.Errorf("unknown state %q (supported: running, long_running, success, failure)", raw)
	}
	return s, nil
}

// FromExitCode maps a child process exit code to Success or Failure.
func FromExitCode(code int) State {
	if code == 0 {
		return Success
	}
	return Failure
}

// Valid reports whether s is a known lifecycle state.
func (s State) Valid() bool {
	switch s {
	case Running, LongRunning, Success, Failure:
		return true
	default:
		return false
	}
}

// FormatStatus returns a concise single-line status string for the state.
func FormatStatus(s State, command string, elapsed time.Duration, exitCode int) string {
	secs := fmt.Sprintf("%.1fs", elapsed.Seconds())
	switch s {
	case Running:
		return fmt.Sprintf("Running: %s (%s)", command, secs)
	case LongRunning:
		return fmt.Sprintf("Still running: %s (%s)", command, secs)
	case Success:
		return fmt.Sprintf("Success: %s (%s)", command, secs)
	case Failure:
		return fmt.Sprintf("Failed (exit %d): %s (%s)", exitCode, command, secs)
	default:
		return fmt.Sprintf("%s: %s (%s)", s, command, secs)
	}
}

// FormatStatusWithLabel formats a single-line status message with a custom
// prefix label (used when a log-keyword trigger rule is active).
func FormatStatusWithLabel(label, command string, elapsed time.Duration) string {
	lbl := strings.TrimSpace(label)
	if lbl == "" {
		lbl = "Running"
	}
	return fmt.Sprintf("%s: %s (%.1fs)", lbl, command, elapsed.Seconds())
}

// RemainingMinRunning returns how much longer the running state should stay visible.
func RemainingMinRunning(elapsed, minRunning time.Duration) time.Duration {
	if minRunning <= 0 || elapsed >= minRunning {
		return 0
	}
	return minRunning - elapsed
}
