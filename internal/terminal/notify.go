package terminal

import (
	"fmt"
	"os"
	"strings"
	"unicode/utf8"
)

// NotifyMode identifies the terminal notification protocol to emit.
type NotifyMode string

const (
	// NotifyOff disables all notification escape sequences.
	NotifyOff NotifyMode = "off"
	// NotifyAuto selects an appropriate protocol from terminal environment variables.
	NotifyAuto NotifyMode = "auto"
	// NotifyBell emits the standard terminal bell (\a / 0x07).
	NotifyBell NotifyMode = "bell"
	// NotifyOSC9 emits an OSC 9 notification (iTerm2 / WezTerm / Mintty / ConEmu).
	NotifyOSC9 NotifyMode = "osc9"
	// NotifyOSC99 emits a Kitty Desktop Notification Protocol OSC 99 sequence (Kitty / Ghostty / foot).
	NotifyOSC99 NotifyMode = "osc99"
)

const maxNotifyMessageRunes = 200

// ParseNotifyMode validates and normalizes a notification protocol string.
// An empty string defaults to NotifyAuto.
func ParseNotifyMode(raw string) (NotifyMode, error) {
	s := NotifyMode(strings.ToLower(strings.TrimSpace(raw)))
	switch s {
	case "":
		return NotifyAuto, nil
	case NotifyOff, NotifyAuto, NotifyBell, NotifyOSC9, NotifyOSC99:
		return s, nil
	default:
		return "", fmt.Errorf("unknown notify_protocol %q (supported: auto, bell, osc9, osc99, off)", raw)
	}
}

// NotifyDiagnosis describes the resolved notification protocol together with why it was chosen.
type NotifyDiagnosis struct {
	Requested NotifyMode
	Resolved  NotifyMode
	Detail    string
}

// ResolveNotifyMode resolves NotifyAuto into a concrete safe notification protocol
// using non-blocking environment inspection, or returns explicit concrete modes directly.
func ResolveNotifyMode(mode NotifyMode, lookupEnv func(string) (string, bool)) NotifyMode {
	return DiagnoseNotifyMode(mode, lookupEnv).Resolved
}

