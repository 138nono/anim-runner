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
	// DefaultCellPixelWidth is the fallback cell width in pixels for graphics protocols.
	DefaultCellPixelWidth = 9
	// DefaultCellPixelHeight is the fallback cell height in pixels for graphics protocols.
	DefaultCellPixelHeight = 18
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

// MaxAnimationRows returns the maximum safe animation height in terminal rows
// for a viewport of termHeight lines, leaving space for logs and separators.
func MaxAnimationRows(termHeight, fallback int) int {
	if termHeight <= 0 {
		return fallback
	}
	maxRows := termHeight - 4
	if maxRows < 2 {
		return 2
	}
	return maxRows
}

// BypassEnvReasons returns human-readable reasons why environment variables
// instruct anim-runner to bypass Managed Mode. An empty slice means no bypass
// environment variable is active.
func BypassEnvReasons(lookupEnv func(string) (string, bool)) []string {
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}
	var reasons []string
	if v, ok := lookupEnv("ANIM_RUNNER_DISABLE"); ok && strings.TrimSpace(v) != "" && strings.TrimSpace(v) != "0" {
		reasons = append(reasons, "ANIM_RUNNER_DISABLE is set")
	}
	if v, ok := lookupEnv("CI"); ok && strings.TrimSpace(v) != "" && strings.ToLower(strings.TrimSpace(v)) != "false" && strings.TrimSpace(v) != "0" {
		reasons = append(reasons, "CI is set")
	}
	if v, ok := lookupEnv("TERM"); ok && strings.EqualFold(strings.TrimSpace(v), "dumb") {
		reasons = append(reasons, `TERM="dumb"`)
	}
	return reasons
}

// ShouldBypassEnv reports whether environment variables indicate a non-interactive
// or unsupported terminal where animation should be bypassed automatically.
func ShouldBypassEnv(lookupEnv func(string) (string, bool)) bool {
	return len(BypassEnvReasons(lookupEnv)) > 0
}
