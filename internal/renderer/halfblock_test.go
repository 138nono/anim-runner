package renderer

import (
	"image"
	"image/color"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/138nono/anim-runner/internal/animation"
	"github.com/mattn/go-runewidth"
)

func TestPrebake_AllTransparencyCases(t *testing.T) {
	// 4x2 image covering all 4 top/bottom alpha combinations:
	// x=0: transparent / transparent -> space
	// x=1: red / transparent         -> upper half block with fg red
	// x=2: transparent / green       -> lower half block with fg green
	// x=3: blue / white              -> upper half block with fg blue, bg white
	img := image.NewRGBA(image.Rect(0, 0, 4, 2))
	img.SetRGBA(1, 0, color.RGBA{255, 0, 0, 255})
	img.SetRGBA(2, 1, color.RGBA{0, 255, 0, 255})
	img.SetRGBA(3, 0, color.RGBA{0, 0, 255, 255})
	img.SetRGBA(3, 1, color.RGBA{255, 255, 255, 255})

	seq := &animation.Sequence{
		Width:  4,
		Height: 2,
		Frames: []animation.Frame{
			{Image: img, Delay: 100 * time.Millisecond},
		},
	}

	prebaked, err := Prebake(seq)
	if err != nil {
		t.Fatalf("Prebake() error = %v", err)
	}
	if prebaked.Rows != 1 {
		t.Fatalf("Rows = %d, want 1", prebaked.Rows)
	}

	line := prebaked.FrameAt(0).Lines[0]
	if !strings.HasPrefix(line, " ") {
		t.Errorf("expected leading space for transparent column, got %q", line)
	}
	if !strings.Contains(line, "\x1b[38;2;255;0;0m▀") {
		t.Errorf("missing upper half block with red fg in %q", line)
	}
	if !strings.Contains(line, "\x1b[38;2;0;255;0m▄") {
		t.Errorf("missing lower half block with green fg in %q", line)
	}
	if !strings.Contains(line, "\x1b[38;2;0;0;255m\x1b[48;2;255;255;255m▀") {
		t.Errorf("missing dual-color half block in %q", line)
	}
	if !strings.HasSuffix(line, ansiReset) {
		t.Errorf("line must end with ANSI reset, got %q", line)
	}
}

func TestComposeLines_TruncatesJapaneseAndNarrowTerminal(t *testing.T) {
	frame := PrebakedFrame{
		Lines: []string{"AAAA", "BBBB", "CCCC"},
		Width: 4,
	}

	// Normal width with Japanese status text.
	lines := ComposeLines(frame, "実行中: テストを実行しています (1.2s)", 24)
	if len(lines) != 3 {
		t.Fatalf("len(lines) = %d, want 3", len(lines))
	}
	for i, l := range lines {
		if w := runewidth.StringWidth(l); w > 24 {
			t.Errorf("line %d width = %d (> 24): %q", i, w, l)
		}
	}

	// Terminal narrower than graphic block should fall back to status only without wrapping.
	narrow := ComposeLines(frame, "Running: go test", 5)
	if len(narrow) != 1 {
		t.Fatalf("narrow len = %d, want 1", len(narrow))
	}
	if w := runewidth.StringWidth(narrow[0]); w > 5 {
		t.Errorf("narrow width = %d (> 5): %q", w, narrow[0])
	}
}

