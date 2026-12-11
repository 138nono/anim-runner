package terminal

import (
	"bytes"
	"fmt"
	"io"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
)

const (
	// defaultRedrawInterval throttles redundant footer redraws during burst output.
	defaultRedrawInterval = 50 * time.Millisecond
	// maxPendingBytes caps an unterminated line buffer to avoid unbounded O(n^2) redraws.
	maxPendingBytes = 16 * 1024
)

// FooterRegion manages real-time log output scrolling above a bottom-anchored
// animation footer while preserving terminal scrollback history.
type FooterRegion struct {
	mu                sync.Mutex
	out               io.Writer
	width             int
	active            bool
	suspended         bool
	restored          bool
	renderDisabled    bool
	drawnLines        int
	footerLines       []string
	pending           []byte
	cleanupSeq        string
	lastDraw          time.Time
	minRedrawInterval time.Duration
}

// NewFooterRegion creates a new thread-safe FooterRegion writing to out.
func NewFooterRegion(out io.Writer, width int) *FooterRegion {
	if width <= 0 {
		width = DefaultWidth
	}
	return &FooterRegion{
		out:               out,
		width:             width,
		minRedrawInterval: defaultRedrawInterval,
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

// Suspend clears the active footer, restores ANSI attributes and cursor
// visibility, and pauses footer drawing until Resume is called (e.g. on SIGTSTP).
func (f *FooterRegion) Suspend() {
	f.mu.Lock()
	defer f.mu.Unlock()

	if !f.active || f.restored || f.suspended {
		return
	}
	f.suspended = true
	var buf bytes.Buffer
	if !f.renderDisabled {
		f.appendClearLocked(&buf, true)
	}
	buf.WriteString(ResetAttrs + ShowCursor)
	_, _ = f.out.Write(buf.Bytes())
	f.drawnLines = 0
}

// Resume re-hides the cursor and redraws the footer cleanly after SIGCONT.
func (f *FooterRegion) Resume() {
	f.mu.Lock()
	defer f.mu.Unlock()

	if !f.active || f.restored || f.renderDisabled {
		return
	}
	f.suspended = false
	var buf bytes.Buffer
	buf.WriteString(HideCursor)
	f.drawnLines = 0
	linesDrawn := f.appendDrawLocked(&buf)
	if _, err := f.out.Write(buf.Bytes()); err != nil {
		f.renderDisabled = true
		f.drawnLines = 0
		return
	}
	f.drawnLines = linesDrawn
	f.lastDraw = time.Now()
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

// SetCleanupSequence registers an optional terminal escape sequence (e.g. Kitty
// temporary image deletion) to emit when clearing temporary live graphics on
// output bursts, Finish(), or Restore().
func (f *FooterRegion) SetCleanupSequence(seq string) {
	f.mu.Lock()
	f.cleanupSeq = seq
	f.mu.Unlock()
}

// WriteNotification writes a terminal notification escape sequence (such as BEL
// or OSC 9/99) atomically while serialized against footer and log output writes.
func (f *FooterRegion) WriteNotification(seq string) {
	if seq == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.renderDisabled {
		return
	}
	_, _ = io.WriteString(f.out, seq)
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
		// Emit cleanupSeq alongside ClearToEOS so live graphics placements
		// (e.g. Kitty i=19991) do not linger over child logs during bursts.
		f.clearActiveLocked(true)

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
			if err := f.appendPendingLocked(chunk[lastNL+1:]); err != nil {
				return err
			}
		}
		f.maybeDrawActiveLocked()
		return nil
	}

	f.clearActiveLocked(true)
	if err := f.appendPendingLocked(chunk); err != nil {
		return err
	}
	f.maybeDrawActiveLocked()
	return nil
}

// RenderFooter updates the bottom-anchored animation lines in a single atomic
// Write call to minimize flicker on large Sixel / TrueColor frames.
func (f *FooterRegion) RenderFooter(lines []string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.footerLines = append(f.footerLines[:0], lines...)
	if f.renderDisabled || !f.active || f.suspended {
		return
	}

	var buf bytes.Buffer
	// Do not emit cleanupSeq here so Kitty live placements replace in-place cleanly.
	f.appendClearLocked(&buf, false)
	linesDrawn := f.appendDrawLocked(&buf)
	if buf.Len() == 0 {
		f.drawnLines = 0
		return
	}
	if _, err := f.out.Write(buf.Bytes()); err != nil {
		f.renderDisabled = true
		f.drawnLines = 0
		return
	}
	f.drawnLines = linesDrawn
	f.lastDraw = time.Now()
}

// Finish flushes any remaining partial child output, clears temporary graphics,
// renders the final static frame so it remains visible in scrollback history,
// and restores cursor state.
func (f *FooterRegion) Finish(finalLines []string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.restored {
		return
	}

	if !f.renderDisabled {
		// Always emit cleanupSeq before rendering finalLines so temporary live
		// placements are deleted even when finalLines falls back to text-only.
		f.clearActiveLocked(true)

		if len(f.pending) > 0 {
			_, _ = f.out.Write(f.pending)
			if !bytes.HasSuffix(f.pending, []byte("\n")) {
				_, _ = io.WriteString(f.out, "\r\n")
			}
			f.pending = f.pending[:0]
		}

		f.footerLines = append(f.footerLines[:0], finalLines...)

		var buf bytes.Buffer
		linesDrawn := f.appendDrawLocked(&buf)
		if linesDrawn > 0 {
			buf.WriteString("\r\n")
		}
		buf.WriteString(ResetAttrs + ShowCursor)
		_, _ = f.out.Write(buf.Bytes())
	} else {
		_, _ = io.WriteString(f.out, ResetAttrs+ShowCursor)
	}

	f.drawnLines = 0
	f.active = false
	f.suspended = false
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
		var buf bytes.Buffer
		if !f.renderDisabled {
			f.appendClearLocked(&buf, true)
		}
		buf.WriteString(ResetAttrs + ShowCursor)
		_, _ = f.out.Write(buf.Bytes())
	}
	f.drawnLines = 0
	f.active = false
	f.suspended = false
	f.restored = true
}

