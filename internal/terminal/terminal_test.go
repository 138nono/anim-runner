package terminal

import (
	"bytes"
	"errors"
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
}
