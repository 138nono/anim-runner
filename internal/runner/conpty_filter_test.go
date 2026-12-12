package runner

import (
	"strings"
	"testing"
)

func TestConPTYOutputFilter_StripsInitAndPreservesSGR(t *testing.T) {
	f := newConPTYOutputFilter(nil)

	// Typical ConPTY startup frame: hide cursor, clear screen, home, title, SGR text, show cursor.
	raw := "\x1b[?25l\x1b[2J\x1b[m\x1b[H\x1b]0;C:\\Windows\\System32\\cmd.exe\x07\x1b[32mPASS\x1b[0m ok\r\n\x1b[?25h"
	got := string(f.Filter([]byte(raw)))

	want := "\x1b[m\x1b[32mPASS\x1b[0m ok\r\n"
	if got != want {
		t.Errorf("Filter() = %q, want %q", got, want)
	}
}

func TestConPTYOutputFilter_HandlesCursorPositioningAndSpaceCompression(t *testing.T) {
	f := newConPTYOutputFilter(nil)

	// ConPTY startup home + line 1 with ESC[4C space run + move to row 2 col 1 + progress overwrite on row 2 col 1.
	seq := "\x1b[1;1Hline1\x1b[4Cend\x1b[2;1Hprogress 10%\x1b[2;1Hprogress 100%\r\n"
	got := string(f.Filter([]byte(seq)))

	want := "line1    end\r\nprogress 10%\rprogress 100%\r\n"
	if got != want {
		t.Errorf("Filter() = %q, want %q", got, want)
	}
}

func TestConPTYOutputFilter_HandlesSplitEscapeSequencesAcrossChunks(t *testing.T) {
	dsrCalls := 0
	f := newConPTYOutputFilter(func() { dsrCalls++ })

	chunks := []string{
		"hello ",
		"\x1b",
		"[38;2;255;",
		"128;0morange\x1b[0m",
		"\x1b[6",
		"n\x1b]8;;https://example.com\x1b",
		"\\link\x1b]8;;\x07",
		"\x1b]0;Window Title\x1b",
		"\\!\r\n",
	}

	var sb strings.Builder
	for _, c := range chunks {
		sb.Write(f.Filter([]byte(c)))
	}
	sb.Write(f.Flush())

	want := "hello \x1b[38;2;255;128;0morange\x1b[0m\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x07!\r\n"
	if got := sb.String(); got != want {
		t.Errorf("split Filter() = %q, want %q", got, want)
	}
	if dsrCalls != 1 {
		t.Errorf("DSR callback count = %d, want 1", dsrCalls)
	}
}

func TestConPTYOutputFilter_PreventsUpwardCursorHistoryCorruption(t *testing.T) {
	f := newConPTYOutputFilter(nil)

	// Output two lines, then ConPTY jumps back to row 1 col 1 to repaint.
	raw := "line1\r\nline2\x1b[1;1Hrepainted"
	got := string(f.Filter([]byte(raw)))

	if strings.Contains(got, "\x1b[1;1H") {
		t.Errorf("upward CUP must not leak: %q", got)
	}
	want := "line1\r\nline2\r\nrepainted"
	if got != want {
		t.Errorf("Filter() = %q, want %q", got, want)
	}
}

func TestConPTYOutputFilter_DropsTrailingIncompleteSequenceOnFlush(t *testing.T) {
	f := newConPTYOutputFilter(nil)
	got := string(f.Filter([]byte("done\x1b[38;2;1")))
	if got != "done" {
		t.Errorf("Filter() = %q, want %q", got, "done")
	}
	if flushed := f.Flush(); len(flushed) != 0 {
		t.Errorf("Flush() = %q, want empty", string(flushed))
	}
}
