package renderer

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
)

const (
	// kittyLiveImageID is the temporary image ID replaced in-place across active ticks.
	kittyLiveImageID = 19991
	// kittyChunkSize is the maximum base64 payload size per APC chunk per Kitty spec.
	kittyChunkSize = 4096
	// KittyCleanupSeq deletes the temporary live placement on interrupt/completion.
	KittyCleanupSeq = "\x1b_Ga=d,d=I,i=19991,q=2\x1b\\"
)

// encodeKitty encodes an RGBA image using the Kitty Graphics Protocol (f=32).
func encodeKitty(img *image.RGBA, cols, rows int, replaceable bool) string {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return ""
	}
	encoded := base64.StdEncoding.EncodeToString(extractNonPremultipliedRGBA(img))
	return formatKittyChunks(encoded, w, h, cols, rows, replaceable)
}

// encodeKittyPair encodes the RGBA payload once and produces both the live
// replaceable APC sequence and the permanent scrollback final APC sequence.
func encodeKittyPair(img *image.RGBA, cols, rows int) (liveEsc, finalEsc string) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return "", ""
	}
	encoded := base64.StdEncoding.EncodeToString(extractNonPremultipliedRGBA(img))
	return formatKittyChunks(encoded, w, h, cols, rows, true),
		formatKittyChunks(encoded, w, h, cols, rows, false)
}

func formatKittyChunks(encoded string, w, h, cols, rows int, replaceable bool) string {
	if cols <= 0 {
		cols = 1
	}
	if rows <= 0 {
		rows = 1
	}

	var buf bytes.Buffer
	if !replaceable {
		buf.WriteString(KittyCleanupSeq)
	}

	total := len(encoded)
	for offset := 0; offset < total; offset += kittyChunkSize {
		end := offset + kittyChunkSize
		more := 1
		if end >= total {
			end = total
			more = 0
		}
		chunk := encoded[offset:end]

		if offset == 0 {
			if replaceable {
				fmt.Fprintf(&buf, "\x1b_Ga=T,f=32,s=%d,v=%d,c=%d,r=%d,i=%d,p=1,C=1,q=2,m=%d;%s\x1b\\",
					w, h, cols, rows, kittyLiveImageID, more, chunk)
			} else {
				fmt.Fprintf(&buf, "\x1b_Ga=T,f=32,s=%d,v=%d,c=%d,r=%d,C=1,q=2,m=%d;%s\x1b\\",
					w, h, cols, rows, more, chunk)
			}
		} else {
			fmt.Fprintf(&buf, "\x1b_Gq=2,m=%d;%s\x1b\\", more, chunk)
		}
	}

	return buf.String()
}

func extractNonPremultipliedRGBA(img *image.RGBA) []byte {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := make([]byte, w*h*4)
	pos := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			if c.A == 0 {
				pos += 4
				continue
			}
			if c.A == 255 {
				out[pos] = c.R
				out[pos+1] = c.G
				out[pos+2] = c.B
				out[pos+3] = 255
			} else {
				a := int(c.A)
				out[pos] = clampByte(int(c.R) * 255 / a)
				out[pos+1] = clampByte(int(c.G) * 255 / a)
				out[pos+2] = clampByte(int(c.B) * 255 / a)
				out[pos+3] = c.A
			}
			pos += 4
		}
	}
	return out
}
