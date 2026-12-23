package animation

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func encodeTestGIF(t *testing.T, g *gif.GIF) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatalf("encode test gif: %v", err)
	}
	return buf.Bytes()
}

func TestDecodeGIF_DisposalAndTransparency(t *testing.T) {
	pal := color.Palette{
		color.RGBA{0, 0, 0, 0},
		color.RGBA{255, 0, 0, 255},
		color.RGBA{0, 255, 0, 255},
	}

	f0 := image.NewPaletted(image.Rect(0, 0, 4, 4), pal)
	f0.SetColorIndex(0, 0, 1) // red at (0,0)

	f1 := image.NewPaletted(image.Rect(0, 0, 4, 4), pal)
	f1.SetColorIndex(1, 1, 2) // green at (1,1); (0,0) transparent

	f2 := image.NewPaletted(image.Rect(0, 0, 4, 4), pal)
	f2.SetColorIndex(2, 2, 1) // red at (2,2)

	data := encodeTestGIF(t, &gif.GIF{
		Image:    []*image.Paletted{f0, f1, f2},
		Delay:    []int{10, 0, 5},
		Disposal: []byte{gif.DisposalNone, gif.DisposalBackground, gif.DisposalNone},
		Config:   image.Config{Width: 4, Height: 4},
	})

	seq, err := DecodeBytes(data, Options{
		TargetRows:    2,
		MaxCols:       10,
		MinFrameDelay: 40 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("DecodeBytes() error = %v", err)
	}

	if len(seq.Frames) != 3 {
		t.Fatalf("len(Frames) = %d, want 3", len(seq.Frames))
	}
	if seq.Width != 4 || seq.Height != 4 {
		t.Fatalf("size = %dx%d, want 4x4", seq.Width, seq.Height)
	}

	// Frame 1 should keep frame 0's red pixel due to DisposalNone on frame 0.
	if got := seq.Frames[1].Image.RGBAAt(0, 0); got != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("frame 1 (0,0) = %v, want red", got)
	}
	if got := seq.Frames[1].Image.RGBAAt(1, 1); got != (color.RGBA{0, 255, 0, 255}) {
		t.Errorf("frame 1 (1,1) = %v, want green", got)
	}

	// Frame 2 should have cleared frame 1 due to DisposalBackground on frame 1.
	if got := seq.Frames[2].Image.RGBAAt(0, 0); got.A != 0 {
		t.Errorf("frame 2 (0,0) alpha = %d, want 0 (transparent)", got.A)
	}
	if got := seq.Frames[2].Image.RGBAAt(2, 2); got != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("frame 2 (2,2) = %v, want red", got)
	}

	// Check delays (10 -> 100ms, 0 -> minDelay 40ms, 5 -> 50ms).
	wantDelays := []time.Duration{100 * time.Millisecond, 40 * time.Millisecond, 50 * time.Millisecond}
	for i, want := range wantDelays {
		if seq.Frames[i].Delay != want {
			t.Errorf("frame %d delay = %v, want %v", i, seq.Frames[i].Delay, want)
		}
	}
}

func TestDecodeGIF_ResizeClampsToMaxCols(t *testing.T) {
	pal := color.Palette{color.RGBA{255, 255, 255, 255}}
	f0 := image.NewPaletted(image.Rect(0, 0, 100, 20), pal)
	data := encodeTestGIF(t, &gif.GIF{
		Image:  []*image.Paletted{f0},
		Delay:  []int{10},
		Config: image.Config{Width: 100, Height: 20},
	})

	seq, err := DecodeBytes(data, Options{TargetRows: 6, MaxCols: 20})
	if err != nil {
		t.Fatalf("DecodeBytes() error = %v", err)
	}
	if seq.Width > 20 {
		t.Errorf("Width = %d, want <= 20", seq.Width)
	}
	if seq.Height%2 != 0 || seq.Height < 2 {
		t.Errorf("Height = %d, want even >= 2", seq.Height)
	}
}

func TestDecodeGIF_InvalidInput(t *testing.T) {
	if _, err := DecodeBytes([]byte("not a gif"), DefaultOptions()); err == nil {
		t.Fatal("DecodeBytes(invalid) = nil, want error")
	}
}

