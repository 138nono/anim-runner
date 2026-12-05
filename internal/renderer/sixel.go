package renderer

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"strconv"
)

const maxSixelColors = 255

// encodeSixel encodes an RGBA image as a DEC Sixel DCS sequence with transparent
// background (P2=1) and run-length compression.
func encodeSixel(img *image.RGBA) string {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return ""
	}

	palette, indexed := buildSixelIndexed(img)
	if len(palette) == 0 {
		// Completely transparent frame: emit minimal empty transparent sixel raster.
		return fmt.Sprintf("\x1bP0;1;q\"1;1;%d;%d\x1b\\", w, h)
	}

	var buf bytes.Buffer
	// P1=0 (default aspect), P2=1 (transparent background for 0-bit pixels).
	fmt.Fprintf(&buf, "\x1bP0;1;q\"1;1;%d;%d", w, h)

	// Emit color register definitions (#idx;2;R%;G%;B%).
	for idx, c := range palette {
		rPct := int(math.Round(float64(c.r) * 100 / 255))
		gPct := int(math.Round(float64(c.g) * 100 / 255))
		bPct := int(math.Round(float64(c.b) * 100 / 255))
		fmt.Fprintf(&buf, "#%d;2;%d;%d;%d", idx, rPct, gPct, bPct)
	}

	bands := (h + 5) / 6
	usedInBand := make([]bool, len(palette))
	var activeColors []int

	for band := 0; band < bands; band++ {
		yBase := band * 6
		clear(usedInBand)
		activeColors = activeColors[:0]

		maxDy := 6
		if yBase+maxDy > h {
			maxDy = h - yBase
		}

		for dy := 0; dy < maxDy; dy++ {
			rowOff := (yBase + dy) * w
			for x := 0; x < w; x++ {
				ci := indexed[rowOff+x]
				if ci >= 0 && !usedInBand[ci] {
					usedInBand[ci] = true
					activeColors = append(activeColors, int(ci))
				}
			}
		}

		for colorIdx, ci := range activeColors {
			// Find the rightmost column with a non-zero mask for this color;
			// with P2=1 (transparent background), trailing '?' pixels can be omitted.
			lastX := -1
			for x := w - 1; x >= 0; x-- {
				for dy := 0; dy < maxDy; dy++ {
					if int(indexed[(yBase+dy)*w+x]) == ci {
						lastX = x
						break
					}
				}
				if lastX >= 0 {
					break
				}
			}
			if lastX < 0 {
				continue
			}

			if colorIdx > 0 {
				// Graphics carriage return: overlay next color on the same 6px band.
				buf.WriteByte('$')
			}
			buf.WriteByte('#')
			buf.WriteString(strconv.Itoa(ci))

			var prevChar byte
			runLen := 0
			for x := 0; x <= lastX; x++ {
				var mask byte
				for dy := 0; dy < maxDy; dy++ {
					if int(indexed[(yBase+dy)*w+x]) == ci {
						mask |= 1 << dy
					}
				}
				ch := byte('?') + mask
				if runLen == 0 {
					prevChar = ch
					runLen = 1
				} else if ch == prevChar {
					runLen++
				} else {
					writeSixelRun(&buf, prevChar, runLen)
					prevChar = ch
					runLen = 1
				}
			}
			if runLen > 0 {
				writeSixelRun(&buf, prevChar, runLen)
			}
		}

		if band < bands-1 {
			// Graphics newline: advance down 6 pixels to the next band.
			buf.WriteByte('-')
		}
	}

	buf.WriteString("\x1b\\")
	return buf.String()
}

func writeSixelRun(buf *bytes.Buffer, ch byte, count int) {
	if count >= 4 {
		buf.WriteByte('!')
		buf.WriteString(strconv.Itoa(count))
		buf.WriteByte(ch)
		return
	}
	for i := 0; i < count; i++ {
		buf.WriteByte(ch)
	}
}

// buildSixelIndexed maps each opaque pixel to a palette index (0..254) and
// transparent pixels to -1. Uses exact colors when unique opaque colors <= 255,
// falling back to a fast 6x6x6 color cube when an image has > 255 colors.
func buildSixelIndexed(img *image.RGBA) ([]rgb, []int16) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	indexed := make([]int16, w*h)

	colorMap := make(map[rgb]int16, 64)
	palette := make([]rgb, 0, 64)
	overflow := false

	idx := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c, opaque := unpremultiplyOpaque(img.RGBAAt(x, y))
			if !opaque {
				indexed[idx] = -1
				idx++
				continue
			}
			ci, ok := colorMap[c]
			if !ok {
				if len(palette) >= maxSixelColors {
					overflow = true
					break
				}
				ci = int16(len(palette))
				colorMap[c] = ci
				palette = append(palette, c)
			}
			indexed[idx] = ci
			idx++
		}
		if overflow {
			break
		}
	}

	if !overflow {
		return palette, indexed
	}

	// Quantize to 6x6x6 cube (<= 216 colors).
	palette = palette[:0]
	var cubeIdx [216]int16
	for i := range cubeIdx {
		cubeIdx[i] = -1
	}

	idx = 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c, opaque := unpremultiplyOpaque(img.RGBAAt(x, y))
			if !opaque {
				indexed[idx] = -1
				idx++
				continue
			}
			rq := (int(c.r)*5 + 127) / 255
			gq := (int(c.g)*5 + 127) / 255
			bq := (int(c.b)*5 + 127) / 255
			slot := rq*36 + gq*6 + bq
			ci := cubeIdx[slot]
			if ci < 0 {
				ci = int16(len(palette))
				cubeIdx[slot] = ci
				palette = append(palette, rgb{
					r:   uint8(rq * 51),
					g:   uint8(gq * 51),
					b:   uint8(bq * 51),
					set: true,
				})
			}
			indexed[idx] = ci
			idx++
		}
	}
	return palette, indexed
}
