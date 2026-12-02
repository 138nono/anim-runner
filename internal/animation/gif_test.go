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
