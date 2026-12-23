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

// SanitizeStatusText strips 7-bit ANSI/OSC/DCS/APC/PM/SOS/nF terminal escape
// sequences, 8-bit C1 control sequences (including mixed 7-bit/8-bit ST
// terminators), C0/DEL/C1 control characters, Unicode BiDi controls, and
// invalid UTF-8 bytes in a single pass, while normalizing newlines and tabs
// into single spaces so status text can never inject escape sequences or break
// single-line footer row tracking.
func SanitizeStatusText(s string) string {
	if isCleanSingleLine(s) {
		return s
	}

	var b strings.Builder
	b.Grow(len(s))

	pendingBreakSpace := false
	lastWasSpace := false

	i := 0
	for i < len(s) {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			i++
			continue
		}
		i += size

		// Parse 7-bit ESC and 8-bit C1 sequences (decoded as actual Unicode C1
		// codepoints, never UTF-8 continuation bytes) in a single pass so mixed
		// 7-bit/8-bit ST terminators and interrupted sequences are handled cleanly.
		switch r {
		case 0x1b: // 7-bit ESC introducer
			i = skipESCSequence(s, i)
			continue
		case 0x9b: // 8-bit C1 CSI
			i = skipCSISequence(s, i)
			continue
		case 0x9d: // 8-bit C1 OSC
			i = skipOSCSequence(s, i)
			continue
		case 0x90, 0x98, 0x9e, 0x9f: // 8-bit C1 DCS / SOS / PM / APC
			i = skipStringSequence(s, i)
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

func skipESCSequence(s string, i int) int {
	if i >= len(s) {
		return i
	}
	next := s[i]
	switch next {
	case '[':
		return skipCSISequence(s, i+1)
	case ']':
		return skipOSCSequence(s, i+1)
	case 'P', '_', '^', 'X':
		return skipStringSequence(s, i+1)
	default:
		if next >= 0x20 && next <= 0x2f {
			// nF escape sequence: ESC <0x20..0x2F>+ <0x30..0x7E> (e.g. ESC ( B)
			j := i + 1
			for j < len(s) && s[j] >= 0x20 && s[j] <= 0x2f {
				j++
			}
			if j < len(s) && s[j] >= 0x30 && s[j] <= 0x7e {
				j++
			}
			return j
		}
		if next >= 0x30 && next <= 0x7e {
			// 2-byte ESC sequence (e.g. ESC 7, ESC 8, ESC c).
			return i + 1
		}
		// Leave repeated ESC, C0 controls, or multi-byte UTF-8 lead bytes intact
		// for the outer loop to process.
		return i
	}
}

// skipCSISequence skips ECMA-48 CSI parameter/intermediate bytes (0x20..0x3F)
// and an optional final byte (0x40..0x7E). Out-of-range runes (non-ASCII,
// other C0/C1 controls, or invalid UTF-8) terminate without being consumed.
func skipCSISequence(s string, i int) int {
	for i < len(s) {
		r2, sz2 := utf8.DecodeRuneInString(s[i:])
		if r2 == utf8.RuneError && sz2 == 1 {
			break
		}
		if r2 >= 0x20 && r2 <= 0x3f {
			i += sz2
			continue
		}
		if r2 >= 0x40 && r2 <= 0x7e {
			i += sz2
		}
		break
	}
	return i
}

// skipOSCSequence skips an OSC payload terminated by BEL (0x07), 7-bit ST
// (ESC \), or 8-bit ST (U+009C).
func skipOSCSequence(s string, i int) int {
	for i < len(s) {
		r2, sz2 := utf8.DecodeRuneInString(s[i:])
		if r2 == utf8.RuneError && sz2 == 1 {
			i++
			continue
		}
		if r2 == 0x07 || r2 == 0x9c {
			return i + sz2
		}
		if r2 == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
			return i + 2
		}
		i += sz2
	}
	return i
}

// skipStringSequence skips a DCS/SOS/PM/APC payload terminated by 7-bit ST
// (ESC \) or 8-bit ST (U+009C).
func skipStringSequence(s string, i int) int {
	for i < len(s) {
		r2, sz2 := utf8.DecodeRuneInString(s[i:])
		if r2 == utf8.RuneError && sz2 == 1 {
			i++
			continue
		}
		if r2 == 0x9c {
			return i + sz2
		}
		if r2 == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
			return i + 2
		}
		i += sz2
	}
	return i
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
	// Strip Unicode bidirectional controls (CWE-1007): overrides, isolates, and directional marks.
	if (r >= '\u202a' && r <= '\u202e') || (r >= '\u2066' && r <= '\u2069') ||
		r == '\u200e' || r == '\u200f' || r == '\u061c' {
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
