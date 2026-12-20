package terminal

import "testing"

func TestParseDA1Sixel(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantFound bool
		wantSixel bool
	}{
		{
			name:      "xterm.js with enableImages true",
			input:     "\x1b[?1;2;4c",
			wantFound: true,
			wantSixel: true,
		},
		{
			name:      "xterm.js alternate conformance class with sixel",
			input:     "\x1b[?61;4c",
			wantFound: true,
			wantSixel: true,
		},
		{
			name:      "Windows Terminal v1.22+ with attribute 4 at end",
			input:     "\x1b[?61;6;7;21;22;23;24;28;32;42;4c",
			wantFound: true,
			wantSixel: true,
		},
		{
			name:      "VT340 / XTerm with attribute 4 in middle",
			input:     "\x1b[?63;1;2;4;6;9;15;22c",
			wantFound: true,
			wantSixel: true,
		},
		{
			name:      "leading zero and empty param before 4",
			input:     "\x1b[?62;;04;22c",
			wantFound: true,
			wantSixel: true,
		},
		{
			name:      "xterm.js with enableImages false",
			input:     "\x1b[?1;2c",
			wantFound: true,
			wantSixel: false,
		},
		{
			name:      "numbers containing digit 4 must not false-match",
			input:     "\x1b[?61;14;24;40;42;44c",
			wantFound: true,
			wantSixel: false,
		},
		{
			name:      "first parameter 4 is conformance class not sixel extension",
			input:     "\x1b[?4c",
			wantFound: true,
			wantSixel: false,
		},
		{
			name:      "preceding user typeahead before DA1",
			input:     "hello\x1b[?1;2;4c",
			wantFound: true,
			wantSixel: true,
		},
		{
			name:      "unrelated private CSI before DA1 is skipped",
			input:     "\x1b[?1004;1$y\x1b[?62;4;22c",
			wantFound: true,
			wantSixel: true,
		},
		{
			name:      "unrelated CSI followed by non-sixel DA1",
			input:     "\x1b[?2004;2$y\x1b[?1;2c",
			wantFound: true,
			wantSixel: false,
		},
		{
			name:      "incomplete DA1 waits for terminator",
			input:     "\x1b[?62;4",
			wantFound: false,
			wantSixel: false,
		},
		{
			name:      "incomplete DA1 prefix only",
			input:     "\x1b[?",
			wantFound: false,
			wantSixel: false,
		},
		{
			name:      "empty input",
			input:     "",
			wantFound: false,
			wantSixel: false,
		},
		{
			name:      "non-DA1 escape sequence",
			input:     "\x1b[I\x1b[1;1R",
			wantFound: false,
			wantSixel: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotFound, gotSixel := ParseDA1Sixel([]byte(tc.input))
			if gotFound != tc.wantFound || gotSixel != tc.wantSixel {
				t.Errorf("ParseDA1Sixel(%q) = (%v, %v), want (%v, %v)",
					tc.input, gotFound, gotSixel, tc.wantFound, tc.wantSixel)
			}
		})
	}
}

func TestDA1TimeoutForEnv(t *testing.T) {
	envMap := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) {
			v, ok := m[k]
			return v, ok
		}
	}

	if got := DA1TimeoutForEnv(envMap(map[string]string{"TERM": "xterm-256color"})); got != DefaultDA1Timeout {
		t.Errorf("local timeout = %v, want %v", got, DefaultDA1Timeout)
	}
	if got := DA1TimeoutForEnv(envMap(map[string]string{"SSH_CONNECTION": "   "})); got != DefaultDA1Timeout {
		t.Errorf("blank SSH_CONNECTION timeout = %v, want %v", got, DefaultDA1Timeout)
	}
	for _, key := range []string{"SSH_CONNECTION", "SSH_TTY", "SSH_CLIENT"} {
		if got := DA1TimeoutForEnv(envMap(map[string]string{key: "1"})); got != DefaultSSHDA1Timeout {
			t.Errorf("%s timeout = %v, want %v", key, got, DefaultSSHDA1Timeout)
		}
	}
}
