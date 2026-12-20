package renderer

import (
	"encoding/base64"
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

	// Multiplexers and IDE terminals must fall back to halfblock even when
	// inheriting parent env vars like WT_SESSION or KITTY_WINDOW_ID.
	guardedEnvs := []struct {
		name string
		env  map[string]string
	}{
		{name: "tmux inside kitty", env: map[string]string{"TMUX": "/tmp/tmux-1000/default,1,0", "KITTY_WINDOW_ID": "1"}},
		{name: "screen inside WT", env: map[string]string{"STY": "1234.pts-0", "WT_SESSION": "guid"}},
		{name: "zellij inside foot", env: map[string]string{"ZELLIJ": "0", "TERM": "foot"}},
		{name: "vscode inheriting WT_SESSION", env: map[string]string{"TERM_PROGRAM": "vscode", "WT_SESSION": "guid"}},
		{name: "vscode injection inheriting kitty", env: map[string]string{"VSCODE_INJECTION": "1", "KITTY_WINDOW_ID": "2"}},
	}
	for _, tc := range guardedEnvs {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveMode(ModeAuto, envMap(tc.env)); got != ModeHalfBlock {
				t.Errorf("ResolveMode(auto, %s) = %q, want halfblock", tc.name, got)
			}
		})
	}

	// Explicit mode always overrides environment (including tmux/vscode).
	if got := ResolveMode(ModeSixel, envMap(map[string]string{"TMUX": "1", "KITTY_WINDOW_ID": "1"})); got != ModeSixel {
		t.Errorf("explicit ModeSixel resolved to %q, want sixel", got)
	}
}

