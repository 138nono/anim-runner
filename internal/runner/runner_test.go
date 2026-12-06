package runner

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/138nono/anim-runner/assets"
	"github.com/138nono/anim-runner/internal/animation"
	"github.com/138nono/anim-runner/internal/renderer"
	"github.com/138nono/anim-runner/internal/state"
	"github.com/138nono/anim-runner/internal/terminal"
)

func TestSelectMode(t *testing.T) {
	cleanEnv := func(string) (string, bool) { return "", false }
	ciEnv := func(k string) (string, bool) {
		if k == "CI" {
			return "true", true
		}
		return "", false
	}

	tests := []struct {
		name string
		in   ModeInput
		want Mode
	}{
		{
			name: "interactive tty chooses managed",
			in:   ModeInput{Command: "go", StdinIsTTY: true, StdoutIsTTY: true, StderrIsTTY: true, LookupEnv: cleanEnv},
			want: ModeManaged,
		},
		{
			name: "non-tty stdin chooses passthrough",
			in:   ModeInput{Command: "go", StdinIsTTY: false, StdoutIsTTY: true, StderrIsTTY: true, LookupEnv: cleanEnv},
			want: ModePassthrough,
		},
		{
			name: "non-tty stdout chooses passthrough",
			in:   ModeInput{Command: "go", StdinIsTTY: true, StdoutIsTTY: false, StderrIsTTY: true, LookupEnv: cleanEnv},
			want: ModePassthrough,
		},
		{
			name: "CI env chooses passthrough",
			in:   ModeInput{Command: "go", StdinIsTTY: true, StdoutIsTTY: true, StderrIsTTY: true, LookupEnv: ciEnv},
			want: ModePassthrough,
		},
		{
			name: "interactive command chooses passthrough",
			in:   ModeInput{Command: "/usr/bin/vim", StdinIsTTY: true, StdoutIsTTY: true, StderrIsTTY: true, LookupEnv: cleanEnv},
			want: ModePassthrough,
		},
		{
			name: "force passthrough overrides tty",
			in:   ModeInput{Command: "go", ForcePassthrough: true, StdinIsTTY: true, StdoutIsTTY: true, StderrIsTTY: true, LookupEnv: cleanEnv},
			want: ModePassthrough,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := SelectMode(tc.in); got != tc.want {
				t.Errorf("SelectMode() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRunPassthrough_ExitCodesAndStreams(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := RunPassthrough(context.Background(), "sh", []string{"-c", "echo hello-out; echo hello-err >&2; exit 0"}, PassthroughIO{
		Stdout: &stdout,
		Stderr: &stderr,
	})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if strings.TrimSpace(stdout.String()) != "hello-out" {
		t.Errorf("stdout = %q, want hello-out", stdout.String())
	}
	if strings.TrimSpace(stderr.String()) != "hello-err" {
		t.Errorf("stderr = %q, want hello-err", stderr.String())
	}

	failCode := RunPassthrough(context.Background(), "sh", []string{"-c", "exit 42"}, PassthroughIO{
		Stdout: &bytes.Buffer{},
		Stderr: &bytes.Buffer{},
	})
	if failCode != 42 {
		t.Fatalf("exit code = %d, want 42", failCode)
	}

	notFoundCode := RunPassthrough(context.Background(), "definitely-nonexistent-anim-runner-cmd", nil, PassthroughIO{
		Stdout: &bytes.Buffer{},
		Stderr: &bytes.Buffer{},
	})
	if notFoundCode != 127 {
		t.Fatalf("missing command exit code = %d, want 127", notFoundCode)
	}
}

func loadTestAnims(t *testing.T) Animations {
	t.Helper()
	opts := animation.DefaultOptions()
	load := func(s state.State) *renderer.PrebakedAnimation {
		seq, err := animation.DecodeBytes(assets.DefaultGIF(s), opts)
		if err != nil {
			t.Fatalf("DecodeBytes(%q) error = %v", s, err)
		}
		pre, err := renderer.Prebake(seq)
		if err != nil {
			t.Fatalf("Prebake(%q) error = %v", s, err)
		}
		return pre
	}
	return Animations{
		Running:     load(state.Running),
		LongRunning: load(state.LongRunning),
		Success:     load(state.Success),
		Failure:     load(state.Failure),
	}
}

func TestRunManaged_PTYSuccessAndFailure(t *testing.T) {
	anims := loadTestAnims(t)
	fastTiming := state.Timing{
		MinRunning:   20 * time.Millisecond,
		FinalDisplay: 20 * time.Millisecond,
	}

	t.Run("success preserves output, final frame, and restores cursor", func(t *testing.T) {
		var out bytes.Buffer
		code := RunManaged(context.Background(), "sh", []string{"-c", "echo step1; echo step2"}, ManagedConfig{
			Out:    &out,
			Width:  80,
			Height: 24,
			Timing: fastTiming,
			Anims:  anims,
		}, PassthroughIO{Stdout: &out, Stderr: &out})

		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		got := out.String()
		if !strings.Contains(got, "step1") || !strings.Contains(got, "step2") {
			t.Errorf("managed output missing child stdout: %q", got)
		}
		if !strings.Contains(got, "Success:") {
			t.Errorf("managed output missing Success status: %q", got)
		}
		if !strings.Contains(got, terminal.ShowCursor) {
			t.Errorf("managed output did not restore cursor")
		}
	})

	t.Run("failure preserves non-zero exit code and renders failure status", func(t *testing.T) {
		var out bytes.Buffer
		code := RunManaged(context.Background(), "sh", []string{"-c", "echo boom; exit 7"}, ManagedConfig{
			Out:    &out,
			Width:  80,
			Height: 24,
			Timing: fastTiming,
			Anims:  anims,
		}, PassthroughIO{Stdout: &out, Stderr: &out})

		if code != 7 {
			t.Fatalf("exit code = %d, want 7", code)
		}
		got := out.String()
		if !strings.Contains(got, "boom") {
			t.Errorf("managed output missing child output: %q", got)
		}
		if !strings.Contains(got, "Failed (exit 7):") {
			t.Errorf("managed output missing Failure status: %q", got)
		}
		if !strings.HasSuffix(got, terminal.ResetAttrs+terminal.ShowCursor) {
			t.Errorf("managed output must end with ResetAttrs+ShowCursor")
		}
	})

	t.Run("long_running transition fires when elapsed exceeds threshold", func(t *testing.T) {
		var out bytes.Buffer
		code := RunManaged(context.Background(), "sh", []string{"-c", "sleep 0.25; echo done"}, ManagedConfig{
			Out:    &out,
			Width:  80,
			Height: 24,
			Timing: state.Timing{
				MinRunning:       20 * time.Millisecond,
				FinalDisplay:     20 * time.Millisecond,
				LongRunningAfter: 50 * time.Millisecond,
			},
			Anims: anims,
		}, PassthroughIO{Stdout: &out, Stderr: &out})

		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		got := out.String()
		if !strings.Contains(got, "Still running:") {
			t.Errorf("expected transition to Still running status, got %q", got)
		}
		if !strings.Contains(got, "Success:") {
			t.Errorf("expected Success status at completion, got %q", got)
		}
	})

	t.Run("long_running disabled when LongRunningAfter is zero", func(t *testing.T) {
		var out bytes.Buffer
		code := RunManaged(context.Background(), "sh", []string{"-c", "sleep 0.15; echo ok"}, ManagedConfig{
			Out:    &out,
			Width:  80,
			Height: 24,
			Timing: state.Timing{
				MinRunning:       20 * time.Millisecond,
				FinalDisplay:     20 * time.Millisecond,
				LongRunningAfter: 0,
			},
			Anims: anims,
		}, PassthroughIO{Stdout: &out, Stderr: &out})

		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		if strings.Contains(out.String(), "Still running:") {
			t.Errorf("should not transition to Still running when LongRunningAfter == 0")
		}
	})

	t.Run("fast command does not transition to long_running after exit during MinRunning", func(t *testing.T) {
		var out bytes.Buffer
		code := RunManaged(context.Background(), "sh", []string{"-c", "echo instant"}, ManagedConfig{
			Out:    &out,
			Width:  80,
			Height: 24,
			Timing: state.Timing{
				MinRunning:       150 * time.Millisecond,
				FinalDisplay:     20 * time.Millisecond,
				LongRunningAfter: 30 * time.Millisecond,
			},
			Anims: anims,
		}, PassthroughIO{Stdout: &out, Stderr: &out})

		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		if strings.Contains(out.String(), "Still running:") {
			t.Errorf("child already exited; should not transition to Still running during MinRunning grace period")
		}
	})

	t.Run("slow-frame running GIF clamps timer to transition promptly at LongRunningAfter", func(t *testing.T) {
		slowAnims := anims
		slowRunning := *anims.Running
		slowRunning.Frames = []renderer.PrebakedFrame{
			{
				Lines: anims.Running.Frames[0].Lines,
				Width: anims.Running.Frames[0].Width,
				Delay: 2 * time.Second,
			},
		}
		slowAnims.Running = &slowRunning

		var out bytes.Buffer
		code := RunManaged(context.Background(), "sh", []string{"-c", "sleep 0.2; echo slow-ok"}, ManagedConfig{
			Out:    &out,
			Width:  80,
			Height: 24,
			Timing: state.Timing{
				MinRunning:       20 * time.Millisecond,
				FinalDisplay:     20 * time.Millisecond,
				LongRunningAfter: 50 * time.Millisecond,
			},
			Anims: slowAnims,
		}, PassthroughIO{Stdout: &out, Stderr: &out})

		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		if !strings.Contains(out.String(), "Still running:") {
			t.Errorf("expected prompt transition to Still running despite 2s frame delay")
		}
	})

	t.Run("log keyword rule switches status and animation immediately and resists downgrade", func(t *testing.T) {
		slowRunning := *anims.Running
		slowRunning.Frames = []renderer.PrebakedFrame{
			{
				Lines: anims.Running.Frames[0].Lines,
				Width: anims.Running.Frames[0].Width,
				Delay: 2 * time.Second,
			},
		}

		var out bytes.Buffer
		code := RunManaged(context.Background(), "sh", []string{"-c", "printf '\\033(B\\033[31m--- FAIL: TestX\\033[0m\\n'; sleep 0.15; echo 'WARN: minor'; sleep 0.15; exit 1"}, ManagedConfig{
			Out:    &out,
			Width:  80,
			Height: 24,
			Timing: state.Timing{
				MinRunning:       20 * time.Millisecond,
				FinalDisplay:     20 * time.Millisecond,
				LongRunningAfter: 250 * time.Millisecond,
			},
			Anims: Animations{
				Running:     &slowRunning,
				LongRunning: anims.LongRunning,
				Success:     anims.Success,
				Failure:     anims.Failure,
				Triggers:    []*renderer.PrebakedAnimation{anims.LongRunning, anims.Failure},
			},
			LogRules: []state.TriggerRule{
				{Name: "warn", Pattern: "WARN", Label: "Warning", Priority: 10},
				{Name: "fail", Pattern: `^--- FAIL:`, Regex: true, Label: "Test Failed", Priority: 20},
			},
		}, PassthroughIO{Stdout: &out, Stderr: &out})

		if code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		got := out.String()
		if !strings.Contains(got, "Test Failed:") {
			t.Errorf("expected immediate Test Failed trigger label even with 2s frame delay, got %q", got)
		}
		if strings.Contains(got, "Warning:") {
			t.Errorf("lower-priority Warning must not downgrade active Test Failed rule")
		}
		if strings.Contains(got, "Still running:") {
			t.Errorf("long_running timer must not override active log trigger rule")
		}
		if !strings.Contains(got, "Failed (exit 1):") {
			t.Errorf("expected final Failure status on exit")
		}
	})

	t.Run("unterminated EOF output triggers via Flush and wakes 2s slow frame with LongRunningAfter=0", func(t *testing.T) {
		slowRunning := *anims.Running
		slowRunning.Frames = []renderer.PrebakedFrame{
			{
				Lines: anims.Running.Frames[0].Lines,
				Width: anims.Running.Frames[0].Width,
				Delay: 2 * time.Second,
			},
		}

		var out bytes.Buffer
		code := RunManaged(context.Background(), "sh", []string{"-c", "printf 'WARN_EOF'"}, ManagedConfig{
			Out:    &out,
			Width:  80,
			Height: 24,
			Timing: state.Timing{
				MinRunning:       100 * time.Millisecond,
				FinalDisplay:     20 * time.Millisecond,
				LongRunningAfter: 0,
			},
			Anims: Animations{
				Running:     &slowRunning,
				LongRunning: anims.LongRunning,
				Success:     anims.Success,
				Failure:     anims.Failure,
				Triggers:    []*renderer.PrebakedAnimation{anims.LongRunning},
			},
			LogRules: []state.TriggerRule{
				{Name: "eof_warn", Pattern: "WARN_EOF", Label: "EOF Warn"},
			},
		}, PassthroughIO{Stdout: &out, Stderr: &out})

		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		if !strings.Contains(out.String(), "EOF Warn:") {
			t.Errorf("expected Flush() to trigger EOF Warn even on instant unterminated output with 2s frame delay")
		}
	})
}

func TestRun_InvalidCustomGIFWarnsAndFallsBackToDefault(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), Options{
		Command:            "sh",
		Args:               []string{"-c", "echo fallback-ok; exit 3"},
		ForceManaged:       true,
		RunningGIFPath:     "/nonexistent/path/bad.gif",
		LongRunningGIFPath: "/nonexistent/path/bad_long.gif",
		Timing:             state.Timing{MinRunning: 10 * time.Millisecond, FinalDisplay: 10 * time.Millisecond},
		UseCustomTiming:    true,
		IO: PassthroughIO{
			Stdout: &stdout,
			Stderr: &stderr,
		},
	})
	if code != 3 {
		t.Fatalf("exit code = %d, want 3", code)
	}
	if !strings.Contains(stderr.String(), "warning: failed to load running gif") {
		t.Errorf("expected stderr warning for broken running GIF, got %q", stderr.String())
	}
	if !strings.Contains(stderr.String(), "warning: failed to load long_running gif") {
		t.Errorf("expected stderr warning for broken long_running GIF, got %q", stderr.String())
	}
	if !strings.Contains(stdout.String(), "fallback-ok") || !strings.Contains(stdout.String(), "Failed (exit 3):") {
		t.Errorf("expected default GIF managed output, got %q", stdout.String())
	}

	// Broken log rule custom GIF must warn and fall back without blocking execution.
	var lrOut, lrErr bytes.Buffer
	lrCode := Run(context.Background(), Options{
		Command:      "sh",
		Args:         []string{"-c", "echo WARN_HIT; sleep 0.08"},
		ForceManaged: true,
		LogRules: []state.TriggerRule{
			{Name: "warn", Pattern: "WARN_HIT", Label: "Warn Hit", GIFPath: "/nonexistent/warn.gif"},
		},
		Timing:          state.Timing{MinRunning: 10 * time.Millisecond, FinalDisplay: 10 * time.Millisecond},
		UseCustomTiming: true,
		IO:              PassthroughIO{Stdout: &lrOut, Stderr: &lrErr},
	})
	if lrCode != 0 {
		t.Fatalf("broken log rule gif exit code = %d, want 0", lrCode)
	}
	if !strings.Contains(lrErr.String(), "warning: failed to load log rule") {
		t.Errorf("expected stderr warning for broken log rule gif, got %q", lrErr.String())
	}
	if !strings.Contains(lrOut.String(), "Warn Hit:") {
		t.Errorf("expected log rule fallback animation to still render Warn Hit status")
	}

	// Invalid LogRules passed directly to Run must emit stderr warning and continue execution.
	var badOut, badErr bytes.Buffer
	badCode := Run(context.Background(), Options{
		Command:         "sh",
		Args:            []string{"-c", "echo still-runs"},
		ForceManaged:    true,
		LogRules:        []state.TriggerRule{{Name: "bad", Pattern: "[unclosed", Regex: true}},
		Timing:          state.Timing{MinRunning: 10 * time.Millisecond, FinalDisplay: 10 * time.Millisecond},
		UseCustomTiming: true,
		IO:              PassthroughIO{Stdout: &badOut, Stderr: &badErr},
	})
	if badCode != 0 {
		t.Fatalf("invalid log_rules exit code = %d, want 0", badCode)
	}
	if !strings.Contains(badErr.String(), "warning: invalid log_rules") {
		t.Errorf("expected stderr warning for invalid log_rules, got %q", badErr.String())
	}
}

func TestRun_OnlyLongRunningAfterSetPreservesTiming(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), Options{
		Command:      "sh",
		Args:         []string{"-c", "sleep 0.15; echo timing-ok"},
		ForceManaged: true,
		Timing:       state.Timing{LongRunningAfter: 40 * time.Millisecond},
		IO: PassthroughIO{
			Stdout: &stdout,
			Stderr: &stderr,
		},
	})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if !strings.Contains(stdout.String(), "Still running:") {
		t.Errorf("expected LongRunningAfter=40ms to be preserved without being overwritten by DefaultTiming()")
	}
}

func TestRunPassthroughResult_SignaledChildReportsSignal(t *testing.T) {
	res := RunPassthroughResult(context.Background(), "sh", []string{"-c", "kill -TERM $$"}, PassthroughIO{
		Stdout: &bytes.Buffer{},
		Stderr: &bytes.Buffer{},
	})
	if res.Code != 143 {
		t.Errorf("Code = %d, want 143", res.Code)
	}
	if res.Signal != 15 {
		t.Errorf("Signal = %d, want SIGTERM (15)", res.Signal)
	}
}
