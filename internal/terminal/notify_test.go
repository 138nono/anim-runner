package terminal

import (
	"bytes"
	"strings"
	"testing"
)

func TestParseNotifyMode(t *testing.T) {
	tests := []struct {
		raw     string
		want    NotifyMode
		wantErr bool
	}{
		{raw: "", want: NotifyAuto},
		{raw: "  ", want: NotifyAuto},
		{raw: "auto", want: NotifyAuto},
		{raw: "BELL", want: NotifyBell},
		{raw: "osc9", want: NotifyOSC9},
		{raw: "OSC99", want: NotifyOSC99},
		{raw: "off", want: NotifyOff},
		{raw: "invalid", wantErr: true},
	}

	for _, tc := range tests {
		got, err := ParseNotifyMode(tc.raw)
		if (err != nil) != tc.wantErr {
			t.Errorf("ParseNotifyMode(%q) err = %v, wantErr=%v", tc.raw, err, tc.wantErr)
			continue
		}
		if !tc.wantErr && got != tc.want {
			t.Errorf("ParseNotifyMode(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestResolveNotifyMode(t *testing.T) {
	env := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) {
			v, ok := m[k]
			return v, ok
		}
	}

	tests := []struct {
		name string
		mode NotifyMode
		vars map[string]string
		want NotifyMode
	}{
		{
			name: "explicit concrete modes pass through",
			mode: NotifyOSC9,
			vars: map[string]string{"TMUX": "/tmp/tmux"},
			want: NotifyOSC9,
		},
		{
			name: "explicit off stays off",
			mode: NotifyOff,
			vars: map[string]string{"KITTY_WINDOW_ID": "1"},
			want: NotifyOff,
		},
		{
			name: "dumb terminal disables auto",
			mode: NotifyAuto,
			vars: map[string]string{"TERM": "dumb"},
			want: NotifyOff,
		},
		{
			name: "kitty resolves to osc99",
			mode: NotifyAuto,
			vars: map[string]string{"KITTY_WINDOW_ID": "1"},
			want: NotifyOSC99,
		},
		{
			name: "ghostty resolves to osc99",
			mode: NotifyAuto,
			vars: map[string]string{"TERM_PROGRAM": "ghostty"},
			want: NotifyOSC99,
		},
		{
			name: "foot resolves to osc99",
			mode: NotifyAuto,
			vars: map[string]string{"TERM": "foot-extra"},
			want: NotifyOSC99,
		},
		{
			name: "windows terminal falls back safely to bell on auto",
			mode: NotifyAuto,
			vars: map[string]string{"WT_SESSION": "abc-123"},
			want: NotifyBell,
		},
		{
			name: "iterm2 resolves to osc9",
			mode: NotifyAuto,
			vars: map[string]string{"TERM_PROGRAM": "iTerm.app"},
			want: NotifyOSC9,
		},
		{
			name: "wezterm resolves to osc9",
			mode: NotifyAuto,
			vars: map[string]string{"TERM_PROGRAM": "WezTerm"},
			want: NotifyOSC9,
		},
		{
			name: "tmux guards against osc and falls back to bell",
			mode: NotifyAuto,
			vars: map[string]string{"WT_SESSION": "abc", "TMUX": "/tmp/tmux-1000"},
			want: NotifyBell,
		},
		{
			name: "vscode integrated terminal falls back to bell",
			mode: NotifyAuto,
			vars: map[string]string{"WT_SESSION": "abc", "TERM_PROGRAM": "vscode"},
			want: NotifyBell,
		},
		{
			name: "unknown terminal falls back safely to bell",
			mode: NotifyAuto,
			vars: map[string]string{"TERM": "xterm-256color"},
			want: NotifyBell,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveNotifyMode(tc.mode, env(tc.vars)); got != tc.want {
				t.Errorf("ResolveNotifyMode(%q) = %q, want %q", tc.mode, got, tc.want)
			}
		})
	}
}