// DiagnoseNotifyMode performs the same resolution as ResolveNotifyMode and
// returns structured details explaining why the notification protocol was selected.
func DiagnoseNotifyMode(mode NotifyMode, lookupEnv func(string) (string, bool)) NotifyDiagnosis {
	requested := mode
	if requested == "" {
		requested = NotifyAuto
	}

	switch requested {
	case NotifyOff, NotifyBell, NotifyOSC9, NotifyOSC99:
		return NotifyDiagnosis{
			Requested: requested,
			Resolved:  requested,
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

	if termVal == "dumb" {
		return NotifyDiagnosis{
			Requested: requested,
			Resolved:  NotifyOff,
			Detail:    `TERM="dumb" disables terminal notifications`,
		}
	}

	// Guard against terminal multiplexers and IDE integrated terminals where raw
	// OSC 9 / OSC 99 sequences are dropped or may leak without passthrough.
	// Fall back safely to BEL (\a).
	switch {
	case get("TMUX") != "":
		return NotifyDiagnosis{Requested: requested, Resolved: NotifyBell, Detail: "TMUX is set; falling back safely to bell"}
	case get("STY") != "":
		return NotifyDiagnosis{Requested: requested, Resolved: NotifyBell, Detail: "STY is set (GNU screen); falling back safely to bell"}
	case get("ZELLIJ") != "":
		return NotifyDiagnosis{Requested: requested, Resolved: NotifyBell, Detail: "ZELLIJ is set; falling back safely to bell"}
	case strings.HasPrefix(termVal, "tmux"):
		return NotifyDiagnosis{Requested: requested, Resolved: NotifyBell, Detail: fmt.Sprintf("TERM=%q indicates tmux; falling back safely to bell", termRaw)}
	case strings.HasPrefix(termVal, "screen"):
		return NotifyDiagnosis{Requested: requested, Resolved: NotifyBell, Detail: fmt.Sprintf("TERM=%q indicates screen; falling back safely to bell", termRaw)}
	case get("VSCODE_INJECTION") != "":
		return NotifyDiagnosis{Requested: requested, Resolved: NotifyBell, Detail: "VSCODE_INJECTION is set; falling back safely to bell"}
	case termProg == "vscode" || termProg == "cursor" || termProg == "antigravity" || termProg == "windsurf" || termProg == "apple_terminal" || termProg == "jetbrains-jediterm":
		return NotifyDiagnosis{Requested: requested, Resolved: NotifyBell, Detail: fmt.Sprintf("TERM_PROGRAM=%q; falling back safely to bell", termProgRaw)}
	}

	// Kitty Desktop Notification Protocol (OSC 99).
	switch {
	case get("KITTY_WINDOW_ID") != "":
		return NotifyDiagnosis{Requested: requested, Resolved: NotifyOSC99, Detail: "KITTY_WINDOW_ID is set (Kitty OSC 99)"}
	case termVal == "xterm-kitty":
		return NotifyDiagnosis{Requested: requested, Resolved: NotifyOSC99, Detail: fmt.Sprintf("TERM=%q (Kitty OSC 99)", termRaw)}
	case get("GHOSTTY_RESOURCES_DIR") != "":
		return NotifyDiagnosis{Requested: requested, Resolved: NotifyOSC99, Detail: "GHOSTTY_RESOURCES_DIR is set (OSC 99)"}
	case termVal == "xterm-ghostty":
		return NotifyDiagnosis{Requested: requested, Resolved: NotifyOSC99, Detail: fmt.Sprintf("TERM=%q (OSC 99)", termRaw)}
	case termProg == "ghostty":
		return NotifyDiagnosis{Requested: requested, Resolved: NotifyOSC99, Detail: fmt.Sprintf("TERM_PROGRAM=%q (OSC 99)", termProgRaw)}
	case strings.HasPrefix(termVal, "foot"):
		return NotifyDiagnosis{Requested: requested, Resolved: NotifyOSC99, Detail: fmt.Sprintf("TERM=%q (OSC 99)", termRaw)}
	}

	// ConEmu / iTerm2 style OSC 9 notifications.
	// Note: Windows Terminal (WT_SESSION) supports OSC 9;4 / 9;9 subcommands,
	// but many builds silently drop plain OSC 9;<message> toasts; therefore
	// auto falls back safely to BEL on Windows Terminal and osc9 remains
	// available via explicit configuration (--notify-protocol osc9).
	switch termProg {
	case "iterm.app", "wezterm", "mintty":
		return NotifyDiagnosis{Requested: requested, Resolved: NotifyOSC9, Detail: fmt.Sprintf("TERM_PROGRAM=%q (OSC 9)", termProgRaw)}
	}

	if get("WT_SESSION") != "" {
		return NotifyDiagnosis{
			Requested: requested,
			Resolved:  NotifyBell,
			Detail:    `WT_SESSION is set (auto falls back safely to bell; set notify_protocol = "osc9" to force OSC 9)`,
		}
	}

	// Unknown terminal: fall back to standard BEL so unsupported terminals never
	// render garbled OSC text.
	return NotifyDiagnosis{
		Requested: requested,
		Resolved:  NotifyBell,
		Detail:    "no OSC 9/99 terminal matched; falling back safely to bell",
	}
}

// FormatNotification formats a terminal notification escape sequence for the
// given concrete NotifyMode. Any control characters in message are sanitized so
// child command text cannot inject or break escape sequences.
func FormatNotification(mode NotifyMode, message string) string {
	switch mode {
	case NotifyBell:
		return "\a"
	case NotifyOSC9:
		sanitized := sanitizeNotifyMessage(message)
		if sanitized == "" {
			sanitized = "anim-runner"
		}
		// Ensure the payload never starts with "<digits>;", which ConEmu and
		// compatible terminals reserve for numeric subcommands (e.g. 1;..12;, 4; progress, 9; CWD).
		if hasLeadingDigitsSemicolon(sanitized) {
			sanitized = "anim-runner: " + sanitized
		}
		return "\x1b]9;" + sanitized + "\x1b\\"
	case NotifyOSC99:
		sanitized := sanitizeNotifyMessage(message)
		if sanitized == "" {
			sanitized = "anim-runner"
		}
		return "\x1b]99;;" + sanitized + "\x1b\\"
	default:
		return ""
	}
}

// sanitizeNotifyMessage strips C0/C1/DEL control characters (including ESC, BEL,
// CR, LF, ST) and clamps length to keep OSC payloads safe and compact.
func sanitizeNotifyMessage(s string) string {
	var b strings.Builder
	b.Grow(min(len(s), maxNotifyMessageRunes*4))

	runes := 0
	prevSpace := false
	for _, r := range s {
		if !utf8.ValidRune(r) || r == utf8.RuneError {
			continue
		}
		if r == '\r' || r == '\n' || r == '\t' {
			if !prevSpace && b.Len() > 0 {
				if runes >= maxNotifyMessageRunes {
					break
				}
				b.WriteByte(' ')
				runes++
				prevSpace = true
			}
			continue
		}
		// Strip C0 (< 0x20), DEL (0x7f), and C1 (0x80..0x9f, including CSI/ST).
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			continue
		}
		if r == ' ' {
			if prevSpace || b.Len() == 0 {
				continue
			}
			prevSpace = true
		} else {
			prevSpace = false
		}
		if runes >= maxNotifyMessageRunes {
			break
		}
		b.WriteRune(r)
		runes++
	}
	return strings.TrimSpace(b.String())
}

func hasLeadingDigitsSemicolon(s string) bool {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return i > 0 && i < len(s) && s[i] == ';'
}