func TestResolveModeWithProbe(t *testing.T) {
	envMap := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) {
			v, ok := m[k]
			return v, ok
		}
	}

	t.Run("explicit modes bypass probe", func(t *testing.T) {
		called := 0
		probe := func() bool {
			called++
			return true
		}
		for _, m := range []Mode{ModeHalfBlock, ModeSixel, ModeKitty} {
			if got := ResolveModeWithProbe(m, envMap(nil), probe); got != m {
				t.Errorf("ResolveModeWithProbe(%q) = %q, want %q", m, got, m)
			}
		}
		if called != 0 {
			t.Errorf("probe called %d times for explicit modes, want 0", called)
		}
	})

	t.Run("multiplexers and known non-graphics terminals bypass probe", func(t *testing.T) {
		blocked := []struct {
			name string
			env  map[string]string
		}{
			{name: "tmux", env: map[string]string{"TMUX": "/tmp/tmux-1000/default,1,0"}},
			{name: "tmux inside vscode", env: map[string]string{"TMUX": "1", "TERM_PROGRAM": "vscode", "VSCODE_INJECTION": "1"}},
			{name: "screen", env: map[string]string{"STY": "1234.pts-0"}},
			{name: "zellij", env: map[string]string{"ZELLIJ": "0"}},
			{name: "TERM=tmux-256color", env: map[string]string{"TERM": "tmux-256color"}},
			{name: "TERM=screen-256color", env: map[string]string{"TERM": "screen-256color"}},
			{name: "TERM=dumb", env: map[string]string{"TERM": "dumb"}},
			{name: "TERM=dumb overrides WT_SESSION", env: map[string]string{"TERM": "dumb", "WT_SESSION": "guid"}},
			{name: "Apple_Terminal", env: map[string]string{"TERM_PROGRAM": "Apple_Terminal"}},
			{name: "JetBrains-JediTerm", env: map[string]string{"TERM_PROGRAM": "JetBrains-JediTerm"}},
		}
		for _, tc := range blocked {
			t.Run(tc.name, func(t *testing.T) {
				called := 0
				got := ResolveModeWithProbe(ModeAuto, envMap(tc.env), func() bool {
					called++
					return true
				})
				if got != ModeHalfBlock {
					t.Errorf("ResolveModeWithProbe(auto, %s) = %q, want halfblock", tc.name, got)
				}
				if called != 0 {
					t.Errorf("probe called %d times for %s, want 0", called, tc.name)
				}
			})
		}
	})

	t.Run("known env fast paths bypass probe", func(t *testing.T) {
		fastPaths := []struct {
			name string
			env  map[string]string
			want Mode
		}{
			{name: "kitty", env: map[string]string{"KITTY_WINDOW_ID": "1"}, want: ModeKitty},
			{name: "wezterm", env: map[string]string{"TERM_PROGRAM": "WezTerm"}, want: ModeKitty},
			{name: "ghostty", env: map[string]string{"TERM_PROGRAM": "ghostty"}, want: ModeKitty},
			{name: "windows terminal", env: map[string]string{"WT_SESSION": "guid-123"}, want: ModeSixel},
			{name: "foot", env: map[string]string{"TERM": "foot"}, want: ModeSixel},
			{name: "mintty", env: map[string]string{"TERM_PROGRAM": "mintty"}, want: ModeSixel},
		}
		for _, tc := range fastPaths {
			t.Run(tc.name, func(t *testing.T) {
				called := 0
				got := ResolveModeWithProbe(ModeAuto, envMap(tc.env), func() bool {
					called++
					return false
				})
				if got != tc.want {
					t.Errorf("ResolveModeWithProbe(auto, %s) = %q, want %q", tc.name, got, tc.want)
				}
				if called != 0 {
					t.Errorf("probe called %d times for env fast path %s, want 0", called, tc.name)
				}
			})
		}
	})

	t.Run("IDE integrated terminals ignore inherited env hints and rely on DA1 probe", func(t *testing.T) {
		ideEnvs := []struct {
			name string
			env  map[string]string
		}{
			{name: "vscode inheriting WT_SESSION", env: map[string]string{"TERM_PROGRAM": "vscode", "WT_SESSION": "guid"}},
			{name: "vscode injection inheriting kitty", env: map[string]string{"VSCODE_INJECTION": "1", "KITTY_WINDOW_ID": "2"}},
			{name: "cursor", env: map[string]string{"TERM_PROGRAM": "cursor", "TERM": "xterm-256color"}},
			{name: "antigravity", env: map[string]string{"TERM_PROGRAM": "antigravity", "KITTY_WINDOW_ID": "1"}},
			{name: "windsurf", env: map[string]string{"TERM_PROGRAM": "windsurf", "WT_SESSION": "guid"}},
		}
		for _, tc := range ideEnvs {
			t.Run(tc.name, func(t *testing.T) {
				called := 0
				if got := ResolveModeWithProbe(ModeAuto, envMap(tc.env), func() bool {
					called++
					return true
				}); got != ModeSixel || called != 1 {
					t.Errorf("IDE probe=true: got (%q, called=%d), want (sixel, 1)", got, called)
				}

				called = 0
				if got := ResolveModeWithProbe(ModeAuto, envMap(tc.env), func() bool {
					called++
					return false
				}); got != ModeHalfBlock || called != 1 {
					t.Errorf("IDE probe=false: got (%q, called=%d), want (halfblock, 1)", got, called)
				}

				if got := ResolveModeWithProbe(ModeAuto, envMap(tc.env), nil); got != ModeHalfBlock {
					t.Errorf("IDE probe=nil: got %q, want halfblock", got)
				}
			})
		}
	})

	t.Run("generic xterm-256color (WSL2/SSH without WT_SESSION) uses DA1 probe", func(t *testing.T) {
		env := envMap(map[string]string{"TERM": "xterm-256color"})
		if got := ResolveModeWithProbe(ModeAuto, env, func() bool { return true }); got != ModeSixel {
			t.Errorf("xterm-256color probe=true = %q, want sixel", got)
		}
		if got := ResolveModeWithProbe(ModeAuto, env, func() bool { return false }); got != ModeHalfBlock {
			t.Errorf("xterm-256color probe=false = %q, want halfblock", got)
		}
		if got := ResolveModeWithProbe(ModeAuto, env, nil); got != ModeHalfBlock {
			t.Errorf("xterm-256color probe=nil = %q, want halfblock", got)
		}
	})
}

