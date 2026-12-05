package animation

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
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
