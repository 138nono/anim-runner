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
	// DefaultTargetRows is the default animation height in terminal rows.
	DefaultTargetRows = 6
	// DefaultMaxCols is the default maximum animation width in terminal columns.
	DefaultMaxCols = 24
	// DefaultMinFrameDelay is the minimum delay applied when a GIF specifies 0ms frames.
	DefaultMinFrameDelay = 40 * time.Millisecond
)

// Options configures GIF decoding and resizing.
type Options struct {
	TargetRows        int
	MaxCols           int
	CellPixelW        int
	CellPixelH        int
	MaxPixelHPerRow   int
	PixelHeightMargin int
	PixelHeightBand   int
	MinFrameDelay     time.Duration
}

// DefaultOptions returns standard animation decode options (half-block: 1x2 pixels per cell).
func DefaultOptions() Options {
	return Options{
		TargetRows:    DefaultTargetRows,
		MaxCols:       DefaultMaxCols,
		CellPixelW:    1,
		CellPixelH:    2,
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
	if o.CellPixelW <= 0 {
		o.CellPixelW = 1
	}
	if o.CellPixelH <= 0 {
		o.CellPixelH = 2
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

// Sequence holds all decoded frames of an animation along with both pixel and
// character-cell dimensions.
type Sequence struct {
	Frames []Frame
	Width  int
	Height int
	Cols   int
	Rows   int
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
// frames, and resizes them to fit the target terminal cell and pixel dimensions.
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

	cols, rows, targetW, targetH := computeTargetDimensions(canvasW, canvasH, opts)
	// Use NearestNeighbor when upscaling or minor downscaling so pixel art stays razor sharp;
	// use BiLinear only when significantly downscaling larger images.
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
		Cols:   cols,
		Rows:   rows,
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

func computeTargetDimensions(srcW, srcH int, opts Options) (cols, rows, pixelW, pixelH int) {
	rows = opts.TargetRows
	aspectCell := float64(opts.CellPixelH) / float64(opts.CellPixelW)
	cols = int(math.Round(float64(srcW) * (float64(rows) * aspectCell) / float64(srcH)))
	if cols < 1 {
		cols = 1
	}
	if cols > opts.MaxCols {
		cols = opts.MaxCols
		rows = int(math.Round(float64(srcH) * float64(cols) / (float64(srcW) * aspectCell)))
		if rows < 1 {
			rows = 1
		}
	}

	// Half-block mode (1x2 pixels per cell): keep exact legacy behavior.
	if opts.CellPixelW == 1 && opts.CellPixelH == 2 {
		pixelH = rows * 2
		pixelW = cols
		return cols, rows, pixelW, pixelH
	}

	effCellH := opts.CellPixelH
	if opts.MaxPixelHPerRow > 0 && opts.MaxPixelHPerRow < effCellH {
		effCellH = opts.MaxPixelHPerRow
	}

	maxH := rows*effCellH - opts.PixelHeightMargin
	if opts.PixelHeightBand > 1 {
		maxH = (maxH / opts.PixelHeightBand) * opts.PixelHeightBand
	}
	if maxH < 1 {
		if opts.PixelHeightBand > 1 {
			maxH = opts.PixelHeightBand
		} else {
			maxH = 2
		}
	}

	pixelH = maxH
	pixelW = int(math.Round(float64(srcW) * float64(pixelH) / float64(srcH)))
	if pixelW < 1 {
		pixelW = 1
	}
	if maxW := cols * opts.CellPixelW; maxW > 0 && pixelW > maxW {
		pixelW = maxW
		pixelH = int(math.Round(float64(srcH) * float64(pixelW) / float64(srcW)))
		if opts.PixelHeightBand > 1 && pixelH >= opts.PixelHeightBand {
			pixelH = (pixelH / opts.PixelHeightBand) * opts.PixelHeightBand
		}
		if pixelH > maxH {
			pixelH = maxH
		}
		if pixelH < 2 {
			pixelH = 2
		}
	}
	return cols, rows, pixelW, pixelH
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