func TestComposeLines_TruncatesEmojiAndCombiningSequences(t *testing.T) {
	frame := PrebakedFrame{
		Lines: []string{"AAAA", "BBBB", "CCCC"},
		Width: 4,
	}

	cases := []struct {
		name       string
		status     string
		termWidth  int
		wantDots   bool
		wantPrefix string
	}{
		{
			name:      "standard emoji prefix",
			status:    "🔨 Running: ビルドを実行しています (12.3s)",
			termWidth: 20,
			wantDots:  true,
		},
		{
			name:      "emoji presentation sequence with FE0F",
			status:    "❤️ テスト実行中: all checks running",
			termWidth: 18,
			wantDots:  true,
		},
		{
			name:      "zwj emoji sequence",
			status:    "👨\u200d💻 開発タスクを実行中: deploy",
			termWidth: 16,
			wantDots:  true,
		},
		{
			name:       "zwj emoji exact budget 2 with ellipsis",
			status:     "👨\u200d💻 開発タスク",
			termWidth:  5,
			wantDots:   true,
			wantPrefix: "👨\u200d💻",
		},
		{
			name:       "zwj emoji exact budget 2 without ellipsis",
			status:     "👨\u200d💻 開発タスク",
			termWidth:  2,
			wantDots:   false,
			wantPrefix: "👨\u200d💻",
		},
		{
			name:      "zwj emoji boundary truncation with ellipsis",
			status:    "👨\u200d💻 開発タスク",
			termWidth: 4,
			wantDots:  true,
		},
		{
			name:      "zwj emoji boundary truncation without ellipsis",
			status:    "👨\u200d💻 開発タスク",
			termWidth: 1,
			wantDots:  false,
		},
		{
			name:      "combining acute accent sequence",
			status:    "Re\u0301sume\u0301: 長いステータスメッセージを確認中",
			termWidth: 19,
			wantDots:  true,
		},
		{
			name:      "narrow fallback with emoji and ellipsis",
			status:    "🔨 ビルド実行中",
			termWidth: 5,
			wantDots:  true,
		},
		{
			name:      "ultra narrow fallback without ellipsis",
			status:    "❤️ テスト",
			termWidth: 3,
			wantDots:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lines := ComposeLines(frame, tc.status, tc.termWidth)
			if len(lines) == 0 {
				t.Fatalf("ComposeLines() returned empty slice")
			}

			statusRow := len(lines) / 2
			for i, l := range lines {
				if !utf8.ValidString(l) {
					t.Errorf("line %d is not valid UTF-8: %q", i, l)
				}
				if w := runewidth.StringWidth(l); w > tc.termWidth {
					t.Errorf("line %d width = %d (> %d): %q", i, w, tc.termWidth, l)
				}
				trimmed := strings.TrimSuffix(l, "...")
				if strings.HasSuffix(trimmed, "\u200d") {
					t.Errorf("line %d ends with dangling ZWJ before ellipsis: %q", i, l)
				}
			}

			gotDots := strings.HasSuffix(lines[statusRow], "...")
			if gotDots != tc.wantDots {
				t.Errorf("status line %q ends with ellipsis = %v, want %v", lines[statusRow], gotDots, tc.wantDots)
			}
			if tc.wantPrefix != "" && !strings.HasPrefix(lines[statusRow], tc.wantPrefix) {
				t.Errorf("status line %q should preserve prefix %q", lines[statusRow], tc.wantPrefix)
			}
		})
	}
}

func TestPrebake_EmptySequenceErrors(t *testing.T) {
	if _, err := Prebake(nil); err == nil {
		t.Fatal("Prebake(nil) = nil, want error")
	}
	if _, err := Prebake(&animation.Sequence{}); err == nil {
		t.Fatal("Prebake(empty) = nil, want error")
	}
}

func TestComposeLines_SanitizesControlSequencesAndNewlinesAcrossBackends(t *testing.T) {
	malicious := "Running: git commit -m \"line1\nline2\"\x1b]52;c;evil\x07\x1b[99A\u009d0;spoof\u009c (1.0s)"

	modes := []struct {
		name  string
		frame PrebakedFrame
	}{
		{
			name: "halfblock",
			frame: PrebakedFrame{
				Mode:  ModeHalfBlock,
				Lines: []string{"AAAA", "BBBB", "CCCC"},
				Rows:  3,
				Width: 4,
			},
		},
		{
			name: "sixel",
			frame: PrebakedFrame{
				Mode:   ModeSixel,
				Escape: "\x1bP0;1;q\"1;1;8;6\x1b\\",
				Rows:   3,
				Width:  4,
			},
		},
		{
			name: "kitty",
			frame: PrebakedFrame{
				Mode:        ModeKitty,
				Escape:      "\x1b_Ga=T,f=32,s=1,v=1,i=19991,q=2;AAAA\x1b\\",
				FinalEscape: KittyCleanupSeq + "\x1b_Ga=T,f=32,s=1,v=1,q=2;AAAA\x1b\\",
				Rows:        3,
				Width:       4,
			},
		},
	}

	for _, tc := range modes {
		t.Run(tc.name, func(t *testing.T) {
			for _, width := range []int{80, 5} {
				for _, lines := range [][]string{
					ComposeLines(tc.frame, malicious, width),
					ComposeFinalLines(tc.frame, malicious, width),
				} {
					joined := strings.Join(lines, "|")
					if strings.Contains(joined, "\n") || strings.Contains(joined, "52;c;evil") || strings.Contains(joined, "\x1b[99A") || strings.Contains(joined, "spoof") {
						t.Fatalf("%s (width=%d) leaked unsanitized sequence or newline: %q", tc.name, width, joined)
					}
					if width == 80 && !strings.Contains(joined, `line1 line2`) {
						t.Errorf("%s (width=80) expected normalized single-line text in %q", tc.name, joined)
					}
				}
			}
		})
	}
}
