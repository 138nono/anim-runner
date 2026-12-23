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
			name: "strips C0 DEL BiDi overrides, directional marks, and invalid UTF-8 bytes",
			in:   "file_\u202etxt\u200e\u200f\u061c.exe\x07\x08\x7f" + string([]byte{0xff, 0xfe}),
			want: "file_txt.exe",
		},
		{
			name: "preserves emoji with 0x9F UTF-8 byte, ZWJ, combining marks, and Japanese",
			in:   "🔨 👨\u200d💻 Re\u0301sume\u0301 ビルド実行中",
			want: "🔨 👨\u200d💻 Re\u0301sume\u0301 ビルド実行中",
		},
		{
			name: "handles mixed 7-bit/8-bit ST terminators without swallowing trailing text",
			in:   "cmd \u009d0;title\x1b\\mid \x1b]0;title\u009cmid2 \u009fGa=d\x1b\\mid3 \x1b_Ga=d\u009cok",
			want: "cmd mid mid2 mid3 ok",
		},
		{
			name: "preserves multibyte UTF-8 and emoji on slow path with ANSI and newlines",
			in:   "\x1b[31m🔨 👨\u200d💻 日本語\nテスト\x1b[0m",
			want: "🔨 👨\u200d💻 日本語 テスト",
		},
		{
			name: "does not swallow multibyte UTF-8 after ESC or malformed C1 CSI",
			in:   "\x1b日本語 \u009b日本語abc \x1b(日本語",
			want: "日本語 日本語abc 日本語",
		},
		{
			name: "handles repeated ESC and interrupted 7-bit/8-bit CSI before OSC",
			in:   "\x1b\x1b]52;c;evil\x07ok1 \x1b[1\x1b]52;c;evil\x07ok2 \u009b1\u009d52;c;evil\u009cok3",
			want: "ok1 ok2 ok3",
		},
		{
			name: "prevents cross-sequence invalid UTF-8 byte splicing into C1 CSI",
			in:   "\xc2\x1b[0m\x9b31mok",
			want: "31mok",
		},
		{
			name: "normalizes Unicode line breaks and drops unterminated 8-bit C1 OSC",
			in:   "a\u0085b\u2028c\u2029d\u009d52;c;unterminated",
			want: "a b c d",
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
