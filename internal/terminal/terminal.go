package terminal

import (
	"os"
	"strings"

	"golang.org/x/term"
)

const (
	// HideCursor hides the terminal cursor while animating.
	HideCursor = "\x1b[?25l"
	// ShowCursor restores cursor visibility.
	ShowCursor = "\x1b[?25h"
	// ResetAttrs resets all ANSI text/color attributes.
	ResetAttrs = "\x1b[0m"
	// ClearToEOS clears from the cursor position to the end of the screen.
	ClearToEOS = "\x1b[J"
	// DefaultWidth is used when terminal width cannot be queried.
	DefaultWidth = 80
	// DefaultHeight is used when terminal height cannot be queried.
	DefaultHeight = 24
)

// IsTerminal reports whether the given file descriptor is attached to a TTY.
func IsTerminal(fd uintptr) bool {
	return term.IsTerminal(int(fd))
}

// Size returns the current terminal width and height, falling back to safe defaults.
func Size(fd uintptr) (width, height int) {
	w, h, err := term.GetSize(int(fd))
	if err != nil || w <= 0 || h <= 0 {
		return DefaultWidth, DefaultHeight
	}
	return w, h
}

// ShouldBypassEnv reports whether environment variables indicate a non-interactive
// or unsupported terminal where animation should be bypassed automatically.
func ShouldBypassEnv(lookupEnv func(string) (string, bool)) bool {
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}
	if v, ok := lookupEnv("CI"); ok && strings.TrimSpace(v) != "" && strings.ToLower(strings.TrimSpace(v)) != "false" && strings.TrimSpace(v) != "0" {
		return true
	}
	if v, ok := lookupEnv("TERM"); ok && strings.EqualFold(strings.TrimSpace(v), "dumb") {
		return true
	}
	if v, ok := lookupEnv("ANIM_RUNNER_DISABLE"); ok && strings.TrimSpace(v) != "" && strings.TrimSpace(v) != "0" {
		return true
	}
	return false
}
