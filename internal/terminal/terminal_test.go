package terminal

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestShouldBypassEnv(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want bool
	}{
		{name: "clean interactive", env: map[string]string{"TERM": "xterm-256color"}, want: false},
		{name: "CI true", env: map[string]string{"CI": "true"}, want: true},
		{name: "CI false", env: map[string]string{"CI": "false"}, want: false},
		{name: "dumb terminal", env: map[string]string{"TERM": "dumb"}, want: true},
		{name: "explicit disable", env: map[string]string{"ANIM_RUNNER_DISABLE": "1"}, want: true},
		{name: "explicit disable zero", env: map[string]string{"ANIM_RUNNER_DISABLE": "0"}, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			lookup := func(k string) (string, bool) {
				v, ok := tc.env[k]
				return v, ok
			}
			if got := ShouldBypassEnv(lookup); got != tc.want {
				t.Errorf("ShouldBypassEnv() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBypassEnvReasons(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want []string
	}{
		{
			name: "no bypass vars",
			env:  map[string]string{"TERM": "xterm-256color", "CI": "false", "ANIM_RUNNER_DISABLE": "0"},
			want: nil,
		},
		{
			name: "CI zero ignored",
			env:  map[string]string{"CI": "0"},
			want: nil,
		},
		{
			name: "dumb terminal only",
			env:  map[string]string{"TERM": "DUMB"},
			want: []string{`TERM="dumb"`},
		},
		{
			name: "all bypass vars preserve deterministic order",
			env: map[string]string{
				"TERM":                "dumb",
				"CI":                  "true",
				"ANIM_RUNNER_DISABLE": "1",
			},
			want: []string{"ANIM_RUNNER_DISABLE is set", "CI is set", `TERM="dumb"`},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			lookup := func(k string) (string, bool) {
				v, ok := tc.env[k]
				return v, ok
			}
			got := BypassEnvReasons(lookup)
			if !slices.Equal(got, tc.want) {
				t.Errorf("BypassEnvReasons() = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestFooterRegion_LifecycleAndRestore(t *testing.T) {
	var buf bytes.Buffer
	fr := NewFooterRegion(&buf, 80)

	if err := fr.Start(); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	fr.RenderFooter([]string{"  FRAME1  Running"})
	if err := fr.WriteOutput([]byte("line 1\n")); err != nil {
		t.Fatalf("WriteOutput() error = %v", err)
	}
	if err := fr.WriteOutput([]byte("partial")); err != nil {
		t.Fatalf("WriteOutput(partial) error = %v", err)
	}
	fr.Finish([]string{"  FINAL   Success"})
	// Second Restore call must be idempotent.
	fr.Restore()

	out := buf.String()
	if !strings.HasPrefix(out, HideCursor) {
		t.Errorf("output must start with HideCursor")
	}
	if !strings.Contains(out, "line 1\n") {
		t.Errorf("output missing flushed log line")
	}
	if !strings.Contains(out, "partial\r\n") {
		t.Errorf("output missing flushed partial line on Finish")
	}
	if !strings.Contains(out, "  FINAL   Success") {
		t.Errorf("output missing final frame")
	}
	if !strings.HasSuffix(out, ResetAttrs+ShowCursor) {
		t.Errorf("output must end with ResetAttrs+ShowCursor, got %q", out[len(out)-16:])
	}
	if strings.Count(out, ShowCursor) != 1 {
		t.Errorf("ShowCursor count = %d, want 1 (idempotent restore)", strings.Count(out, ShowCursor))
	}
}

func TestFooterRegion_ConcurrentAccessNoRace(t *testing.T) {
	var buf bytes.Buffer
	fr := NewFooterRegion(&buf, 60)
	_ = fr.Start()

	var wg sync.WaitGroup
	wg.Add(3)

	go func() {
		defer wg.Done()
		for i := 0; i < 30; i++ {
			_ = fr.WriteOutput([]byte("stdout log line\n"))
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 30; i++ {
			fr.RenderFooter([]string{"  LINE1", "  LINE2"})
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			fr.SetWidth(40 + i)
		}
	}()

	wg.Wait()
	fr.Restore()
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func TestFooterRegion_WriteFailureDisablesRendererGracefully(t *testing.T) {
	fr := NewFooterRegion(failingWriter{}, 80)
	if err := fr.Start(); err == nil {
		t.Fatal("Start() on failingWriter = nil, want error")
	}
	// Subsequent RenderFooter / Restore must not panic.
	fr.RenderFooter([]string{"frame"})
	fr.Restore()
}

func TestTruncateANSIWidth(t *testing.T) {
	s := "\x1b[32mhello world\x1b[0m"
	got := truncateANSIWidth(s, 5)
	if !strings.Contains(got, "\x1b[32mhello") || strings.Contains(got, "world") {
		t.Errorf("truncateANSIWidth(%q, 5) = %q", s, got)
	}

	// Non-SGR CSI cursor movement and erase must be stripped from pending preview.
	withCursor := "\x1b[2A\x1b[2K\x1b[31mstep\x1b[0m"
	cleaned := truncateANSIWidth(withCursor, 20)
	if strings.Contains(cleaned, "\x1b[2A") || strings.Contains(cleaned, "\x1b[2K") {
		t.Errorf("cursor CSI was not stripped: %q", cleaned)
	}
	if !strings.Contains(cleaned, "\x1b[31mstep\x1b[0m") {
		t.Errorf("SGR color was lost: %q", cleaned)
	}

	// OSC 8 hyperlink sequences must not be counted as visible width.
	withOSC := "\x1b]8;;https://example.com\x07click\x1b]8;;\x07!"
	oscGot := truncateANSIWidth(withOSC, 5)
	if !strings.Contains(oscGot, "\x1b]8;;https://example.com\x07click") || strings.Contains(oscGot, "!") {
		t.Errorf("OSC 8 handling unexpected: %q", oscGot)
	}
}

func TestFooterRegion_PendingCapAndResume(t *testing.T) {
	var buf bytes.Buffer
	fr := NewFooterRegion(&buf, 80)
	_ = fr.Start()
	fr.RenderFooter([]string{"  FRAME"})

	huge := bytes.Repeat([]byte("x"), maxPendingBytes+128)
	if err := fr.WriteOutput(huge); err != nil {
		t.Fatalf("WriteOutput(huge) error = %v", err)
	}
	if len(fr.pending) != 0 {
		t.Errorf("expected oversized pending line to flush, len=%d", len(fr.pending))
	}

	beforeResume := buf.Len()
	fr.Resume()
	resumed := buf.String()[beforeResume:]
	if !strings.Contains(resumed, HideCursor) || !strings.Contains(resumed, "  FRAME") {
		t.Errorf("Resume() did not re-hide cursor and redraw footer: %q", resumed)
	}
	fr.Restore()
}

func TestMaxAnimationRows(t *testing.T) {
	if got := MaxAnimationRows(8, 6); got != 4 {
		t.Errorf("MaxAnimationRows(8, 6) = %d, want 4", got)
	}
	if got := MaxAnimationRows(3, 6); got != 2 {
		t.Errorf("MaxAnimationRows(3, 6) = %d, want 2", got)
	}
	if got := MaxAnimationRows(0, 6); got != 6 {
		t.Errorf("MaxAnimationRows(0, 6) = %d, want fallback 6", got)
	}
}

type countingWriter struct {
	buf    bytes.Buffer
	writes int
}

func (c *countingWriter) Write(p []byte) (int, error) {
	c.writes++
	return c.buf.Write(p)
}

func TestFooterRegion_SingleWriteRenderAndCleanupSequence(t *testing.T) {
	const cleanup = "\x1b_Ga=d,d=I,i=19991,q=2\x1b\\"

	cw := &countingWriter{}
	fr := NewFooterRegion(cw, 80)
	fr.SetCleanupSequence(cleanup)
	_ = fr.Start()
	fr.RenderFooter([]string{"  F1"})

	// Subsequent RenderFooter must clear + redraw in a single Write call without emitting cleanup.
	beforeWrites := cw.writes
	beforeLen := cw.buf.Len()
	fr.RenderFooter([]string{"  F2"})
	if cw.writes-beforeWrites != 1 {
		t.Errorf("RenderFooter performed %d Writes, want 1 (atomic clear+draw)", cw.writes-beforeWrites)
	}
	if strings.Contains(cw.buf.String()[beforeLen:], cleanup) {
		t.Errorf("RenderFooter should not emit cleanupSeq during live in-place replacement")
	}

	// WriteOutput clearing active footer must emit cleanupSeq so burst logs have no stale image.
	beforeLen = cw.buf.Len()
	_ = fr.WriteOutput([]byte("burst log\n"))
	if !strings.Contains(cw.buf.String()[beforeLen:], cleanup) {
		t.Errorf("WriteOutput did not emit cleanupSeq when clearing active footer")
	}

	// Finish with text-only fallback must still emit cleanupSeq.
	beforeLen = cw.buf.Len()
	fr.Finish([]string{"Success (narrow)"})
	if !strings.Contains(cw.buf.String()[beforeLen:], cleanup) {
		t.Errorf("Finish did not emit cleanupSeq")
	}

	// Restore on interrupted footer must emit cleanupSeq + cursor restore.
	var rbuf bytes.Buffer
	fr2 := NewFooterRegion(&rbuf, 80)
	fr2.SetCleanupSequence(cleanup)
	_ = fr2.Start()
	fr2.RenderFooter([]string{"  LIVE"})
	beforeLen = rbuf.Len()
	fr2.Restore()
	restored := rbuf.String()[beforeLen:]
	if !strings.Contains(restored, cleanup) || !strings.Contains(restored, ShowCursor) {
		t.Errorf("Restore did not emit cleanupSeq and ShowCursor: %q", restored)
	}
}

func TestFooterRegion_SuspendAndResume(t *testing.T) {
	const cleanup = "\x1b_Ga=d,d=I,i=19991,q=2\x1b\\"
	var buf bytes.Buffer
	fr := NewFooterRegion(&buf, 80)
	fr.SetCleanupSequence(cleanup)
	_ = fr.Start()
	fr.RenderFooter([]string{"  FRAME1"})

	beforeSuspend := buf.Len()
	fr.Suspend()
	suspended := buf.String()[beforeSuspend:]
	if !strings.Contains(suspended, cleanup) || !strings.Contains(suspended, ResetAttrs+ShowCursor) {
		t.Errorf("Suspend() did not emit cleanupSeq and ResetAttrs+ShowCursor: %q", suspended)
	}

	// RenderFooter while suspended must be ignored (no output written).
	beforeRender := buf.Len()
	fr.RenderFooter([]string{"  FRAME2"})
	if buf.Len() != beforeRender {
		t.Errorf("RenderFooter wrote %d bytes while suspended, want 0", buf.Len()-beforeRender)
	}

	// WriteOutput while suspended must not redraw the footer.
	beforeWrite := buf.Len()
	if err := fr.WriteOutput([]byte("log while suspended\n")); err != nil {
		t.Fatalf("WriteOutput while suspended error = %v", err)
	}
	if strings.Contains(buf.String()[beforeWrite:], "FRAME2") {
		t.Errorf("WriteOutput redrew footer while suspended")
	}

	// Resume must re-hide cursor and draw the latest footer lines.
	beforeResume := buf.Len()
	fr.Resume()
	resumed := buf.String()[beforeResume:]
	if !strings.Contains(resumed, HideCursor) || !strings.Contains(resumed, "  FRAME2") {
		t.Errorf("Resume() did not re-hide cursor and redraw latest footer: %q", resumed)
	}

	fr.Finish([]string{"  DONE"})
}
