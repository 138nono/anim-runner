package renderer

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"strings"
	"time"

	"github.com/138nono/anim-runner/internal/animation"
)

const (
	upperHalfBlock = '▀'
	lowerHalfBlock = '▄'
	ansiReset      = "\x1b[0m"
	alphaThreshold = 128
)

// PrebakeOptions configures target graphics backend during pre-compilation.
type PrebakeOptions struct {
	Mode Mode
}

// PrebakedFrame holds pre-rendered terminal data for a single animation frame.
type PrebakedFrame struct {
	Mode        Mode
	Lines       []string
	Escape      string
	FinalEscape string
	Rows        int
	Width       int
	Delay       time.Duration
}

// PrebakedAnimation stores all pre-compiled frames ready for low-overhead rendering.
type PrebakedAnimation struct {
	Mode         Mode
	Frames       []PrebakedFrame
	Rows         int
	GraphicWidth int
}

// Prebake converts an RGBA animation sequence into ANSI 24-bit TrueColor half-block frames.
func Prebake(seq *animation.Sequence) (*PrebakedAnimation, error) {
	return PrebakeWithOptions(seq, PrebakeOptions{Mode: ModeHalfBlock})
}

// PrebakeWithOptions pre-compiles an RGBA animation sequence for the specified
// concrete graphics backend (halfblock, sixel, or kitty).
func PrebakeWithOptions(seq *animation.Sequence, opts PrebakeOptions) (*PrebakedAnimation, error) {
	if seq == nil || len(seq.Frames) == 0 {
		return nil, errors.New("prebake: empty animation sequence")
	}

	mode := opts.Mode
	if mode == "" || mode == ModeAuto {
		mode = ModeHalfBlock
	}

	cols := seq.Cols
	if cols <= 0 {
		cols = seq.Width
	}
	rows := seq.Rows
	if rows <= 0 {
		rows = (seq.Height + 1) / 2
	}
	if rows < 1 {
		rows = 1
	}

	frames := make([]PrebakedFrame, 0, len(seq.Frames))
	for i, f := range seq.Frames {
		if f.Image == nil {
			return nil, errors.New("prebake: nil frame image")
		}

		isLast := i == len(seq.Frames)-1
		switch mode {
		case ModeSixel:
			frames = append(frames, PrebakedFrame{
				Mode:   ModeSixel,
				Escape: encodeSixel(f.Image),
				Rows:   rows,
				Width:  cols,
				Delay:  f.Delay,
			})

		case ModeKitty:
			var liveEsc, finalEsc string
			if isLast {
				liveEsc, finalEsc = encodeKittyPair(f.Image, cols, rows)
			} else {
				liveEsc = encodeKitty(f.Image, cols, rows, true)
			}
			frames = append(frames, PrebakedFrame{
				Mode:        ModeKitty,
				Escape:      liveEsc,
				FinalEscape: finalEsc,
				Rows:        rows,
				Width:       cols,
				Delay:       f.Delay,
			})

		default:
			lines := renderRGBA(f.Image)
			frames = append(frames, PrebakedFrame{
				Mode:  ModeHalfBlock,
				Lines: lines,
				Rows:  len(lines),
				Width: cols,
				Delay: f.Delay,
			})
			rows = len(lines)
		}
	}

	return &PrebakedAnimation{
		Mode:         mode,
		Frames:       frames,
		Rows:         rows,
		GraphicWidth: cols,
	}, nil
}

// CleanupSequence returns any terminal escape sequence needed to clear temporary
// live graphics placements on interrupt (non-empty for Kitty).
func (p *PrebakedAnimation) CleanupSequence() string {
	if p != nil && p.Mode == ModeKitty {
		return KittyCleanupSeq
	}
	return ""
}

// FrameAt returns the frame at index (wrapping around safely).
func (p *PrebakedAnimation) FrameAt(index int) PrebakedFrame {
	if p == nil || len(p.Frames) == 0 {
		return PrebakedFrame{}
	}
	n := len(p.Frames)
	idx := index % n
	if idx < 0 {
		idx += n
	}
	return p.Frames[idx]
}

// FinalFrame returns the last frame of the animation for post-completion display.
func (p *PrebakedAnimation) FinalFrame() PrebakedFrame {
	if p == nil || len(p.Frames) == 0 {
		return PrebakedFrame{}
	}
	return p.Frames[len(p.Frames)-1]
}

type rgb struct {
	r, g, b uint8
	set     bool
}

func renderRGBA(img *image.RGBA) []string {
	b := img.Bounds()
	h := b.Dy()
	rows := (h + 1) / 2
	lines := make([]string, 0, rows)

	for row := 0; row < rows; row++ {
		yTop := b.Min.Y + row*2
		yBot := yTop + 1

		var sb strings.Builder
		var curFG, curBG rgb
		hasANSI := false

		for x := b.Min.X; x < b.Max.X; x++ {
			top, topOpaque := unpremultiplyOpaque(img.RGBAAt(x, yTop))
			var bot rgb
			var botOpaque bool
			if yBot < b.Max.Y {
				bot, botOpaque = unpremultiplyOpaque(img.RGBAAt(x, yBot))
			}

			switch {
			case !topOpaque && !botOpaque:
				if curFG.set || curBG.set {
					sb.WriteString(ansiReset)
					curFG = rgb{}
					curBG = rgb{}
				}
				sb.WriteByte(' ')

			case topOpaque && !botOpaque:
				if curBG.set {
					sb.WriteString(ansiReset)
					curFG = rgb{}
					curBG = rgb{}
				}
				if curFG != top {
					fmt.Fprintf(&sb, "\x1b[38;2;%d;%d;%dm", top.r, top.g, top.b)
					curFG = top
					hasANSI = true
				}
				sb.WriteRune(upperHalfBlock)

			case !topOpaque && botOpaque:
				if curBG.set {
					sb.WriteString(ansiReset)
					curFG = rgb{}
					curBG = rgb{}
				}
				if curFG != bot {
					fmt.Fprintf(&sb, "\x1b[38;2;%d;%d;%dm", bot.r, bot.g, bot.b)
					curFG = bot
					hasANSI = true
				}
				sb.WriteRune(lowerHalfBlock)

			default:
				if curFG != top {
					fmt.Fprintf(&sb, "\x1b[38;2;%d;%d;%dm", top.r, top.g, top.b)
					curFG = top
					hasANSI = true
				}
				if curBG != bot {
					fmt.Fprintf(&sb, "\x1b[48;2;%d;%d;%dm", bot.r, bot.g, bot.b)
					curBG = bot
					hasANSI = true
				}
				sb.WriteRune(upperHalfBlock)
			}
		}

		if hasANSI && (curFG.set || curBG.set) {
			sb.WriteString(ansiReset)
		}
		lines = append(lines, sb.String())
	}

	return lines
}

func unpremultiplyOpaque(c color.RGBA) (rgb, bool) {
	if c.A < alphaThreshold {
		return rgb{}, false
	}
	if c.A == 255 {
		return rgb{r: c.R, g: c.G, b: c.B, set: true}, true
	}
	a := int(c.A)
	return rgb{
		r:   clampByte(int(c.R) * 255 / a),
		g:   clampByte(int(c.G) * 255 / a),
		b:   clampByte(int(c.B) * 255 / a),
		set: true,
	}, true
}

func clampByte(v int) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}
