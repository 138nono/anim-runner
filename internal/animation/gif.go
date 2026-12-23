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

	// MaxGIFBytes is the maximum permitted input size of a GIF stream (32 MiB).
	MaxGIFBytes = 32 * 1024 * 1024
	// MaxCanvasDimension caps logical canvas and individual frame width/height
	// to prevent multi-gigabyte RGBA allocations (GIF decompression bombs).
	MaxCanvasDimension = 4096
	// MaxGIFFrames caps the number of animation frames decoded from a single GIF.
	MaxGIFFrames = 1000
	// MaxDecodedFramePixels caps cumulative raw frame pixels (sum of w*h across
	// all frames) before LZW decompression (~64 MiB for decoded paletted frame
	// buffers; combined with input bytes and RGBA canvas buffers, peak memory stays bounded).
	MaxDecodedFramePixels = 64 * 1024 * 1024
	// MaxCompositedPixels caps total composited canvas pixels across all frames
	// (frameCount * canvasW * canvasH) to prevent CPU/GC amplification bombs
	// such as a 4096x4096 logical screen with 1000 tiny 1x1 frames.
	MaxCompositedPixels = 128 * 1024 * 1024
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

// DecodeFile reads and decodes a regular GIF file from disk within size limits.
func DecodeFile(path string, opts Options) (*Sequence, error) {
	f, info, err := openRegularFileNonBlocking(path)
	if f != nil {
		defer func() {
			_ = f.Close()
		}()
	}
	if err != nil {
		return nil, fmt.Errorf("open gif %q: %w", path, err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("open gif %q: path is a directory", path)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("open gif %q: path is not a regular file", path)
	}
	if info.Size() > MaxGIFBytes {
		return nil, fmt.Errorf("decode gif %q: file size %d exceeds %d-byte limit", path, info.Size(), MaxGIFBytes)
	}

	data, err := readLimitedBytes(f, MaxGIFBytes, info.Size())
	if err != nil {
		return nil, fmt.Errorf("decode gif %q: %w", path, err)
	}
	return decodeGIFBytes(data, opts)
}

// DecodeBytes decodes a GIF from an in-memory byte slice.
func DecodeBytes(data []byte, opts Options) (*Sequence, error) {
	if len(data) > MaxGIFBytes {
		return nil, fmt.Errorf("decode gif: input size %d exceeds %d-byte limit", len(data), MaxGIFBytes)
	}
	return decodeGIFBytes(data, opts)
}

// DecodeGIF decodes a GIF stream, composites disposal frames into full RGBA
// frames, and resizes them to fit the target terminal cell and pixel dimensions.
func DecodeGIF(r io.Reader, opts Options) (*Sequence, error) {
	data, err := readLimitedBytes(r, MaxGIFBytes, 0)
	if err != nil {
		return nil, fmt.Errorf("decode gif: %w", err)
	}
	return decodeGIFBytes(data, opts)
}

func readLimitedBytes(r io.Reader, maxBytes, sizeHint int64) ([]byte, error) {
	if r == nil {
		return nil, errors.New("nil reader")
	}
	if sizeHint > 0 && sizeHint <= maxBytes {
		// Pre-allocate exact capacity (+1 sentinel byte to detect concurrent growth
		// past maxBytes) so large files avoid io.ReadAll's 2x slice-doubling spike.
		buf := make([]byte, sizeHint+1)
		n := 0
		for n < len(buf) {
			nr, err := r.Read(buf[n:])
			n += nr
			if err == io.EOF {
				return buf[:n], nil
			}
			if err != nil {
				return nil, err
			}
		}
		if int64(n) > maxBytes {
			return nil, fmt.Errorf("input exceeds %d-byte limit", maxBytes)
		}
		rest, err := io.ReadAll(io.LimitReader(r, maxBytes-int64(n)+1))
		if err != nil {
			return nil, err
		}
		if int64(n)+int64(len(rest)) > maxBytes {
			return nil, fmt.Errorf("input exceeds %d-byte limit", maxBytes)
		}
		return append(buf[:n], rest...), nil
	}

	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("input exceeds %d-byte limit", maxBytes)
	}
	return data, nil
}