func TestDecodeGIF_SixelBandFloorAndWideShrink(t *testing.T) {
	pal := color.Palette{color.RGBA{255, 0, 0, 255}}

	// Exact cellH=19, TargetRows=5 -> reserved 95px -> ((95-1)/6)*6 = 90px (15 bands < 95px).
	sq := image.NewPaletted(image.Rect(0, 0, 32, 32), pal)
	sqData := encodeTestGIF(t, &gif.GIF{
		Image:  []*image.Paletted{sq},
		Delay:  []int{10},
		Config: image.Config{Width: 32, Height: 32},
	})
	seq, err := DecodeBytes(sqData, Options{
		TargetRows:        5,
		MaxCols:           24,
		CellPixelW:        10,
		CellPixelH:        19,
		PixelHeightBand:   6,
		PixelHeightMargin: 1,
	})
	if err != nil {
		t.Fatalf("DecodeBytes(exact sixel) error = %v", err)
	}
	if seq.Height%6 != 0 || seq.Height >= seq.Rows*19 {
		t.Errorf("exact sixel Height=%d for Rows=%d (cellH=19), want multiple of 6 and < %d", seq.Height, seq.Rows, seq.Rows*19)
	}

	// Wide GIF (100x20) shrunk by MaxCols=20 -> rows shrinks to 2 -> height must stay < rows*cellH.
	wide := image.NewPaletted(image.Rect(0, 0, 100, 20), pal)
	wideData := encodeTestGIF(t, &gif.GIF{
		Image:  []*image.Paletted{wide},
		Delay:  []int{10},
		Config: image.Config{Width: 100, Height: 20},
	})
	wideSeq, err := DecodeBytes(wideData, Options{
		TargetRows:        6,
		MaxCols:           20,
		CellPixelW:        10,
		CellPixelH:        19,
		PixelHeightBand:   6,
		PixelHeightMargin: 1,
	})
	if err != nil {
		t.Fatalf("DecodeBytes(wide sixel) error = %v", err)
	}
	if wideSeq.Rows >= 6 {
		t.Errorf("expected wide GIF rows to shrink below 6, got %d", wideSeq.Rows)
	}
	if wideSeq.Height%6 != 0 || wideSeq.Height >= wideSeq.Rows*19 {
		t.Errorf("wide sixel Height=%d for Rows=%d, want multiple of 6 and < %d", wideSeq.Height, wideSeq.Rows, wideSeq.Rows*19)
	}

	// Non-exact small-font cap (MaxPixelHPerRow=12) at TargetRows=1 -> Height must be 6 (< 12).
	oneRow, err := DecodeBytes(sqData, Options{
		TargetRows:        1,
		MaxCols:           24,
		CellPixelW:        9,
		CellPixelH:        18,
		MaxPixelHPerRow:   12,
		PixelHeightBand:   6,
		PixelHeightMargin: 1,
	})
	if err != nil {
		t.Fatalf("DecodeBytes(1-row small font) error = %v", err)
	}
	if oneRow.Height != 6 {
		t.Errorf("1-row small-font sixel Height = %d, want 6", oneRow.Height)
	}
}

type endlessZeroReader struct{}

