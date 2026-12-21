package state

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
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
	command = SanitizeStatusText(command)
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
		return fmt.Sprintf("%s: %s (%s)", SanitizeStatusText(string(s)), command, secs)
	}
}

// FormatStatusWithLabel formats a single-line status message with a custom
// prefix label (used when a log-keyword trigger rule is active).
func FormatStatusWithLabel(label, command string, elapsed time.Duration) string {
	lbl := strings.TrimSpace(SanitizeStatusText(label))
	if lbl == "" {
		lbl = "Running"
	}
	command = SanitizeStatusText(command)
	return fmt.Sprintf("%s: %s (%.1fs)", lbl, command, elapsed.Seconds())
}

// SanitizeStatusText strips ANSI/OSC/DCS/APC terminal escape sequences,
// 8-bit C1 control sequences, C0/DEL/C1 control characters, BiDi overrides,
// and invalid UTF-8 bytes, while normalizing newlines and tabs into single
// spaces so status text can never inject escape sequences or break single-line
// footer row tracking.
func SanitizeStatusText(s string) string {
	if isCleanSingleLine(s) {
		return s
	}

	// Strip 7-bit ESC-prefixed CSI/OSC/DCS/APC/PM/SOS/nF sequences first.
	cleaned := StripANSI(s)

	var b strings.Builder
	b.Grow(len(cleaned))

	pendingBreakSpace := false
	lastWasSpace := false

	i := 0
	for i < len(cleaned) {
		r, size := utf8.DecodeRuneInString(cleaned[i:])
		if r == utf8.RuneError && size == 1 {
			i++
			continue
		}
		i += size

		// Skip 8-bit C1 control sequences decoded as actual Unicode C1 codepoints
		// (never triggered by UTF-8 continuation bytes of multi-byte characters).
		switch r {
		case 0x9b: // C1 CSI: skip parameters until final byte 0x40..0x7E
			for i < len(cleaned) {
				r2, sz2 := utf8.DecodeRuneInString(cleaned[i:])
				if r2 == utf8.RuneError && sz2 == 1 {
					i++
					continue
				}
				i += sz2
				if r2 >= 0x40 && r2 <= 0x7e {
					break
				}
			}
			continue
		case 0x9d: // C1 OSC: skip until BEL (0x07) or C1 ST (0x9C)
			for i < len(cleaned) {
				r2, sz2 := utf8.DecodeRuneInString(cleaned[i:])
				if r2 == utf8.RuneError && sz2 == 1 {
					i++
					continue
				}
				i += sz2
				if r2 == 0x07 || r2 == 0x9c {
					break
				}
			}
			continue
		case 0x90, 0x98, 0x9e, 0x9f: // C1 DCS / SOS / PM / APC: skip until C1 ST (0x9C)
			for i < len(cleaned) {
				r2, sz2 := utf8.DecodeRuneInString(cleaned[i:])
				if r2 == utf8.RuneError && sz2 == 1 {
					i++
					continue
				}
				i += sz2
				if r2 == 0x9c {
					break
				}
			}
			continue
		}

		if isLineBreakOrTab(r) {
			if b.Len() > 0 && !lastWasSpace {
				pendingBreakSpace = true
			}
			continue
		}

		if isUnsafeStatusRune(r) {
			continue
		}

		if r == ' ' {
			pendingBreakSpace = false
			b.WriteByte(' ')
			lastWasSpace = true
			continue
		}

		if pendingBreakSpace {
			if !lastWasSpace {
				b.WriteByte(' ')
			}
			pendingBreakSpace = false
		}
		b.WriteRune(r)
		lastWasSpace = false
	}

	return b.String()
}

func isCleanSingleLine(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if isLineBreakOrTab(r) || isUnsafeStatusRune(r) {
			return false
		}
	}
	return true
}

func isLineBreakOrTab(r rune) bool {
	switch r {
	case '\r', '\n', '\t', '\v', '\f', 0x85, '\u2028', '\u2029':
		return true
	default:
		return false
	}
}

func isUnsafeStatusRune(r rune) bool {
	if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
		return true
	}
	// Strip Unicode bidirectional override/isolate controls (CWE-1007).
	if (r >= '\u202a' && r <= '\u202e') || (r >= '\u2066' && r <= '\u2069') {
		return true
	}
	return false
}

// RemainingMinRunning returns how much longer the running state should stay visible.
func RemainingMinRunning(elapsed, minRunning time.Duration) time.Duration {
	if minRunning <= 0 || elapsed >= minRunning {
		return 0
	}
	return minRunning - elapsed
}
