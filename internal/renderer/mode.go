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
	return ResolveModeWithProbe(mode, lookupEnv, nil)
}

// ResolveModeWithProbe resolves ModeAuto into a concrete backend using
// environment inspection first and falling back to an optional dynamic Sixel
// probe (such as a TTY DA1 query) when environment variables alone are
// inconclusive (e.g. IDE integrated terminals with optional image support, or
// SSH/WSL sessions where WT_SESSION is not propagated).
//
// Explicit concrete modes, terminal multiplexers (tmux/screen/zellij), and
// known non-graphics terminals bypass probing.
func ResolveModeWithProbe(mode Mode, lookupEnv func(string) (string, bool), probeSixel func() bool) Mode {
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

	// Guard against terminal multiplexers and known non-graphics terminals that
	// inherit parent env vars (WT_SESSION / KITTY_WINDOW_ID) or cannot render
	// Sixel / Kitty sequences safely. Never probe DA1 in these environments.
	if get("TMUX") != "" ||
		get("STY") != "" ||
		get("ZELLIJ") != "" ||
		strings.HasPrefix(termVal, "tmux") ||
		strings.HasPrefix(termVal, "screen") ||
		termVal == "dumb" ||
		termProg == "apple_terminal" ||
		termProg == "jetbrains-jediterm" {
		return ModeHalfBlock
	}

	// IDE integrated terminals (VS Code / Cursor / Antigravity / Windsurf) run
	// on xterm.js and may inherit parent WT_SESSION / KITTY_WINDOW_ID env vars.
	// Never trust inherited Kitty/Sixel env hints here; instead, rely solely on
	// the dynamic DA1 probe (which advertises attribute `4` when
	// `terminal.integrated.enableImages` is enabled) and fall back to halfblock.
	if get("VSCODE_INJECTION") != "" ||
		termProg == "vscode" ||
		termProg == "cursor" ||
		termProg == "antigravity" ||
		termProg == "windsurf" {
		if probeSixel != nil && probeSixel() {
			return ModeSixel
		}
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

	// Dynamic DA1 probe fallback for Sixel-capable terminals whose environment
	// variables do not identify them (e.g. Windows Terminal via WSL2/SSH).
	if probeSixel != nil && probeSixel() {
		return ModeSixel
	}

	return ModeHalfBlock
}
