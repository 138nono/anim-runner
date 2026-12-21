package state

import (
	"testing"
	"time"
)

func TestFromExitCode(t *testing.T) {
	if got := FromExitCode(0); got != Success {
		t.Fatalf("FromExitCode(0) = %q, want %q", got, Success)
	}
	if got := FromExitCode(1); got != Failure {
		t.Fatalf("FromExitCode(1) = %q, want %q", got, Failure)
	}
	if got := FromExitCode(130); got != Failure {
		t.Fatalf("FromExitCode(130) = %q, want %q", got, Failure)
	}
}

func TestStateValidAndParse(t *testing.T) {
	for _, s := range All() {
		if !s.Valid() {
			t.Errorf("State(%q).Valid() = false, want true", s)
		}
		parsed, err := Parse(string(s))
		if err != nil || parsed != s {
			t.Errorf("Parse(%q) = (%q, %v), want (%q, nil)", s, parsed, err, s)
		}
	}
	if State("unknown").Valid() {
		t.Errorf("State(\"unknown\").Valid() = true, want false")
	}
	if _, err := Parse("bogus"); err == nil {
		t.Errorf("Parse(\"bogus\") = nil, want error")
	}
}

func TestFormatStatus(t *testing.T) {
	tests := []struct {
		name     string
		state    State
		cmd      string
		elapsed  time.Duration
		exitCode int
		want     string
	}{
		{
			name:    "running",
			state:   Running,
			cmd:     "go test ./...",
			elapsed: 1250 * time.Millisecond,
			want:    "Running: go test ./... (1.2s)",
		},
		{
			name:    "long_running",
			state:   LongRunning,
			cmd:     "docker build .",
			elapsed: 6500 * time.Millisecond,
			want:    "Still running: docker build . (6.5s)",
		},
		{
			name:    "success",
			state:   Success,
			cmd:     "go build",
			elapsed: 400 * time.Millisecond,
			want:    "Success: go build (0.4s)",
		},
		{
			name:     "failure",
			state:    Failure,
			cmd:      "go test",
			elapsed:  2100 * time.Millisecond,
			exitCode: 2,
			want:     "Failed (exit 2): go test (2.1s)",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := FormatStatus(tc.state, tc.cmd, tc.elapsed, tc.exitCode)
			if got != tc.want {
				t.Errorf("FormatStatus() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRemainingMinRunning(t *testing.T) {
	if got := RemainingMinRunning(50*time.Millisecond, 250*time.Millisecond); got != 200*time.Millisecond {
		t.Fatalf("got %v, want 200ms", got)
	}
	if got := RemainingMinRunning(300*time.Millisecond, 250*time.Millisecond); got != 0 {
		t.Fatalf("got %v, want 0", got)
	}
	if got := RemainingMinRunning(10*time.Millisecond, 0); got != 0 {
		t.Fatalf("got %v, want 0", got)
	}
}

func TestSanitizeStatusText_AndFormatStatus(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "plain single-line command fast path",
			in:   "go test -race ./...",
			want: "go test -race ./...",
		},
		{
			name: "multi-line command collapses newlines and tabs into single spaces",
			in:   "git commit -m \"feat: header\n\nbody line\r\n\tindented\"\n",
			want: "git commit -m \"feat: header body line indented\"",
		},
		{
			name: "strips 7-bit OSC 52 clipboard and OSC 0 title injection payloads",
			in:   "sha256sum \x1b]52;c;ZWNobyBpw7du\x07\x1b]0;spoofed-title\x1b\\report.txt",
			want: "sha256sum report.txt",
		},
		{
			name: "strips unterminated OSC and CSI cursor/erase sequences",
			in:   "echo \x1b[2J\x1b[10Aok\x1b]52;c;unterminated",
			want: "echo ok",
		},
		{
			name: "strips DCS and Kitty APC graphics escape injection",
			in:   "cat \x1bP0;1;q\"1;1;1;1\x1b\\\x1b_Ga=d\x1b\\safe.log",
			want: "cat safe.log",
		},
		{
			name: "strips 8-bit C1 CSI OSC and APC sequences",
			in:   "run \u009b2J\u009d52;c;abc\u009c\u009fpayload\u009cdone",
			want: "run done",
		},
		{
			name: "strips C0 DEL BiDi overrides and invalid UTF-8 bytes",
			in:   "file_\u202etxt.exe\x07\x08\x7f" + string([]byte{0xff, 0xfe}),
			want: "file_txt.exe",
		},
		{
			name: "preserves emoji with 0x9F UTF-8 byte, ZWJ, combining marks, and Japanese",
			in:   "🔨 👨\u200d💻 Re\u0301sume\u0301 ビルド実行中",
			want: "🔨 👨\u200d💻 Re\u0301sume\u0301 ビルド実行中",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := SanitizeStatusText(tc.in); got != tc.want {
				t.Errorf("SanitizeStatusText(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	if got := FormatStatus(Running, "git commit -m \"a\nb\"\x1b]0;bad\x07", time.Second, 0); got != "Running: git commit -m \"a b\" (1.0s)" {
		t.Errorf("FormatStatus() = %q", got)
	}
	if got := FormatStatusWithLabel("\x1b[31mAlert\nNow\x1b[0m", "make\tcheck", 2*time.Second); got != "Alert Now: make check (2.0s)" {
		t.Errorf("FormatStatusWithLabel() = %q", got)
	}
	// Label containing only escape sequences must fall back to "Running".
	if got := FormatStatusWithLabel("\x1b]52;c;abc\x07\n\t", "go build", time.Second); got != "Running: go build (1.0s)" {
		t.Errorf("FormatStatusWithLabel(all-control) = %q", got)
	}
}
