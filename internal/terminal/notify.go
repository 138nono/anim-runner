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

// ResolveNotifyMode resolves NotifyAuto into a concrete safe notification protocol
// using non-blocking environment inspection, or returns explicit concrete modes directly.
func ResolveNotifyMode(mode NotifyMode, lookupEnv func(string) (string, bool)) NotifyMode {
	switch mode {
	case NotifyOff, NotifyBell, NotifyOSC9, NotifyOSC99:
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

	if termVal == "dumb" {
		return NotifyOff
	}

	// Guard against terminal multiplexers and IDE integrated terminals where raw
	// OSC 9 / OSC 99 sequences are dropped or may leak without passthrough.
	// Fall back safely to BEL (\a).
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
		return NotifyBell
	}

	// Kitty Desktop Notification Protocol (OSC 99).
	if get("KITTY_WINDOW_ID") != "" ||
		termVal == "xterm-kitty" ||
		get("GHOSTTY_RESOURCES_DIR") != "" ||
		termVal == "xterm-ghostty" ||
		termProg == "ghostty" ||
		strings.HasPrefix(termVal, "foot") {
		return NotifyOSC99
	}

	// ConEmu / iTerm2 style OSC 9 notifications.
	// Note: Windows Terminal (WT_SESSION) supports OSC 9;4 / 9;9 subcommands,
	// but many builds silently drop plain OSC 9;<message> toasts; therefore
	// auto falls back safely to BEL on Windows Terminal and osc9 remains
	// available via explicit configuration (--notify-protocol osc9).
	if termProg == "iterm.app" ||
		termProg == "wezterm" ||
		termProg == "mintty" {
		return NotifyOSC9
	}

	// Unknown terminal: fall back to standard BEL so unsupported terminals never
	// render garbled OSC text.
	return NotifyBell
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