func (endlessZeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestDecodeGIF_RejectsDecompressionBombsAndOversizedInputs(t *testing.T) {
	pal := color.Palette{color.RGBA{255, 0, 0, 255}}
	tiny := image.NewPaletted(image.Rect(0, 0, 1, 1), pal)
	baseGIF := encodeTestGIF(t, &gif.GIF{
		Image:  []*image.Paletted{tiny},
		Delay:  []int{5},
		Config: image.Config{Width: 1, Height: 1},
	})

	t.Run("65535x65535 logical canvas header bomb", func(t *testing.T) {
		bomb := append([]byte(nil), baseGIF...)
		// Overwrite Logical Screen Descriptor Width & Height (bytes 6..9) with 65535.
		bomb[6], bomb[7] = 0xff, 0xff
		bomb[8], bomb[9] = 0xff, 0xff

		_, err := DecodeBytes(bomb, DefaultOptions())
		if err == nil || !strings.Contains(err.Error(), "exceeds maximum") {
			t.Fatalf("DecodeBytes(65535x65535) error = %v, want exceeds maximum", err)
		}
	})

	t.Run("excessive frame count", func(t *testing.T) {
		frames := make([]*image.Paletted, MaxGIFFrames+1)
		delays := make([]int, MaxGIFFrames+1)
		for i := range frames {
			frames[i] = tiny
			delays[i] = 1
		}
		manyData := encodeTestGIF(t, &gif.GIF{
			Image:  frames,
			Delay:  delays,
			Config: image.Config{Width: 1, Height: 1},
		})
		_, err := DecodeBytes(manyData, DefaultOptions())
		if err == nil || !strings.Contains(err.Error(), "frame count") {
			t.Fatalf("DecodeBytes(too many frames) error = %v, want frame count error", err)
		}
	})

	t.Run("cumulative frame pixel budget exceeded before LZW decode", func(t *testing.T) {
		// Build a minimal syntactically framed GIF stream with 5 frames claiming
		// 4096x4096 each (5 * 16,777,216 = 83,886,080 > MaxDecodedFramePixels).
		var raw bytes.Buffer
		raw.WriteString("GIF89a")
		// Logical screen 4096x4096, 2-color GCT (packed=0x80 -> 6 bytes GCT).
		raw.Write([]byte{0x00, 0x10, 0x00, 0x10, 0x80, 0x00, 0x00})
		raw.Write([]byte{0, 0, 0, 255, 255, 255})
		for i := 0; i < 5; i++ {
			// Image Descriptor: left=0, top=0, w=4096 (0x1000), h=4096 (0x1000), packed=0
			raw.WriteByte(0x2c)
			raw.Write([]byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x10, 0x00, 0x10, 0x00})
			// LZW min code size = 2, 1-byte dummy sub-block, block terminator 0x00.
			raw.Write([]byte{0x02, 0x01, 0x00, 0x00})
		}
		raw.WriteByte(0x3b)

		_, err := DecodeBytes(raw.Bytes(), DefaultOptions())
		if err == nil || !strings.Contains(err.Error(), "cumulative frame pixels") {
			t.Fatalf("DecodeBytes(cumulative pixel bomb) error = %v, want cumulative frame pixels error", err)
		}
	})

	t.Run("unbounded stream capped at MaxGIFBytes", func(t *testing.T) {
		_, err := DecodeGIF(io.LimitReader(endlessZeroReader{}, MaxGIFBytes+1024), DefaultOptions())
		if err == nil || !strings.Contains(err.Error(), "limit") {
			t.Fatalf("DecodeGIF(oversized stream) error = %v, want byte limit error", err)
		}
	})

	t.Run("DecodeFile rejects directory and accepts symlink to regular GIF", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := DecodeFile(dir, DefaultOptions()); err == nil || !strings.Contains(err.Error(), "directory") {
			t.Fatalf("DecodeFile(dir) error = %v, want directory error", err)
		}

		realPath := filepath.Join(dir, "ok.gif")
		if err := os.WriteFile(realPath, baseGIF, 0o600); err != nil {
			t.Fatalf("write ok.gif: %v", err)
		}
		linkPath := filepath.Join(dir, "link.gif")
		if err := os.Symlink(realPath, linkPath); err == nil {
			if _, derr := DecodeFile(linkPath, DefaultOptions()); derr != nil {
				t.Fatalf("DecodeFile(symlink) unexpected error: %v", derr)
			}
		}

		// Oversized file on disk should be rejected before reading.
		hugePath := filepath.Join(dir, "huge.gif")
		hf, err := os.Create(hugePath)
		if err != nil {
			t.Fatalf("create huge.gif: %v", err)
		}
		if err := hf.Truncate(MaxGIFBytes + 1); err != nil {
			_ = hf.Close()
			t.Fatalf("truncate huge.gif: %v", err)
		}
		_ = hf.Close()
		if _, err := DecodeFile(hugePath, DefaultOptions()); err == nil || !strings.Contains(err.Error(), "limit") {
			t.Fatalf("DecodeFile(huge.gif) error = %v, want size limit error", err)
		}
	})

	t.Run("composited canvas amplification bomb (4096x4096 screen with 1000 1x1 frames)", func(t *testing.T) {
		var raw bytes.Buffer
		raw.WriteString("GIF89a")
		// Logical screen 4096x4096, 2-color GCT (packed=0x80 -> 6 bytes GCT).
		raw.Write([]byte{0x00, 0x10, 0x00, 0x10, 0x80, 0x00, 0x00})
		raw.Write([]byte{0, 0, 0, 255, 255, 255})
		for i := 0; i < MaxGIFFrames; i++ {
			raw.WriteByte(0x2c)
			// 1x1 frame at (0,0) -> raw totalPixels is only 1000, but composited is 16.7B.
			raw.Write([]byte{0x00, 0x00, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00})
			raw.Write([]byte{0x02, 0x01, 0x00, 0x00})
		}
		raw.WriteByte(0x3b)

		_, err := DecodeBytes(raw.Bytes(), DefaultOptions())
		if err == nil || !strings.Contains(err.Error(), "composited pixels") {
			t.Fatalf("DecodeBytes(composited amplification bomb) error = %v, want composited pixels error", err)
		}
	})

	t.Run("accepts exact MaxGIFFrames boundary", func(t *testing.T) {
		frames := make([]*image.Paletted, MaxGIFFrames)
		delays := make([]int, MaxGIFFrames)
		for i := range frames {
			frames[i] = tiny
			delays[i] = 1
		}
		exactData := encodeTestGIF(t, &gif.GIF{
			Image:  frames,
			Delay:  delays,
			Config: image.Config{Width: 1, Height: 1},
		})
		seq, err := DecodeBytes(exactData, DefaultOptions())
		if err != nil {
			t.Fatalf("DecodeBytes(exact MaxGIFFrames) unexpected error: %v", err)
		}
		if len(seq.Frames) != MaxGIFFrames {
			t.Fatalf("len(Frames) = %d, want %d", len(seq.Frames), MaxGIFFrames)
		}
	})

	t.Run("accepts valid GIF with NETSCAPE2.0, Comment, PlainText extensions and DisposalPrevious", func(t *testing.T) {
		pal3 := color.Palette{
			color.RGBA{0, 0, 0, 0},
			color.RGBA{255, 0, 0, 255},
			color.RGBA{0, 0, 255, 255},
		}
		f0 := image.NewPaletted(image.Rect(0, 0, 4, 4), pal3)
		f0.SetColorIndex(0, 0, 1) // red
		f1 := image.NewPaletted(image.Rect(0, 0, 2, 2), pal3)
		f1.SetColorIndex(0, 0, 2) // blue over (0,0), disposed as Previous
		f2 := image.NewPaletted(image.Rect(2, 2, 4, 4), pal3)
		f2.SetColorIndex(2, 2, 2) // blue at (2,2); (0,0) should revert to red

		encoded := encodeTestGIF(t, &gif.GIF{
			Image:     []*image.Paletted{f0, f1, f2},
			Delay:     []int{5, 5, 5},
			Disposal:  []byte{gif.DisposalNone, gif.DisposalPrevious, gif.DisposalNone},
			LoopCount: 0, // emits NETSCAPE2.0 Application Extension
			Config:    image.Config{Width: 4, Height: 4},
		})

		// Inject Comment (0xFE) and Plain Text (0x01) extensions before the final trailer (0x3B).
		if encoded[len(encoded)-1] != 0x3b {
			t.Fatalf("encoded GIF missing trailer 0x3b")
		}
		var withExt bytes.Buffer
		withExt.Write(encoded[:len(encoded)-1])
		// Comment Extension: 0x21 0xFE <len=5> "hello" 0x00
		withExt.Write([]byte{0x21, 0xfe, 5, 'h', 'e', 'l', 'l', 'o', 0x00})
		// Plain Text Extension: 0x21 0x01 0x0C <12 header bytes> <len=2> "hi" 0x00
		withExt.Write([]byte{0x21, 0x01, 0x0c, 0, 0, 0, 0, 4, 0, 4, 0, 4, 4, 0, 1, 2, 'h', 'i', 0x00})
		withExt.WriteByte(0x3b)

		seq, err := DecodeBytes(withExt.Bytes(), Options{TargetRows: 2, MaxCols: 10})
		if err != nil {
			t.Fatalf("DecodeBytes(valid extensions + DisposalPrevious) error = %v", err)
		}
		if len(seq.Frames) != 3 {
			t.Fatalf("len(Frames) = %d, want 3", len(seq.Frames))
		}
		// Frame 1 overwrote (0,0) with blue; Frame 2 must restore (0,0) back to red via DisposalPrevious.
		if got := seq.Frames[1].Image.RGBAAt(0, 0); got != (color.RGBA{0, 0, 255, 255}) {
			t.Errorf("frame 1 (0,0) = %v, want blue", got)
		}
		if got := seq.Frames[2].Image.RGBAAt(0, 0); got != (color.RGBA{255, 0, 0, 255}) {
			t.Errorf("frame 2 (0,0) = %v, want restored red", got)
		}
	})
}
