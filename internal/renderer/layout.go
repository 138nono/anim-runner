package renderer

import (
	"fmt"
	"strings"

	"github.com/138nono/anim-runner/internal/state"
	"github.com/mattn/go-runewidth"
)

const (
	leftMargin = "  "
	statusGap  = "  "
)

// ComposeLines combines a pre-baked frame with a single-line status message for
// live updates, clamping output width to termWidth so lines never wrap.
func ComposeLines(frame PrebakedFrame, status string, termWidth int) []string {
	return composeLines(frame, status, termWidth, false)
}

// ComposeFinalLines combines a pre-baked final frame with a status message for
// permanent post-completion display in terminal scrollback.
func ComposeFinalLines(frame PrebakedFrame, status string, termWidth int) []string {
	return composeLines(frame, status, termWidth, true)
}

func composeLines(frame PrebakedFrame, status string, termWidth int, final bool) []string {
	status = state.SanitizeStatusText(status)
	switch frame.Mode {
	case ModeKitty:
		return composeKittyLines(frame, status, termWidth, final)
	case ModeSixel:
		return composeSixelLines(frame, status, termWidth)
	default:
		return composeHalfBlockLines(frame, status, termWidth)
	}
}

func composeHalfBlockLines(frame PrebakedFrame, status string, termWidth int) []string {
	if len(frame.Lines) == 0 {
		if status == "" {
			return nil
		}
		return []string{truncateWidth(status, termWidth)}
	}

	graphicBlockWidth := len(leftMargin) + frame.Width
	if termWidth > 0 && graphicBlockWidth > termWidth {
		return []string{truncateWidth(status, termWidth)}
	}

	statusRow := len(frame.Lines) / 2
	out := make([]string, len(frame.Lines))

	for i, gLine := range frame.Lines {
		var sb strings.Builder
		sb.WriteString(leftMargin)
		sb.WriteString(gLine)

		if statusText := formatSideStatus(status, graphicBlockWidth, termWidth); i == statusRow && statusText != "" {
			sb.WriteString(statusGap)
			sb.WriteString(statusText)
		}

		out[i] = sb.String()
	}

	return out
}

// composeKittyLines pre-allocates `rows-1` blank lines first (ensuring the
// viewport has scrolled down to fit all `rows` lines before `C=1` placement),
// then moves up to the top of the footer in `out[rows-1]`, emits the Kitty APC,
// writes side status text, and returns the cursor to row `rows-1`.
func composeKittyLines(frame PrebakedFrame, status string, termWidth int, final bool) []string {
	rows := max(1, frame.Rows)
	escape := frame.Escape
	if final && frame.FinalEscape != "" {
		escape = frame.FinalEscape
	}
	if escape == "" {
		if status == "" {
			return []string{KittyCleanupSeq}
		}
		return []string{KittyCleanupSeq + truncateWidth(status, termWidth)}
	}

	graphicBlockWidth := len(leftMargin) + frame.Width
	if termWidth > 0 && graphicBlockWidth > termWidth {
		return []string{KittyCleanupSeq + truncateWidth(status, termWidth)}
	}

	statusRow := rows / 2
	statusText := formatSideStatus(status, graphicBlockWidth, termWidth)

	out := make([]string, rows)
	var sb strings.Builder
	if rows > 1 {
		fmt.Fprintf(&sb, "\x1b[%dA\r", rows-1)
	} else {
		sb.WriteByte('\r')
	}
	sb.WriteString(leftMargin)
	sb.WriteString(escape)

	curRow := 0
	if statusText != "" {
		if statusRow > 0 {
			fmt.Fprintf(&sb, "\x1b[%dB", statusRow)
			curRow = statusRow
		}
		statusCol := graphicBlockWidth + len(statusGap) + 1
		fmt.Fprintf(&sb, "\x1b[%dG%s%s", statusCol, statusText, ansiReset)
	}

	if rem := (rows - 1) - curRow; rem > 0 {
		fmt.Fprintf(&sb, "\x1b[%dB", rem)
	}

	out[rows-1] = sb.String()
	return out
}

// composeSixelLines returns a `rows`-element slice where the first `rows-1` empty
// entries pre-allocate viewport lines (triggering any needed terminal scroll up
// front), and the final entry uses DECSC/DECRC (`\x1b7` / `\x1b8`) to paint the
// Sixel image at the top of the pre-allocated region, print the side status, and
// leave the cursor on the exact bottom row (`rows - 1`).
func composeSixelLines(frame PrebakedFrame, status string, termWidth int) []string {
	rows := max(1, frame.Rows)
	if frame.Escape == "" {
		if status == "" {
			return nil
		}
		return []string{truncateWidth(status, termWidth)}
	}

	graphicBlockWidth := len(leftMargin) + frame.Width
	if termWidth > 0 && graphicBlockWidth > termWidth {
		return []string{truncateWidth(status, termWidth)}
	}

	statusRow := rows / 2
	statusText := formatSideStatus(status, graphicBlockWidth, termWidth)

	out := make([]string, rows)
	var sb strings.Builder
	if rows > 1 {
		fmt.Fprintf(&sb, "\x1b[%dA\r", rows-1)
	} else {
		sb.WriteByte('\r')
	}
	// Save cursor at top-left of footer region, emit Sixel, then restore cursor
	// so terminal-specific Sixel cursor movement differences cannot skew row math.
	sb.WriteString("\x1b7")
	sb.WriteString(leftMargin)
	sb.WriteString(frame.Escape)
	sb.WriteString("\x1b8")

	curRow := 0
	if statusText != "" {
		if statusRow > 0 {
			fmt.Fprintf(&sb, "\x1b[%dB", statusRow)
			curRow = statusRow
		}
		statusCol := graphicBlockWidth + len(statusGap) + 1
		fmt.Fprintf(&sb, "\x1b[%dG%s%s", statusCol, statusText, ansiReset)
	}

	if rem := (rows - 1) - curRow; rem > 0 {
		fmt.Fprintf(&sb, "\x1b[%dB", rem)
	}

	out[rows-1] = sb.String()
	return out
}

func formatSideStatus(status string, graphicBlockWidth, termWidth int) string {
	if status == "" {
		return ""
	}
	if termWidth <= 0 {
		return status
	}
	avail := termWidth - graphicBlockWidth - len(statusGap)
	if avail < 4 {
		return ""
	}
	return truncateWidth(status, avail)
}

func truncateWidth(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return s
	}
	if runewidth.StringWidth(s) <= maxWidth {
		return s
	}
	if maxWidth <= 3 {
		return runewidth.Truncate(s, maxWidth, "")
	}
	return runewidth.Truncate(s, maxWidth, "...")
}
