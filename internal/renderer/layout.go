package renderer

import (
	"strings"

	"github.com/mattn/go-runewidth"
)

const (
	leftMargin = "  "
	statusGap  = "  "
)

// ComposeLines combines a pre-baked graphic frame with a single-line status message,
// clamping output width to termWidth so terminal lines never wrap unexpectedly.
func ComposeLines(frame PrebakedFrame, status string, termWidth int) []string {
	if len(frame.Lines) == 0 {
		if status == "" {
			return nil
		}
		return []string{truncateWidth(status, termWidth)}
	}

	// If the terminal is too narrow to hold the graphic safely, show status only.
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

		if i == statusRow && status != "" {
			if termWidth <= 0 {
				sb.WriteString(statusGap)
				sb.WriteString(status)
			} else {
				avail := termWidth - graphicBlockWidth - len(statusGap)
				if avail >= 4 {
					sb.WriteString(statusGap)
					sb.WriteString(truncateWidth(status, avail))
				}
			}
		}

		out[i] = sb.String()
	}

	return out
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