func (f *FooterRegion) appendPendingLocked(b []byte) error {
	// If the incoming fragment contains a carriage return, emulate single-line
	// overwrite so progress bars do not accumulate unbounded bytes.
	if idx := bytes.LastIndexByte(b, '\r'); idx >= 0 {
		f.pending = append(f.pending[:0], b[idx+1:]...)
	} else {
		f.pending = append(f.pending, b...)
	}

	// Guard against giant lines without newlines causing O(n^2) redraw copies.
	if len(f.pending) > maxPendingBytes {
		if _, err := f.out.Write(f.pending); err != nil {
			f.renderDisabled = true
			return err
		}
		f.pending = f.pending[:0]
	}
	return nil
}

func (f *FooterRegion) maybeDrawActiveLocked() {
	if f.suspended {
		return
	}
	if f.minRedrawInterval > 0 && !f.lastDraw.IsZero() && time.Since(f.lastDraw) < f.minRedrawInterval {
		return
	}
	f.drawActiveLocked()
}

func (f *FooterRegion) clearActiveLocked(includeCleanup bool) {
	var buf bytes.Buffer
	f.appendClearLocked(&buf, includeCleanup)
	if buf.Len() == 0 {
		return
	}
	if _, err := f.out.Write(buf.Bytes()); err != nil {
		f.renderDisabled = true
	}
}

func (f *FooterRegion) appendClearLocked(buf *bytes.Buffer, includeCleanup bool) {
	if f.drawnLines > 0 {
		buf.WriteByte('\r')
		if f.drawnLines > 1 {
			fmt.Fprintf(buf, "\x1b[%dA", f.drawnLines-1)
		}
		buf.WriteString(ClearToEOS)
		f.drawnLines = 0
	}
	if includeCleanup && f.cleanupSeq != "" {
		buf.WriteString(f.cleanupSeq)
	}
}

func (f *FooterRegion) drawActiveLocked() {
	if f.renderDisabled {
		return
	}
	var buf bytes.Buffer
	linesDrawn := f.appendDrawLocked(&buf)
	if linesDrawn == 0 {
		return
	}
	if _, err := f.out.Write(buf.Bytes()); err != nil {
		f.renderDisabled = true
		f.drawnLines = 0
		return
	}
	f.drawnLines = linesDrawn
	f.lastDraw = time.Now()
}

func (f *FooterRegion) appendDrawLocked(buf *bytes.Buffer) int {
	hasPending := len(f.pending) > 0
	hasFooter := len(f.footerLines) > 0
	if !hasPending && !hasFooter {
		return 0
	}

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

	return linesDrawn
}

// truncateANSIWidth trims a pending partial line so its visible display width
// never exceeds maxWidth cells. Safe SGR color CSI sequences ('m') and
// terminated OSC sequences (e.g. OSC 8 hyperlinks) are preserved without
// counting toward visible width, while cursor-movement/erase CSI sequences are
// stripped from the live preview so they cannot corrupt footer row tracking.
func truncateANSIWidth(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return s
	}

	var out bytes.Buffer
	visWidth := 0
	i := 0
	for i < len(s) {
		if s[i] == 0x1b && i+1 < len(s) {
			switch s[i+1] {
			case '[':
				// CSI sequence: ESC [ <params> <final byte 0x40..0x7E>
				j := i + 2
				for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
					j++
				}
				if j >= len(s) {
					// Unterminated CSI at end of chunk: drop safely.
					i = len(s)
					continue
				}
				finalByte := s[j]
				j++
				// Preserve SGR color/style attributes only; strip cursor moves/erases.
				if finalByte == 'm' {
					out.WriteString(s[i:j])
				}
				i = j
				continue

			case ']':
				// OSC sequence: ESC ] ... (BEL | ESC \)
				j := i + 2
				terminated := false
				for j < len(s) {
					if s[j] == 0x07 {
						j++
						terminated = true
						break
					}
					if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
						j += 2
						terminated = true
						break
					}
					j++
				}
				if terminated {
					out.WriteString(s[i:j])
				}
				i = j
				continue
			}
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
