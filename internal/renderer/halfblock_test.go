package renderer

import (
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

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

func TestPrebake_EmptySequenceErrors(t *testing.T) {
	if _, err := Prebake(nil); err == nil {
		t.Fatal("Prebake(nil) = nil, want error")
	}
	if _, err := Prebake(&animation.Sequence{}); err == nil {
		t.Fatal("Prebake(empty) = nil, want error")
	}
}