func TestFormatNotification(t *testing.T) {
	if got := FormatNotification(NotifyOff, "hello"); got != "" {
		t.Errorf("NotifyOff = %q, want empty", got)
	}
	if got := FormatNotification(NotifyAuto, "hello"); got != "" {
		t.Errorf("unresolved NotifyAuto = %q, want empty", got)
	}
	if got := FormatNotification(NotifyBell, "hello"); got != "\a" {
		t.Errorf("NotifyBell = %q, want BEL", got)
	}

	osc9 := FormatNotification(NotifyOSC9, "anim-runner: Success: go test (1.2s)")
	if osc9 != "\x1b]9;anim-runner: Success: go test (1.2s)\x1b\\" {
		t.Errorf("NotifyOSC9 = %q", osc9)
	}

	osc99 := FormatNotification(NotifyOSC99, "anim-runner: Still running: docker build (5.0s)")
	if osc99 != "\x1b]99;;anim-runner: Still running: docker build (5.0s)\x1b\\" {
		t.Errorf("NotifyOSC99 = %q", osc99)
	}

	// Control characters (ESC, BEL, raw invalid byte, valid UTF-8 C1 CSI/ST, newlines) must be stripped/sanitized.
	dirty := "hello\x1b[31m\x07\x9c\u009b\u009cworld\nline2\t!"
	gotSanitized := FormatNotification(NotifyOSC99, dirty)
	if strings.Contains(gotSanitized[6:len(gotSanitized)-2], "\x1b") ||
		strings.Contains(gotSanitized, "\x07") ||
		strings.Contains(gotSanitized, "\x9c") ||
		strings.Contains(gotSanitized, "\u009b") ||
		strings.Contains(gotSanitized, "\u009c") ||
		strings.Contains(gotSanitized, "\n") {
		t.Errorf("control characters leaked into OSC99 payload: %q", gotSanitized)
	}
	if gotSanitized != "\x1b]99;;hello[31mworld line2 !\x1b\\" {
		t.Errorf("sanitized OSC99 = %q", gotSanitized)
	}

	// OSC 9 payloads starting with ConEmu numeric subcommand prefixes (<digits>;) must be prefixed.
	for _, tc := range []struct {
		in   string
		want string
	}{
		{in: "1;100", want: "\x1b]9;anim-runner: 1;100\x1b\\"},
		{in: "2;alert", want: "\x1b]9;anim-runner: 2;alert\x1b\\"},
		{in: "4;1;50", want: "\x1b]9;anim-runner: 4;1;50\x1b\\"},
		{in: "9;/tmp", want: "\x1b]9;anim-runner: 9;/tmp\x1b\\"},
		{in: "12;reset", want: "\x1b]9;anim-runner: 12;reset\x1b\\"},
	} {
		if got := FormatNotification(NotifyOSC9, tc.in); got != tc.want {
			t.Errorf("FormatNotification(NotifyOSC9, %q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Long messages are clamped cleanly without breaking UTF-8.
	longMsg := strings.Repeat("あ", maxNotifyMessageRunes+50)
	clamped := FormatNotification(NotifyOSC99, longMsg)
	payload := clamped[len("\x1b]99;;") : len(clamped)-len("\x1b\\")]
	if len([]rune(payload)) != maxNotifyMessageRunes {
		t.Errorf("clamped rune count = %d, want %d", len([]rune(payload)), maxNotifyMessageRunes)
	}
}

func TestFooterRegion_WriteNotification(t *testing.T) {
	var out bytes.Buffer
	f := NewFooterRegion(&out, 80)
	if err := f.Start(); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	f.WriteNotification("")
	f.WriteNotification("\a")
	f.Finish([]string{"done"})
	f.WriteNotification("\x1b]9;anim-runner: done\x1b\\")

	got := out.String()
	if !strings.Contains(got, "\a") {
		t.Errorf("expected BEL notification in output: %q", got)
	}
	if !strings.Contains(got, "\x1b]9;anim-runner: done\x1b\\") {
		t.Errorf("expected post-Finish OSC 9 notification in output: %q", got)
	}
}

func TestDiagnoseNotifyMode(t *testing.T) {
	env := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) {
			v, ok := m[k]
			return v, ok
		}
	}

	tests := []struct {
		name       string
		mode       NotifyMode
		vars       map[string]string
		wantMode   NotifyMode
		wantSubstr string
	}{
		{
			name:       "explicit osc9",
			mode:       NotifyOSC9,
			vars:       map[string]string{},
			wantMode:   NotifyOSC9,
			wantSubstr: "explicitly",
		},
		{
			name:       "windows terminal auto note",
			mode:       NotifyAuto,
			vars:       map[string]string{"WT_SESSION": "guid-123"},
			wantMode:   NotifyBell,
			wantSubstr: "WT_SESSION",
		},
		{
			name:       "kitty osc99",
			mode:       NotifyAuto,
			vars:       map[string]string{"KITTY_WINDOW_ID": "1"},
			wantMode:   NotifyOSC99,
			wantSubstr: "KITTY_WINDOW_ID",
		},
		{
			name:       "dumb terminal off",
			mode:       NotifyAuto,
			vars:       map[string]string{"TERM": "dumb"},
			wantMode:   NotifyOff,
			wantSubstr: "dumb",
		},
		{
			name:       "antigravity IDE overrides inherited kitty",
			mode:       NotifyAuto,
			vars:       map[string]string{"TERM_PROGRAM": "antigravity", "KITTY_WINDOW_ID": "1"},
			wantMode:   NotifyBell,
			wantSubstr: "antigravity",
		},
		{
			name:       "windsurf IDE overrides inherited kitty",
			mode:       NotifyAuto,
			vars:       map[string]string{"TERM_PROGRAM": "Windsurf", "KITTY_WINDOW_ID": "1"},
			wantMode:   NotifyBell,
			wantSubstr: "Windsurf",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := DiagnoseNotifyMode(tc.mode, env(tc.vars))
			if d.Resolved != tc.wantMode {
				t.Errorf("DiagnoseNotifyMode().Resolved = %q, want %q", d.Resolved, tc.wantMode)
			}
			if !strings.Contains(d.Detail, tc.wantSubstr) {
				t.Errorf("DiagnoseNotifyMode().Detail = %q, want substring %q", d.Detail, tc.wantSubstr)
			}
		})
	}
}