func TestPrebakeAndCompose_SixelExactQuantizedAndEdgeCases(t *testing.T) {
	// 12x7 image (non-multiple of 6) with opaque pixels on left half only to verify
	// RLE, trailing '?' trimming, and non-6-multiple height handling.
	img := image.NewRGBA(image.Rect(0, 0, 12, 7))
	for x := 0; x < 6; x++ {
		img.SetRGBA(x, 0, color.RGBA{255, 0, 0, 255})
	}
	img.SetRGBA(0, 6, color.RGBA{0, 255, 0, 255})

	seq := &animation.Sequence{
		Width:  12,
		Height: 7,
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
	if !strings.HasPrefix(esc, "\x1bP0;1;q\"1;1;12;7") {
		t.Errorf("sixel header missing transparent P2=1 raster: %q", esc)
	}
	if !strings.Contains(esc, "!6@") {
		t.Errorf("expected RLE run !6@ in sixel payload: %q", esc)
	}
	// Trailing '?' pixels after x=5 in band 0 must be trimmed (no "!6?").
	if strings.Contains(esc, "!6?") {
		t.Errorf("expected trailing transparent '?' pixels to be trimmed: %q", esc)
	}
	if !strings.HasSuffix(esc, "\x1b\\") {
		t.Errorf("sixel sequence must end with ST")
	}

	lines := ComposeLines(pre.FrameAt(0), "Running: go test (0.5s)", 80)
	if len(lines) != 4 {
		t.Fatalf("len(sixel lines) = %d, want 4", len(lines))
	}
	for i := 0; i < 3; i++ {
		if lines[i] != "" {
			t.Errorf("sixel pre-allocation line %d = %q, want empty", i, lines[i])
		}
	}
	lastLine := lines[3]
	if !strings.Contains(lastLine, "\x1b7") || !strings.Contains(lastLine, "\x1b8") {
		t.Errorf("sixel layout must guard cursor with DECSC/DECRC: %q", lastLine)
	}
	if !strings.Contains(lastLine, "Running: go test (0.5s)") {
		t.Errorf("sixel layout missing status text")
	}

	// All-transparent frame should emit minimal valid empty transparent sixel.
	emptyImg := image.NewRGBA(image.Rect(0, 0, 8, 6))
	emptyEsc := encodeSixel(emptyImg)
	if emptyEsc != "\x1bP0;1;q\"1;1;8;6\x1b\\" {
		t.Errorf("all-transparent sixel = %q", emptyEsc)
	}

	// Verify >255 unique opaque colors triggers 6x6x6 cube quantization with rounding
	// (e.g. 254 rounds to 255 -> 100%, not truncated to 204 -> 80%).
	manyImg := image.NewRGBA(image.Rect(0, 0, 20, 20))
	for y := 0; y < 20; y++ {
		for x := 0; x < 20; x++ {
			manyImg.SetRGBA(x, y, color.RGBA{uint8(x * 12), uint8(y * 12), uint8((x + y) * 6), 255})
		}
	}
	manyImg.SetRGBA(0, 0, color.RGBA{254, 254, 254, 255})
	qEsc := encodeSixel(manyImg)
	if !strings.HasPrefix(qEsc, "\x1bP0;1;q\"1;1;20;20") || !strings.HasSuffix(qEsc, "\x1b\\") {
		t.Errorf("quantized sixel output malformed")
	}
	if !strings.Contains(qEsc, ";2;100;100;100") {
		t.Errorf("expected 254,254,254 to round to 100%% white in 6x6x6 cube quantization")
	}
}

func TestPrebakeAndCompose_KittyChunkingPreAllocationAndNarrowCleanup(t *testing.T) {
	// 40x40 RGBA = 6400 raw bytes -> 8536 base64 chars -> 3 Kitty APC chunks (4096 + 4096 + 344).
	img := image.NewRGBA(image.Rect(0, 0, 40, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 40; x++ {
			img.SetRGBA(x, y, color.RGBA{56, 189, 248, 255})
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
	if !strings.Contains(f.Escape, "i=19991,p=1,C=1,q=2,m=1;") {
		t.Errorf("live kitty escape missing first replaceable header")
	}
	if !strings.Contains(f.Escape, "\x1b_Gq=2,m=1;") || !strings.Contains(f.Escape, "\x1b_Gq=2,m=0;") {
		t.Errorf("kitty continuation chunks must include q=2")
	}
	if !strings.HasPrefix(f.FinalEscape, KittyCleanupSeq) || strings.Contains(f.FinalEscape[len(KittyCleanupSeq):], "i=19991") {
		t.Errorf("final kitty escape must clean up live ID and emit unnumbered placement")
	}

	// Verify chunk lengths (non-final chunks must be 4096B / multiple of 4) and base64 decode integrity.
	parts := strings.Split(f.Escape, "\x1b\\")
	var b64Joined strings.Builder
	chunkCount := 0
	for _, p := range parts {
		if p == "" {
			continue
		}
		semi := strings.IndexByte(p, ';')
		if semi < 0 {
			t.Fatalf("malformed kitty APC chunk: %q", p)
		}
		payload := p[semi+1:]
		isMore := strings.Contains(p[:semi], "m=1")
		if isMore && (len(payload) != kittyChunkSize || len(payload)%4 != 0) {
			t.Errorf("non-final kitty chunk len = %d, want %d (multiple of 4)", len(payload), kittyChunkSize)
		}
		b64Joined.WriteString(payload)
		chunkCount++
	}
	if chunkCount < 2 {
		t.Fatalf("expected multi-chunk kitty payload, got %d chunk(s)", chunkCount)
	}
	decoded, err := base64.StdEncoding.DecodeString(b64Joined.String())
	if err != nil {
		t.Fatalf("concatenated kitty base64 decode failed: %v", err)
	}
	if len(decoded) != 40*40*4 {
		t.Fatalf("decoded RGBA len = %d, want %d", len(decoded), 40*40*4)
	}

	// Verify pre-allocation of rows-1 empty lines before C=1 placement in out[rows-1].
	liveLines := ComposeLines(f, "Running: build", 80)
	finalLines := ComposeFinalLines(f, "Success: build", 80)
	if len(liveLines) != 5 || len(finalLines) != 5 {
		t.Fatalf("kitty line counts = (%d, %d), want (5, 5)", len(liveLines), len(finalLines))
	}
	for i := 0; i < 4; i++ {
		if liveLines[i] != "" || finalLines[i] != "" {
			t.Errorf("kitty pre-allocation line %d should be empty", i)
		}
	}
	if !strings.HasPrefix(liveLines[4], "\x1b[4A\r") {
		t.Errorf("kitty last line must move up rows-1 before C=1 placement: %q", liveLines[4][:20])
	}
	if !strings.Contains(finalLines[4], KittyCleanupSeq) {
		t.Errorf("final kitty lines missing cleanup sequence")
	}

	// Narrow terminal fallback must still emit KittyCleanupSeq to clear live placement.
	narrow := ComposeLines(f, "Running: build", 5)
	if len(narrow) != 1 || !strings.HasPrefix(narrow[0], KittyCleanupSeq) {
		t.Errorf("narrow kitty fallback must prepend KittyCleanupSeq, got %q", narrow)
	}
}

func TestDiagnoseModeWithProbe(t *testing.T) {
	envMap := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) {
			v, ok := m[k]
			return v, ok
		}
	}

	tests := []struct {
		name        string
		mode        Mode
		env         map[string]string
		probe       func() bool
		wantMode    Mode
		wantReason  ReasonCode
		wantProbed  bool
		wantProbeOK bool
	}{
		{
			name:       "explicit halfblock",
			mode:       ModeHalfBlock,
			env:        map[string]string{"KITTY_WINDOW_ID": "1"},
			wantMode:   ModeHalfBlock,
			wantReason: ReasonExplicit,
		},
		{
			name:       "tmux multiplexer",
			mode:       ModeAuto,
			env:        map[string]string{"TMUX": "/tmp/tmux-1000/default,1,0"},
			probe:      func() bool { return true },
			wantMode:   ModeHalfBlock,
			wantReason: ReasonMultiplexer,
		},
		{
			name:       "apple terminal non-graphics",
			mode:       ModeAuto,
			env:        map[string]string{"TERM_PROGRAM": "Apple_Terminal"},
			probe:      func() bool { return true },
			wantMode:   ModeHalfBlock,
			wantReason: ReasonNonGraphicsTerm,
		},
		{
			name:        "vscode with DA1 sixel true",
			mode:        ModeAuto,
			env:         map[string]string{"TERM_PROGRAM": "vscode"},
			probe:       func() bool { return true },
			wantMode:    ModeSixel,
			wantReason:  ReasonIDEDetectedSixel,
			wantProbed:  true,
			wantProbeOK: true,
		},
		{
			name:        "vscode with DA1 sixel false",
			mode:        ModeAuto,
			env:         map[string]string{"TERM_PROGRAM": "vscode"},
			probe:       func() bool { return false },
			wantMode:    ModeHalfBlock,
			wantReason:  ReasonIDEFallback,
			wantProbed:  true,
			wantProbeOK: false,
		},
		{
			name:       "vscode without probe",
			mode:       ModeAuto,
			env:        map[string]string{"VSCODE_INJECTION": "1"},
			wantMode:   ModeHalfBlock,
			wantReason: ReasonIDEFallback,
			wantProbed: false,
		},
		{
			name:       "kitty env",
			mode:       ModeAuto,
			env:        map[string]string{"KITTY_WINDOW_ID": "1"},
			wantMode:   ModeKitty,
			wantReason: ReasonEnvKitty,
		},
		{
			name:       "wt session env",
			mode:       ModeAuto,
			env:        map[string]string{"WT_SESSION": "guid"},
			wantMode:   ModeSixel,
			wantReason: ReasonEnvSixel,
		},
		{
			name:        "unknown env with DA1 sixel true",
			mode:        ModeAuto,
			env:         map[string]string{"TERM": "xterm-256color"},
			probe:       func() bool { return true },
			wantMode:    ModeSixel,
			wantReason:  ReasonDA1Sixel,
			wantProbed:  true,
			wantProbeOK: true,
		},
		{
			name:        "unknown env with DA1 sixel false",
			mode:        ModeAuto,
			env:         map[string]string{"TERM": "xterm-256color"},
			probe:       func() bool { return false },
			wantMode:    ModeHalfBlock,
			wantReason:  ReasonUnknownFallback,
			wantProbed:  true,
			wantProbeOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := DiagnoseModeWithProbe(tc.mode, envMap(tc.env), tc.probe)
			if d.Resolved != tc.wantMode || d.Reason != tc.wantReason || d.Probed != tc.wantProbed || d.ProbeOK != tc.wantProbeOK {
				t.Errorf("DiagnoseModeWithProbe() = %+v, want mode=%q reason=%q probed=%v probeOK=%v",
					d, tc.wantMode, tc.wantReason, tc.wantProbed, tc.wantProbeOK)
			}
			if strings.TrimSpace(d.Detail) == "" {
				t.Errorf("DiagnoseModeWithProbe().Detail should not be empty")
			}
		})
	}
}