func decodeGIFBytes(data []byte, opts Options) (*Sequence, error) {
	opts = opts.normalized()

	if err := inspectGIFLimits(data); err != nil {
		return nil, fmt.Errorf("decode gif: %w", err)
	}

	g, err := gif.DecodeAll(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode gif: %w", err)
	}
	if len(g.Image) == 0 {
		return nil, errors.New("decode gif: animation contains no frames")
	}
	if len(g.Image) > MaxGIFFrames {
		return nil, fmt.Errorf("decode gif: frame count %d exceeds maximum %d", len(g.Image), MaxGIFFrames)
	}

	canvasW, canvasH := canvasDimensions(g)
	if canvasW <= 0 || canvasH <= 0 {
		return nil, fmt.Errorf("decode gif: invalid canvas size %dx%d", canvasW, canvasH)
	}
	if canvasW > MaxCanvasDimension || canvasH > MaxCanvasDimension {
		return nil, fmt.Errorf("decode gif: canvas size %dx%d exceeds maximum %dx%d", canvasW, canvasH, MaxCanvasDimension, MaxCanvasDimension)
	}
	if composited := int64(len(g.Image)) * int64(canvasW) * int64(canvasH); composited > MaxCompositedPixels {
		return nil, fmt.Errorf("decode gif: total composited pixels (%d) exceed maximum %d", composited, MaxCompositedPixels)
	}

	cols, rows, targetW, targetH := computeTargetDimensions(canvasW, canvasH, opts)
	// Use NearestNeighbor when upscaling or minor downscaling so pixel art stays razor sharp;
	// use BiLinear only when significantly downscaling larger images.
	useBilinear := canvasW > targetW*2 || canvasH > targetH*2

	canvas := image.NewRGBA(image.Rect(0, 0, canvasW, canvasH))
	var prevScratch *image.RGBA
	frames := make([]Frame, 0, len(g.Image))

	for i, src := range g.Image {
		if src == nil {
			return nil, fmt.Errorf("decode gif: frame %d is nil", i)
		}
		sb := src.Bounds()
		if sb.Dx() > MaxCanvasDimension || sb.Dy() > MaxCanvasDimension {
			return nil, fmt.Errorf("decode gif: frame %d size %dx%d exceeds maximum %dx%d", i, sb.Dx(), sb.Dy(), MaxCanvasDimension, MaxCanvasDimension)
		}

		var disposal byte
		if i < len(g.Disposal) {
			disposal = g.Disposal[i]
		}

		// Save only the overwritten sub-rectangle into a single reused scratch
		// buffer for DisposalPrevious to avoid per-frame full-canvas allocations.
		saveRect := sb.Intersect(canvas.Bounds())
		if disposal == gif.DisposalPrevious && !saveRect.Empty() {
			if prevScratch == nil {
				prevScratch = image.NewRGBA(canvas.Bounds())
			}
			draw.Draw(prevScratch, saveRect, canvas, saveRect.Min, draw.Src)
		}

		draw.Draw(canvas, sb, src, sb.Min, draw.Over)

		resized := scaleImage(canvas, targetW, targetH, useBilinear)
		delay := frameDelay(g.Delay, i, opts.MinFrameDelay)
		frames = append(frames, Frame{
			Image: resized,
			Delay: delay,
		})

		switch disposal {
		case gif.DisposalBackground:
			draw.Draw(canvas, sb, image.Transparent, image.Point{}, draw.Src)
		case gif.DisposalPrevious:
			if prevScratch != nil && !saveRect.Empty() {
				draw.Draw(canvas, saveRect, prevScratch, saveRect.Min, draw.Src)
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

// inspectGIFLimits scans GIF87a/GIF89a block headers prior to LZW decompression
// so crafted decompression bombs (e.g. 65535x65535 logical canvas or thousands
// of large single-color frames) are rejected before gif.DecodeAll allocates memory.
// Malformed framing returns nil so gif.DecodeAll reports standard syntax errors.
func inspectGIFLimits(data []byte) error {
	if len(data) < 13 {
		return nil
	}
	hdr := string(data[:6])
	if hdr != "GIF87a" && hdr != "GIF89a" {
		return nil
	}

	screenW := int(data[6]) | int(data[7])<<8
	screenH := int(data[8]) | int(data[9])<<8
	if screenW > MaxCanvasDimension || screenH > MaxCanvasDimension {
		return fmt.Errorf("canvas size %dx%d exceeds maximum %dx%d", screenW, screenH, MaxCanvasDimension, MaxCanvasDimension)
	}

	pos := 13
	if fields := data[10]; fields&0x80 != 0 {
		pos += 3 * (1 << (1 + uint(fields&0x07)))
	}
	if pos > len(data) {
		return nil
	}

	skipSubBlocks := func() bool {
		for {
			if pos >= len(data) {
				return false
			}
			n := int(data[pos])
			pos++
			if n == 0 {
				return true
			}
			if pos+n > len(data) {
				return false
			}
			pos += n
		}
	}

	canvasW, canvasH := screenW, screenH
	frameCount := 0
	var totalPixels int64

	for pos < len(data) {
		block := data[pos]
		pos++

		switch block {
		case 0x3B: // Trailer
			return nil

		case 0x21: // Extension
			if pos >= len(data) {
				return nil
			}
			ext := data[pos]
			pos++
			switch ext {
			case 0xF9: // Graphic Control Extension (fixed 6 bytes: 0x04 + 4 bytes + 0x00)
				if pos+6 > len(data) || data[pos] != 4 || data[pos+5] != 0 {
					return nil
				}
				pos += 6
			case 0x01: // Plain Text Extension (13-byte header + sub-blocks)
				if pos+13 > len(data) {
					return nil
				}
				pos += 13
				if !skipSubBlocks() {
					return nil
				}
			case 0xFE: // Comment Extension
				if !skipSubBlocks() {
					return nil
				}
			case 0xFF: // Application Extension
				if pos >= len(data) {
					return nil
				}
				appSize := int(data[pos])
				pos++
				if pos+appSize > len(data) {
					return nil
				}
				pos += appSize
				if !skipSubBlocks() {
					return nil
				}
			default:
				return nil
			}

		case 0x2C: // Image Descriptor
			if pos+9 > len(data) {
				return nil
			}
			left := int(data[pos]) | int(data[pos+1])<<8
			top := int(data[pos+2]) | int(data[pos+3])<<8
			fw := int(data[pos+4]) | int(data[pos+5])<<8
			fh := int(data[pos+6]) | int(data[pos+7])<<8
			fields := data[pos+8]
			pos += 9

			frameCount++
			if frameCount > MaxGIFFrames {
				return fmt.Errorf("frame count exceeds maximum %d", MaxGIFFrames)
			}
			if fw > MaxCanvasDimension || fh > MaxCanvasDimension || left+fw > MaxCanvasDimension || top+fh > MaxCanvasDimension {
				return fmt.Errorf("frame %d bounds (%d,%d)+%dx%d exceed maximum dimension %d", frameCount-1, left, top, fw, fh, MaxCanvasDimension)
			}
			if canvasW <= 0 || canvasH <= 0 {
				canvasW, canvasH = fw, fh
			}
			if canvasW > 0 && canvasH > 0 {
				if composited := int64(frameCount) * int64(canvasW) * int64(canvasH); composited > MaxCompositedPixels {
					return fmt.Errorf("total composited pixels (%d) exceed maximum %d", composited, MaxCompositedPixels)
				}
			}
			if fw > 0 && fh > 0 {
				totalPixels += int64(fw) * int64(fh)
				if totalPixels > MaxDecodedFramePixels {
					return fmt.Errorf("cumulative frame pixels (%d) exceed maximum %d", totalPixels, MaxDecodedFramePixels)
				}
			}

			if fields&0x80 != 0 {
				ctBytes := 3 * (1 << (1 + uint(fields&0x07)))
				if pos+ctBytes > len(data) {
					return nil
				}
				pos += ctBytes
			}
			// Skip LZW minimum code size byte + compressed image sub-blocks.
			if pos >= len(data) {
				return nil
			}
			pos++
			if !skipSubBlocks() {
				return nil
			}

		default:
			return nil
		}
	}

	return nil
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
