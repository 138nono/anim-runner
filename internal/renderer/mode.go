package renderer

import (
	"fmt"
	"os"
	"strings"
)

// Mode identifies the terminal graphics rendering backend.
type Mode string

const (
	ModeAuto      Mode = "auto"
	ModeHalfBlock Mode = "halfblock"
	ModeSixel     Mode = "sixel"
	ModeKitty     Mode = "kitty"
)

// ParseMode validates and normalizes a renderer mode string.
// An empty string defaults to ModeAuto.
func ParseMode(raw string) (Mode, error) {
	s := Mode(strings.ToLower(strings.TrimSpace(raw)))
	switch s {
	case "":
		return ModeAuto, nil
	case ModeAuto, ModeHalfBlock, ModeSixel, ModeKitty:
		return s, nil
	default:
		return "", fmt.Errorf("unknown renderer %q (supported: auto, halfblock, sixel, kitty)", raw)
	}
}

// ResolveMode resolves ModeAuto into a concrete backend (kitty, sixel, or halfblock)
// using non-blocking environment inspection, or returns explicit concrete modes directly.
func ResolveMode(mode Mode, lookupEnv func(string) (string, bool)) Mode {
	switch mode {
	case ModeHalfBlock, ModeSixel, ModeKitty:
		return mode
	}

	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}

	get := func(k string) string {
		v, _ := lookupEnv(k)
		return strings.TrimSpace(v)
	}

	termVal := strings.ToLower(get("TERM"))
	termProg := strings.ToLower(get("TERM_PROGRAM"))

	// Guard against terminal multiplexers and IDE integrated terminals that
	// inherit parent env vars (WT_SESSION / KITTY_WINDOW_ID) but strip or do
	// not pass through Sixel / Kitty APC sequences by default.
	if get("TMUX") != "" ||
		get("STY") != "" ||
		get("ZELLIJ") != "" ||
		strings.HasPrefix(termVal, "tmux") ||
		strings.HasPrefix(termVal, "screen") ||
		get("VSCODE_INJECTION") != "" ||
		termProg == "vscode" ||
		termProg == "cursor" ||
		termProg == "apple_terminal" ||
		termProg == "jetbrains-jediterm" {
		return ModeHalfBlock
	}

	// Kitty Graphics Protocol capable terminals.
	if get("KITTY_WINDOW_ID") != "" ||
		termVal == "xterm-kitty" ||
		get("GHOSTTY_RESOURCES_DIR") != "" ||
		termVal == "xterm-ghostty" ||
		termProg == "ghostty" ||
		termProg == "wezterm" {
		return ModeKitty
	}

	// Sixel Graphics Protocol capable terminals.
	if get("WT_SESSION") != "" ||
		strings.HasPrefix(termVal, "foot") ||
		strings.HasPrefix(termVal, "mlterm") ||
		strings.HasPrefix(termVal, "yaft") ||
		termProg == "mintty" {
		return ModeSixel
	}

	return ModeHalfBlock
}
