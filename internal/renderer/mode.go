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

// ReasonCode identifies why ResolveModeWithProbe selected a particular renderer.
type ReasonCode string

const (
	ReasonExplicit         ReasonCode = "explicit"
	ReasonMultiplexer      ReasonCode = "multiplexer"
	ReasonNonGraphicsTerm  ReasonCode = "non_graphics_terminal"
	ReasonIDEDetectedSixel ReasonCode = "ide_da1_sixel"
	ReasonIDEFallback      ReasonCode = "ide_no_sixel"
	ReasonEnvKitty         ReasonCode = "env_kitty"
	ReasonEnvSixel         ReasonCode = "env_sixel"
	ReasonDA1Sixel         ReasonCode = "da1_sixel"
	ReasonUnknownFallback  ReasonCode = "unknown_terminal"
)

// Diagnosis describes the resolved renderer backend together with why it was chosen.
type Diagnosis struct {
	Requested Mode
	Resolved  Mode
	Reason    ReasonCode
	Detail    string
	Probed    bool
	ProbeOK   bool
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
	return DiagnoseModeWithProbe(mode, lookupEnv, probeSixel).Resolved
}

// DiagnoseModeWithProbe performs the same resolution as ResolveModeWithProbe and
// returns structured details explaining why the renderer backend was selected.
func DiagnoseModeWithProbe(mode Mode, lookupEnv func(string) (string, bool), probeSixel func() bool) Diagnosis {
	requested := mode
	if requested == "" {
		requested = ModeAuto
	}

	switch requested {
	case ModeHalfBlock, ModeSixel, ModeKitty:
		return Diagnosis{
			Requested: requested,
			Resolved:  requested,
			Reason:    ReasonExplicit,
			Detail:    fmt.Sprintf("explicitly configured as %q", requested),
		}
	}

	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}

	get := func(k string) string {
		v, _ := lookupEnv(k)
		return strings.TrimSpace(v)
	}

	termRaw := get("TERM")
	termProgRaw := get("TERM_PROGRAM")
	termVal := strings.ToLower(termRaw)
	termProg := strings.ToLower(termProgRaw)

	// Guard against terminal multiplexers that inherit parent env vars
	// (WT_SESSION / KITTY_WINDOW_ID) or cannot render Sixel / Kitty sequences safely.
	// Never probe DA1 in these environments.
	switch {
	case get("TMUX") != "":
		return Diagnosis{Requested: requested, Resolved: ModeHalfBlock, Reason: ReasonMultiplexer, Detail: "TMUX is set (terminal multiplexer)"}
	case get("STY") != "":
		return Diagnosis{Requested: requested, Resolved: ModeHalfBlock, Reason: ReasonMultiplexer, Detail: "STY is set (GNU screen multiplexer)"}
	case get("ZELLIJ") != "":
		return Diagnosis{Requested: requested, Resolved: ModeHalfBlock, Reason: ReasonMultiplexer, Detail: "ZELLIJ is set (terminal multiplexer)"}
	case strings.HasPrefix(termVal, "tmux"):
		return Diagnosis{Requested: requested, Resolved: ModeHalfBlock, Reason: ReasonMultiplexer, Detail: fmt.Sprintf("TERM=%q indicates tmux", termRaw)}
	case strings.HasPrefix(termVal, "screen"):
		return Diagnosis{Requested: requested, Resolved: ModeHalfBlock, Reason: ReasonMultiplexer, Detail: fmt.Sprintf("TERM=%q indicates screen multiplexer", termRaw)}
	}

	// Guard against known non-graphics terminals. Never probe DA1 here.
	switch {
	case termVal == "dumb":
		return Diagnosis{Requested: requested, Resolved: ModeHalfBlock, Reason: ReasonNonGraphicsTerm, Detail: `TERM="dumb" does not support graphics protocols`}
	case termProg == "apple_terminal":
		return Diagnosis{Requested: requested, Resolved: ModeHalfBlock, Reason: ReasonNonGraphicsTerm, Detail: fmt.Sprintf("TERM_PROGRAM=%q (Apple Terminal) does not support Sixel/Kitty", termProgRaw)}
	case termProg == "jetbrains-jediterm":
		return Diagnosis{Requested: requested, Resolved: ModeHalfBlock, Reason: ReasonNonGraphicsTerm, Detail: fmt.Sprintf("TERM_PROGRAM=%q (JetBrains JediTerm) does not support Sixel/Kitty", termProgRaw)}
	}

	// IDE integrated terminals (VS Code / Cursor / Antigravity / Windsurf) run
	// on xterm.js and may inherit parent WT_SESSION / KITTY_WINDOW_ID env vars.
	// Never trust inherited Kitty/Sixel env hints here; instead, rely solely on
	// the dynamic DA1 probe (which advertises attribute `4` when
	// `terminal.integrated.enableImages` is enabled) and fall back to halfblock.
	ideHint := ""
	switch {
	case termProg == "vscode" || termProg == "cursor" || termProg == "antigravity" || termProg == "windsurf":
		ideHint = fmt.Sprintf("TERM_PROGRAM=%q", termProgRaw)
	case get("VSCODE_INJECTION") != "":
		ideHint = "VSCODE_INJECTION is set"
	}
	if ideHint != "" {
		if probeSixel != nil {
			ok := probeSixel()
			if ok {
				return Diagnosis{
					Requested: requested,
					Resolved:  ModeSixel,
					Reason:    ReasonIDEDetectedSixel,
					Detail:    fmt.Sprintf("IDE integrated terminal (%s) advertised Sixel via DA1 probe", ideHint),
					Probed:    true,
					ProbeOK:   true,
				}
			}
			return Diagnosis{
				Requested: requested,
				Resolved:  ModeHalfBlock,
				Reason:    ReasonIDEFallback,
				Detail:    fmt.Sprintf("IDE integrated terminal (%s); DA1 probe did not report Sixel support", ideHint),
				Probed:    true,
				ProbeOK:   false,
			}
		}
		return Diagnosis{
			Requested: requested,
			Resolved:  ModeHalfBlock,
			Reason:    ReasonIDEFallback,
			Detail:    fmt.Sprintf("IDE integrated terminal (%s); DA1 probe was skipped", ideHint),
			Probed:    false,
		}
	}

	// Kitty Graphics Protocol capable terminals.
	switch {
	case get("KITTY_WINDOW_ID") != "":
		return Diagnosis{Requested: requested, Resolved: ModeKitty, Reason: ReasonEnvKitty, Detail: "KITTY_WINDOW_ID is set"}
	case termVal == "xterm-kitty":
		return Diagnosis{Requested: requested, Resolved: ModeKitty, Reason: ReasonEnvKitty, Detail: fmt.Sprintf("TERM=%q", termRaw)}
	case get("GHOSTTY_RESOURCES_DIR") != "":
		return Diagnosis{Requested: requested, Resolved: ModeKitty, Reason: ReasonEnvKitty, Detail: "GHOSTTY_RESOURCES_DIR is set"}
	case termVal == "xterm-ghostty":
		return Diagnosis{Requested: requested, Resolved: ModeKitty, Reason: ReasonEnvKitty, Detail: fmt.Sprintf("TERM=%q", termRaw)}
	case termProg == "ghostty":
		return Diagnosis{Requested: requested, Resolved: ModeKitty, Reason: ReasonEnvKitty, Detail: fmt.Sprintf("TERM_PROGRAM=%q", termProgRaw)}
	case termProg == "wezterm":
		return Diagnosis{Requested: requested, Resolved: ModeKitty, Reason: ReasonEnvKitty, Detail: fmt.Sprintf("TERM_PROGRAM=%q", termProgRaw)}
	}

	// Sixel Graphics Protocol capable terminals.
	switch {
	case get("WT_SESSION") != "":
		return Diagnosis{Requested: requested, Resolved: ModeSixel, Reason: ReasonEnvSixel, Detail: "WT_SESSION is set (Windows Terminal)"}
	case strings.HasPrefix(termVal, "foot"):
		return Diagnosis{Requested: requested, Resolved: ModeSixel, Reason: ReasonEnvSixel, Detail: fmt.Sprintf("TERM=%q", termRaw)}
	case strings.HasPrefix(termVal, "mlterm"):
		return Diagnosis{Requested: requested, Resolved: ModeSixel, Reason: ReasonEnvSixel, Detail: fmt.Sprintf("TERM=%q", termRaw)}
	case strings.HasPrefix(termVal, "yaft"):
		return Diagnosis{Requested: requested, Resolved: ModeSixel, Reason: ReasonEnvSixel, Detail: fmt.Sprintf("TERM=%q", termRaw)}
	case termProg == "mintty":
		return Diagnosis{Requested: requested, Resolved: ModeSixel, Reason: ReasonEnvSixel, Detail: fmt.Sprintf("TERM_PROGRAM=%q", termProgRaw)}
	}

	// Dynamic DA1 probe fallback for Sixel-capable terminals whose environment
	// variables do not identify them (e.g. Windows Terminal via WSL2/SSH).
	if probeSixel != nil {
		ok := probeSixel()
		if ok {
			return Diagnosis{
				Requested: requested,
				Resolved:  ModeSixel,
				Reason:    ReasonDA1Sixel,
				Detail:    "DA1 terminal probe advertised Sixel support (attribute 4)",
				Probed:    true,
				ProbeOK:   true,
			}
		}
		return Diagnosis{
			Requested: requested,
			Resolved:  ModeHalfBlock,
			Reason:    ReasonUnknownFallback,
			Detail:    "no Kitty/Sixel environment hint matched and DA1 probe did not report Sixel support",
			Probed:    true,
			ProbeOK:   false,
		}
	}

	return Diagnosis{
		Requested: requested,
		Resolved:  ModeHalfBlock,
		Reason:    ReasonUnknownFallback,
		Detail:    "no Kitty/Sixel environment hint matched (DA1 probe was skipped)",
		Probed:    false,
	}
}
