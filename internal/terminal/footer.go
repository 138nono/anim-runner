package terminal

import (
	"bytes"
	"fmt"
	"io"
	"sync"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
)

// FooterRegion manages real-time log output scrolling above a bottom-anchored
// animation footer while preserving terminal scrollback history.
type FooterRegion struct {
	mu             sync.Mutex
	out            io.Writer
	width          int
	active         bool
	restored       bool
	renderDisabled bool
	drawnLines     int
	footerLines    []string
	pending        []byte
}

// NewFooterRegion creates a new thread-safe FooterRegion writing to out.
func NewFooterRegion(out io.Writer, width int) *FooterRegion {
	if width <= 0 {
		width = DefaultWidth
	}
	return &FooterRegion{
		out:   out,
		width: width,
	}
}

// Start hides the terminal cursor and marks the region active.
func (f *FooterRegion) Start() error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.active {
		return nil
	}
	f.active = true
	f.restored = false
	if _, err := io.WriteString(f.out, HideCursor); err != nil {
		f.renderDisabled = true
		return err
	}
	return nil
}

// SetWidth updates the terminal column width used to avoid unintended wrapping.
func (f *FooterRegion) SetWidth(width int) {
	if width <= 0 {
		return
	}
	f.mu.Lock()
	f.width = width
	f.mu.Unlock()
}

// Width returns the currently configured terminal width.
func (f *FooterRegion) Width() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.width
}

// WriteOutput writes child process output above the footer. Complete lines
// (terminated by '\n') are flushed permanently into scrollback, while partial
// lines are rendered cleanly above the footer until completed.
func (f *FooterRegion) WriteOutput(chunk []byte) error {
	if len(chunk) == 0 {
		return nil
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if f.renderDisabled {
		_, err := f.out.Write(chunk)
		return err
	}

	lastNL := bytes.LastIndexByte(chunk, '\n')
	if lastNL >= 0 {
		f.clearActiveLocked()

		if len(f.pending) > 0 {
			if _, err := f.out.Write(f.pending); err != nil {
				f.renderDisabled = true
				return err
			}
			f.pending = f.pending[:0]
		}

		if _, err := f.out.Write(chunk[:lastNL+1]); err != nil {
			f.renderDisabled = true
			return err
		}

		if lastNL+1 < len(chunk) {
			f.appendPendingLocked(chunk[lastNL+1:])
		}
		f.drawActiveLocked()
		return nil
	}

	f.clearActiveLocked()
	f.appendPendingLocked(chunk)
	f.drawActiveLocked()
	return nil
}

// RenderFooter updates the bottom-anchored animation lines.
func (f *FooterRegion) RenderFooter(lines []string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.footerLines = append(f.footerLines[:0], lines...)
	if f.renderDisabled || !f.active {
		return
	}
	f.clearActiveLocked()
	f.drawActiveLocked()
}

// Finish flushes any remaining partial child output, renders the final static
// frame so it remains visible in scrollback history, and restores cursor state.
func (f *FooterRegion) Finish(finalLines []string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.restored {
		return
	}

	if !f.renderDisabled {
		f.clearActiveLocked()

		if len(f.pending) > 0 {
			_, _ = f.out.Write(f.pending)
			if !bytes.HasSuffix(f.pending, []byte("\n")) {
				_, _ = io.WriteString(f.out, "\r\n")
			}
			f.pending = f.pending[:0]
		}

		f.footerLines = append(f.footerLines[:0], finalLines...)
		f.drawActiveLocked()

		if f.drawnLines > 0 {
			_, _ = io.WriteString(f.out, "\r\n")
		}
	}

	_, _ = io.WriteString(f.out, ResetAttrs+ShowCursor)
	f.drawnLines = 0
	f.active = false
	f.restored = true
}

// Restore performs an idempotent best-effort restoration of terminal attributes
// and cursor visibility (safe to call from defer and signal handlers).
func (f *FooterRegion) Restore() {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.restored {
		return
	}
	if f.active {
		if f.drawnLines > 0 && !f.renderDisabled {
			_, _ = io.WriteString(f.out, "\r\n")
		}
		_, _ = io.WriteString(f.out, ResetAttrs+ShowCursor)
	}
	f.drawnLines = 0
	f.active = false
	f.restored = true
}

func (f *FooterRegion) appendPendingLocked(b []byte) {
	// If the incoming fragment contains a carriage return, emulate single-line
	// overwrite so progress bars do not accumulate unbounded bytes.
	if idx := bytes.LastIndexByte(b, '\r'); idx >= 0 {
		f.pending = append(f.pending[:0], b[idx+1:]...)
		return
	}
	f.pending = append(f.pending, b...)
}

func (f *FooterRegion) clearActiveLocked() {
	if f.drawnLines <= 0 {
		return
	}
	var buf bytes.Buffer
	buf.WriteByte('\r')
	if f.drawnLines > 1 {
		fmt.Fprintf(&buf, "\x1b[%dA", f.drawnLines-1)
	}
	buf.WriteString(ClearToEOS)
	if _, err := f.out.Write(buf.Bytes()); err != nil {
		f.renderDisabled = true
	}
	f.drawnLines = 0
}

func (f *FooterRegion) drawActiveLocked() {
	if f.renderDisabled {
		return
	}
	hasPending := len(f.pending) > 0
	hasFooter := len(f.footerLines) > 0
	if !hasPending && !hasFooter {
		return
	}

	var buf bytes.Buffer
	linesDrawn := 0

	if hasPending {
		buf.WriteString(truncateANSIWidth(string(f.pending), f.width))
		buf.WriteString(ResetAttrs)
		linesDrawn++
		if hasFooter {
			buf.WriteString("\r\n")
		}
	}

	if hasFooter {
		// Blank separator line between child logs and the animation footer.
		buf.WriteString("\r\n")
		linesDrawn++
		for i, line := range f.footerLines {
			if i > 0 {
				buf.WriteString("\r\n")
			}
			buf.WriteString(line)
			linesDrawn++
		}
	}

	if _, err := f.out.Write(buf.Bytes()); err != nil {
		f.renderDisabled = true
		f.drawnLines = 0
		return
	}
	f.drawnLines = linesDrawn
}

// truncateANSIWidth trims a string containing ANSI CSI sequences so its visible
// display width never exceeds maxWidth cells.
func truncateANSIWidth(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return s
	}

	var out bytes.Buffer
	visWidth := 0
	i := 0
	for i < len(s) {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			// Copy CSI sequence verbatim without counting visible width.
			j := i + 2
			for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
				j++
			}
			if j < len(s) {
				j++
			}
			out.WriteString(s[i:j])
			i = j
			continue
		}

		// Decode next UTF-8 rune.
		r, size := utf8.DecodeRuneInString(s[i:])
		if size == 0 {
			break
		}
		if r == '\r' || r == '\n' {
			i += size
			continue
		}
		if r == '\t' {
			r = ' '
		}
		rw := runewidth.RuneWidth(r)
		if visWidth+rw > maxWidth {
			break
		}
		out.WriteRune(r)
		visWidth += rw
		i += size
	}
	return out.String()
}
