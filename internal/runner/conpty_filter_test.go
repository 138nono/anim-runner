package runner

import (
	"strings"
	"testing"
)

func TestConPTYOutputFilter_StripsInitAndPreservesSGR(t *testing.T) {
	f := newConPTYOutputFilter(20, nil)

	// Typical ConPTY startup frame: hide cursor, clear screen, home, title, SGR text, show cursor.
	raw := "\x1b[?25l\x1b[2J\x1b[m\x1b[H\x1b]0;C:\\Windows\\System32\\cmd.exe\x07\x1b[32mPASS\x1b[0m ok\r\n\x1b[?25h"
	got := string(f.Filter([]byte(raw)))

	want := "\x1b[m\x1b[32mPASS\x1b[0m ok\r\n"
	if got != want {
		t.Errorf("Filter() = %q, want %q", got, want)
	}
}

func TestConPTYOutputFilter_DropsPrivateModeMSequences(t *testing.T) {
	f := newConPTYOutputFilter(20, nil)

	// Private CSI ending in 'm' (XTMODKEYS >4;2m, XTQMODKEYS ?4m) must be stripped,
	// while valid SGR (including colon subparameters 4:3m) must be preserved.
	raw := "\x1b[>4;2m\x1b[?4m\x1b[4:3mhello\x1b[0m\r\n"
	got := string(f.Filter([]byte(raw)))

	want := "\x1b[4:3mhello\x1b[0m\r\n"
	if got != want {
		t.Errorf("Filter() = %q, want %q", got, want)
	}
}

func TestConPTYOutputFilter_HandlesCursorPositioningAndSpaceCompression(t *testing.T) {
	f := newConPTYOutputFilter(20, nil)

	// ConPTY startup home + line 1 with ESC[4C space run + move to row 2 col 1 + progress overwrite on row 2 col 1.
	seq := "\x1b[1;1Hline1\x1b[4Cend\x1b[2;1Hprogress 10%\x1b[2;1Hprogress 100%\r\n"
	got := string(f.Filter([]byte(seq)))

	want := "line1    end\r\nprogress 10%\rprogress 100%\r\n"
	if got != want {
		t.Errorf("Filter() = %q, want %q", got, want)
	}
}

func TestConPTYOutputFilter_ClampsLastRowAfterScrolling(t *testing.T) {
	f := newConPTYOutputFilter(5, nil)

	// Emit 20 lines in a 5-row viewport so ConPTY has scrolled well past row 5.
	var input strings.Builder
	for i := 0; i < 20; i++ {
		input.WriteString("log line\r\n")
	}
	input.WriteString("progress 10%\x1b[5;1Hprogress 100%")

	got := string(f.Filter([]byte(input.String())))
	if !strings.HasSuffix(got, "progress 10%\rprogress 100%") {
		t.Errorf("bottom-row overwrite after scrolling should emit \\r, got tail %q", got[max(0, len(got)-40):])
	}
}

func TestConPTYOutputFilter_TracksWideRunesTabsAndBackspaces(t *testing.T) {
	f := newConPTYOutputFilter(20, nil)

	// "日本語" occupies 6 cells (curCol becomes 7). Moving to col 9 should insert 2 spaces (not 5).
	part1 := []byte("日本\xe8\xaa")
	part2 := []byte("\x9e\x1b[1;9Hok")
	got := string(f.Filter(part1)) + string(f.Filter(part2))
	want := "日本語  ok"
	if got != want {
		t.Errorf("wide rune CUP alignment = %q, want %q", got, want)
	}

	// Tab advances to next 8-col stop (curCol=9 after "\t"); ESC[1;11H inserts 2 spaces.
	f2 := newConPTYOutputFilter(20, nil)
	got2 := string(f2.Filter([]byte("\t\x1b[1;11Hx")))
	if got2 != "\t  x" {
		t.Errorf("tab CUP alignment = %q, want %q", got2, "\t  x")
	}

	// Backspace decrements curCol (4->3 after "abc\b"); ESC[1;5H inserts 2 spaces.
	f3 := newConPTYOutputFilter(20, nil)
	got3 := string(f3.Filter([]byte("abc\b\x1b[1;5Hx")))
	if got3 != "abc\b  x" {
		t.Errorf("backspace CUP alignment = %q, want %q", got3, "abc\b  x")
	}

	// Repeated backspaces clamp curCol at 1 (never below column 1).
	f4 := newConPTYOutputFilter(20, nil)
	got4 := string(f4.Filter([]byte("a\b\b\b\x1b[1;3Hy")))
	if got4 != "a\b\b\b  y" {
		t.Errorf("clamped backspace CUP alignment = %q, want %q", got4, "a\b\b\b  y")
	}
}

func TestConPTYOutputFilter_DropsDCSAPCStringsAndRepeatedESC(t *testing.T) {
	f := newConPTYOutputFilter(20, nil)

	raw := "A\x1bPq#0;2;0;0;0\x1b\\B\x1b_Gi=1;AAAA\x1b\x1b\\C\x1b\x1b[31mred\x1b[0m"
	got := string(f.Filter([]byte(raw)))
	want := "ABC\x1b[31mred\x1b[0m"
	if got != want {
		t.Errorf("Filter(DCS/APC/ESC ESC) = %q, want %q", got, want)
	}
}

func TestConPTYOutputFilter_HandlesSplitEscapeSequencesAcrossChunks(t *testing.T) {
	dsrCalls := 0
	f := newConPTYOutputFilter(20, func() { dsrCalls++ })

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
	f := newConPTYOutputFilter(20, nil)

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
	f := newConPTYOutputFilter(20, nil)
	got := string(f.Filter([]byte("done\x1b[38;2;1")))
	if got != "done" {
		t.Errorf("Filter() = %q, want %q", got, "done")
	}
	if flushed := f.Flush(); len(flushed) != 0 {
		t.Errorf("Flush() = %q, want empty", string(flushed))
	}
}
