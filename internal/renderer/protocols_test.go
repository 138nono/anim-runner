package renderer

import (
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/138nono/anim-runner/internal/animation"
)

func TestParseAndResolveMode(t *testing.T) {
	for _, valid := range []string{"", "auto", "HALFBLOCK", "sixel", "kitty"} {
		if _, err := ParseMode(valid); err != nil {
			t.Errorf("ParseMode(%q) unexpected error: %v", valid, err)
		}
	}
	if _, err := ParseMode("unknown-proto"); err == nil {
		t.Fatal("ParseMode(unknown-proto) = nil, want error")
	}

	envMap := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) {
			v, ok := m[k]
			return v, ok
		}
	}

	if got := ResolveMode(ModeAuto, envMap(map[string]string{"KITTY_WINDOW_ID": "1"})); got != ModeKitty {
		t.Errorf("KITTY_WINDOW_ID resolved to %q, want kitty", got)
	}
	if got := ResolveMode(ModeAuto, envMap(map[string]string{"TERM_PROGRAM": "WezTerm"})); got != ModeKitty {
		t.Errorf("WezTerm resolved to %q, want kitty", got)
	}
	if got := ResolveMode(ModeAuto, envMap(map[string]string{"WT_SESSION": "guid-123"})); got != ModeSixel {
		t.Errorf("WT_SESSION resolved to %q, want sixel", got)
	}
	if got := ResolveMode(ModeAuto, envMap(map[string]string{"TERM": "foot-extra"})); got != ModeSixel {
		t.Errorf("foot resolved to %q, want sixel", got)
	}
	if got := ResolveMode(ModeAuto, envMap(map[string]string{"TERM": "xterm-256color"})); got != ModeHalfBlock {
		t.Errorf("xterm-256color resolved to %q, want halfblock", got)
	}
	// Explicit mode always overrides environment.
	if got := ResolveMode(ModeSixel, envMap(map[string]string{"KITTY_WINDOW_ID": "1"})); got != ModeSixel {
		t.Errorf("explicit ModeSixel resolved to %q, want sixel", got)
	}
}

func TestPrebakeAndCompose_SixelExactAndQuantized(t *testing.T) {
	// 12x12 image with repeated horizontal pixels to trigger RLE (!12...) and transparency.
	img := image.NewRGBA(image.Rect(0, 0, 12, 12))
	for x := 0; x < 12; x++ {
		img.SetRGBA(x, 0, color.RGBA{255, 0, 0, 255})
	}

	seq := &animation.Sequence{
		Width:  12,
		Height: 12,
		Cols:   8,
		Rows:   4,
		Frames: []animation.Frame{{Image: img, Delay: 80 * time.Millisecond}},
	}

	pre, err := PrebakeWithOptions(seq, PrebakeOptions{Mode: ModeSixel})
	if err != nil {
		t.Fatalf("PrebakeWithOptions(sixel) error = %v", err)
	}
	if pre.Mode != ModeSixel || pre.Rows != 4 {
		t.Fatalf("unexpected prebaked metadata: mode=%q rows=%d", pre.Mode, pre.Rows)
	}

	esc := pre.FrameAt(0).Escape
	if !strings.HasPrefix(esc, "\x1bP0;1;q\"1;1;12;12") {
		t.Errorf("sixel header missing transparent P2=1 raster: %q", esc)
	}
	if !strings.Contains(esc, "!12") {
		t.Errorf("expected RLE run !12 in sixel payload: %q", esc)
	}
	if !strings.HasSuffix(esc, "\x1b\\") {
		t.Errorf("sixel sequence must end with ST")
	}

	lines := ComposeLines(pre.FrameAt(0), "Running: go test (0.5s)", 80)
	if len(lines) != 4 {
		t.Fatalf("len(sixel lines) = %d, want 4", len(lines))
	}
	lastLine := lines[3]
	if !strings.Contains(lastLine, "\x1b7") || !strings.Contains(lastLine, "\x1b8") {
		t.Errorf("sixel layout must guard cursor with DECSC/DECRC: %q", lastLine)
	}
	if !strings.Contains(lastLine, "Running: go test (0.5s)") {
		t.Errorf("sixel layout missing status text")
	}

	// Verify >255 unique opaque colors triggers 6x6x6 cube quantization cleanly.
	manyImg := image.NewRGBA(image.Rect(0, 0, 20, 20))
	for y := 0; y < 20; y++ {
		for x := 0; x < 20; x++ {
			manyImg.SetRGBA(x, y, color.RGBA{uint8(x * 12), uint8(y * 12), uint8((x + y) * 6), 255})
		}
	}
	qEsc := encodeSixel(manyImg)
	if !strings.HasPrefix(qEsc, "\x1bP0;1;q\"1;1;20;20") || !strings.HasSuffix(qEsc, "\x1b\\") {
		t.Errorf("quantized sixel output malformed")
	}
}

func TestPrebakeAndCompose_KittyChunkingAndCleanup(t *testing.T) {
	// 40x40 RGBA = 6400 raw bytes -> >8500 base64 chars -> multi-chunk Kitty APC.
	img := image.NewRGBA(image.Rect(0, 0, 40, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 40; x++ {
			img.SetRGBA(x, y, color.RGBA{56, 189, 248, 200})
		}
	}

	seq := &animation.Sequence{
		Width:  40,
		Height: 40,
		Cols:   10,
		Rows:   5,
		Frames: []animation.Frame{{Image: img, Delay: 100 * time.Millisecond}},
	}

	pre, err := PrebakeWithOptions(seq, PrebakeOptions{Mode: ModeKitty})
	if err != nil {
		t.Fatalf("PrebakeWithOptions(kitty) error = %v", err)
	}
	if pre.CleanupSequence() != KittyCleanupSeq {
		t.Errorf("CleanupSequence() = %q, want %q", pre.CleanupSequence(), KittyCleanupSeq)
	}

	f := pre.FinalFrame()
	if !strings.Contains(f.Escape, "i=19991,p=1,C=1,q=2,m=1;") || !strings.Contains(f.Escape, "\x1b_Gm=0;") {
		t.Errorf("live kitty escape missing replaceable multi-chunk headers")
	}
	if !strings.HasPrefix(f.FinalEscape, KittyCleanupSeq) || strings.Contains(f.FinalEscape[len(KittyCleanupSeq):], "i=19991") {
		t.Errorf("final kitty escape must clean up live ID and emit unnumbered placement")
	}

	liveLines := ComposeLines(f, "Running: build", 80)
	finalLines := ComposeFinalLines(f, "Success: build", 80)
	if len(liveLines) != 5 || len(finalLines) != 5 {
		t.Fatalf("kitty line counts = (%d, %d), want (5, 5)", len(liveLines), len(finalLines))
	}
	if !strings.Contains(finalLines[0], KittyCleanupSeq) {
		t.Errorf("final kitty lines missing cleanup sequence")
	}
}
