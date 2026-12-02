package animation

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/gif"
	"io"
	"math"
	"os"
	"time"

	xdraw "golang.org/x/image/draw"
)

const (
	// DefaultTargetRows is the default animation height in terminal rows (2 pixels per row).
	DefaultTargetRows = 6
	// DefaultMaxCols is the default maximum animation width in terminal columns.
	DefaultMaxCols = 24
	// DefaultMinFrameDelay is the minimum delay applied when a GIF specifies 0ms frames.
	DefaultMinFrameDelay = 40 * time.Millisecond
)

// Options configures GIF decoding and resizing.
type Options struct {
	TargetRows    int
	MaxCols       int
	MinFrameDelay time.Duration
}

// DefaultOptions returns standard animation decode options.
func DefaultOptions() Options {
	return Options{
		TargetRows:    DefaultTargetRows,
		MaxCols:       DefaultMaxCols,
		MinFrameDelay: DefaultMinFrameDelay,
	}
}

func (o Options) normalized() Options {
	if o.TargetRows <= 0 {
		o.TargetRows = DefaultTargetRows
	}
	if o.MaxCols <= 0 {
		o.MaxCols = DefaultMaxCols
	}
	if o.MinFrameDelay <= 0 {
		o.MinFrameDelay = DefaultMinFrameDelay
	}
	return o
}

// Frame is a fully composited and resized RGBA animation frame.
type Frame struct {
	Image *image.RGBA
	Delay time.Duration
}

// Sequence holds all decoded frames of an animation.
type Sequence struct {
	Frames []Frame
	Width  int
	Height int
}

// DecodeFile reads and decodes a GIF file from disk.
func DecodeFile(path string, opts Options) (*Sequence, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open gif %q: %w", path, err)
	}
	defer func() {
		_ = f.Close()
	}()
	return DecodeGIF(f, opts)
}

// DecodeBytes decodes a GIF from an in-memory byte slice.
func DecodeBytes(data []byte, opts Options) (*Sequence, error) {
	return DecodeGIF(bytes.NewReader(data), opts)
}

// DecodeGIF decodes a GIF stream, composites disposal frames into full RGBA
// frames, and resizes them to fit half-block terminal dimensions.
func DecodeGIF(r io.Reader, opts Options) (*Sequence, error) {
	opts = opts.normalized()

	g, err := gif.DecodeAll(r)
	if err != nil {
		return nil, fmt.Errorf("decode gif: %w", err)
	}
	if len(g.Image) == 0 {
		return nil, errors.New("decode gif: animation contains no frames")
	}

	canvasW, canvasH := canvasDimensions(g)
	if canvasW <= 0 || canvasH <= 0 {
		return nil, fmt.Errorf("decode gif: invalid canvas size %dx%d", canvasW, canvasH)
	}

	targetW, targetH := computeTargetSize(canvasW, canvasH, opts.TargetRows, opts.MaxCols)
	useBilinear := canvasW > targetW*2 || canvasH > targetH*2

	canvas := image.NewRGBA(image.Rect(0, 0, canvasW, canvasH))
	frames := make([]Frame, 0, len(g.Image))

	for i, src := range g.Image {
		var disposal byte
		if i < len(g.Disposal) {
			disposal = g.Disposal[i]
		}

		var prev *image.RGBA
		if disposal == gif.DisposalPrevious {
			prev = cloneRGBA(canvas)
		}

		draw.Draw(canvas, src.Bounds(), src, src.Bounds().Min, draw.Over)

		resized := scaleImage(canvas, targetW, targetH, useBilinear)
		delay := frameDelay(g.Delay, i, opts.MinFrameDelay)
		frames = append(frames, Frame{
			Image: resized,
			Delay: delay,
		})

		switch disposal {
		case gif.DisposalBackground:
			draw.Draw(canvas, src.Bounds(), image.Transparent, image.Point{}, draw.Src)
		case gif.DisposalPrevious:
			if prev != nil {
				canvas = prev
			}
		}
	}

	return &Sequence{
		Frames: frames,
		Width:  targetW,
		Height: targetH,
	}, nil
}

func canvasDimensions(g *gif.GIF) (int, int) {
	w, h := g.Config.Width, g.Config.Height
	if w > 0 && h > 0 {
		return w, h
	}
	b := g.Image[0].Bounds()
	return b.Dx(), b.Dy()
}

func computeTargetSize(srcW, srcH, targetRows, maxCols int) (int, int) {
	targetH := targetRows * 2
	targetW := int(math.Round(float64(srcW) * float64(targetH) / float64(srcH)))
	if targetW < 1 {
		targetW = 1
	}
	if targetW > maxCols {
		targetW = maxCols
		scaledH := int(math.Round(float64(srcH) * float64(targetW) / float64(srcW)))
		if scaledH < 2 {
			scaledH = 2
		}
		if scaledH%2 != 0 {
			scaledH++
		}
		targetH = scaledH
	}
	return targetW, targetH
}

func scaleImage(src *image.RGBA, width, height int, bilinear bool) *image.RGBA {
	if src.Bounds().Dx() == width && src.Bounds().Dy() == height {
		return cloneRGBA(src)
	}
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	if bilinear {
		xdraw.BiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	} else {
		xdraw.NearestNeighbor.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	}
	return dst
}

func cloneRGBA(src *image.RGBA) *image.RGBA {
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	return dst
}

func frameDelay(delays []int, idx int, minDelay time.Duration) time.Duration {
	if idx >= len(delays) || delays[idx] <= 0 {
		return minDelay
	}
	d := time.Duration(delays[idx]) * 10 * time.Millisecond
	if d < minDelay {
		return minDelay
	}
	return d
}
