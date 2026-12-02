package state

import (
	"fmt"
	"time"
)

// State represents the execution lifecycle phase of a wrapped command.
type State string

const (
	Running State = "running"
	Success State = "success"
	Failure State = "failure"
)

const (
	// DefaultMinRunningDuration prevents flicker on very fast commands.
	DefaultMinRunningDuration = 250 * time.Millisecond
	// DefaultFinalDisplayDuration keeps the completion animation playing briefly before settling.
	DefaultFinalDisplayDuration = 450 * time.Millisecond
)

// Timing configures lifecycle display durations.
type Timing struct {
	MinRunning   time.Duration
	FinalDisplay time.Duration
}

// DefaultTiming returns the standard display durations for interactive runs.
func DefaultTiming() Timing {
	return Timing{
		MinRunning:   DefaultMinRunningDuration,
		FinalDisplay: DefaultFinalDisplayDuration,
	}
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
	case Running, Success, Failure:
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
	case Success:
		return fmt.Sprintf("Success: %s (%s)", command, secs)
	case Failure:
		return fmt.Sprintf("Failed (exit %d): %s (%s)", exitCode, command, secs)
	default:
		return fmt.Sprintf("%s: %s (%s)", s, command, secs)
	}
}

// RemainingMinRunning returns how much longer the running state should stay visible.
func RemainingMinRunning(elapsed, minRunning time.Duration) time.Duration {
	if minRunning <= 0 || elapsed >= minRunning {
		return 0
	}
	return minRunning - elapsed
}
