package runner

import (
	"bytes"
	"context"
	"os"
	"strings"
	"syscall"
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
			name: "windows interactive exe chooses passthrough",
			in:   ModeInput{Command: `C:\Windows\System32\OpenSSH\ssh.EXE`, StdinIsTTY: true, StdoutIsTTY: true, StderrIsTTY: true, LookupEnv: cleanEnv},
			want: ModePassthrough,
		},
		{
			name: "windows interactive com and cmd shims choose passthrough",
			in:   ModeInput{Command: `C:\Windows\System32\more.COM`, StdinIsTTY: true, StdoutIsTTY: true, StderrIsTTY: true, LookupEnv: cleanEnv},
			want: ModePassthrough,
		},
		{
			name: "windows scoop cmd shim chooses passthrough",
			in:   ModeInput{Command: `C:\Users\dev\scoop\shims\vim.cmd`, StdinIsTTY: true, StdoutIsTTY: true, StderrIsTTY: true, LookupEnv: cleanEnv},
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

	termInfo := ExitInfoFromSignal(syscall.SIGTERM)
	if termInfo.Code != 143 {
		t.Errorf("ExitInfoFromSignal(SIGTERM).Code = %d, want 143", termInfo.Code)
	}
	intInfo := ExitInfoFromSignal(os.Interrupt)
	if intInfo.Code != 130 {
		t.Errorf("ExitInfoFromSignal(Interrupt).Code = %d, want 130", intInfo.Code)
	}
}

func TestRun_OptInNotifications(t *testing.T) {
	t.Run("disabled by default emits no bell or OSC sequences", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), Options{
			Command:         "sh",
			Args:            []string{"-c", "echo quiet"},
			ForceManaged:    true,
			Timing:          state.Timing{MinRunning: 10 * time.Millisecond, FinalDisplay: 10 * time.Millisecond},
			UseCustomTiming: true,
			IO:              PassthroughIO{Stdout: &stdout, Stderr: &stderr},
		})
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		got := stdout.String()
		if strings.Contains(got, "\a") || strings.Contains(got, "\x1b]9;") || strings.Contains(got, "\x1b]99;;") {
			t.Errorf("default run must not emit notifications, got %q", got)
		}
	})

	t.Run("completion notification respects MinDuration and protocol", func(t *testing.T) {
		var shortOut, shortErr bytes.Buffer
		code := Run(context.Background(), Options{
			Command:      "sh",
			Args:         []string{"-c", "echo fast"},
			ForceManaged: true,
			Notify: NotifyConfig{
				Protocol:    terminal.NotifyOSC9,
				OnComplete:  true,
				MinDuration: 5 * time.Second,
			},
			Timing:          state.Timing{MinRunning: 10 * time.Millisecond, FinalDisplay: 10 * time.Millisecond},
			UseCustomTiming: true,
			IO:              PassthroughIO{Stdout: &shortOut, Stderr: &shortErr},
		})
		if code != 0 {
			t.Fatalf("short exit code = %d, want 0", code)
		}
		if strings.Contains(shortOut.String(), "\x1b]9;") {
			t.Errorf("fast command below MinDuration must not emit completion notification")
		}

		var okOut, okErr bytes.Buffer
		code = Run(context.Background(), Options{
			Command:      "sh",
			Args:         []string{"-c", "sleep 0.06; echo done"},
			ForceManaged: true,
			Notify: NotifyConfig{
				Protocol:    terminal.NotifyOSC9,
				OnComplete:  true,
				MinDuration: 20 * time.Millisecond,
			},
			Timing:          state.Timing{MinRunning: 10 * time.Millisecond, FinalDisplay: 10 * time.Millisecond},
			UseCustomTiming: true,
			IO:              PassthroughIO{Stdout: &okOut, Stderr: &okErr},
		})
		if code != 0 {
			t.Fatalf("ok exit code = %d, want 0", code)
		}
		if !strings.Contains(okOut.String(), "\x1b]9;anim-runner: Success:") {
			t.Errorf("expected OSC 9 completion notification, got %q", okOut.String())
		}
	})

	t.Run("long_running notification emits once on transition via OSC 99", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), Options{
			Command:      "sh",
			Args:         []string{"-c", "sleep 0.18; echo finished"},
			ForceManaged: true,
			Notify: NotifyConfig{
				Protocol:      terminal.NotifyOSC99,
				OnLongRunning: true,
			},
			Timing: state.Timing{
				MinRunning:       10 * time.Millisecond,
				FinalDisplay:     10 * time.Millisecond,
				LongRunningAfter: 40 * time.Millisecond,
			},
			UseCustomTiming: true,
			IO:              PassthroughIO{Stdout: &stdout, Stderr: &stderr},
		})
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		got := stdout.String()
		if cnt := strings.Count(got, "\x1b]99;;anim-runner: Still running:"); cnt != 1 {
			t.Errorf("expected exactly 1 OSC 99 long_running notification, got %d", cnt)
		}
		if strings.Contains(got, "\x1b]99;;anim-runner: Success:") {
			t.Errorf("unexpected completion notification when OnComplete=false")
		}
	})

	t.Run("log_rules notify emits once per matching rule and respects NotifyOff", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), Options{
			Command:      "sh",
			Args:         []string{"-c", "echo FAIL_ONE; echo FAIL_TWO; sleep 0.08"},
			ForceManaged: true,
			LogRules: []state.TriggerRule{
				{Name: "fail", Pattern: "FAIL_", Label: "Build Fail", Priority: 10, Notify: true},
			},
			Notify: NotifyConfig{
				Protocol: terminal.NotifyOSC9,
			},
			Timing:          state.Timing{MinRunning: 10 * time.Millisecond, FinalDisplay: 10 * time.Millisecond},
			UseCustomTiming: true,
			IO:              PassthroughIO{Stdout: &stdout, Stderr: &stderr},
		})
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		if cnt := strings.Count(stdout.String(), "\x1b]9;anim-runner: Build Fail:"); cnt != 1 {
			t.Errorf("expected exactly 1 OSC 9 log rule notification, got %d", cnt)
		}

		// Protocol = NotifyOff must suppress even log_rules with Notify: true.
		var offOut, offErr bytes.Buffer
		code = Run(context.Background(), Options{
			Command:      "sh",
			Args:         []string{"-c", "echo FAIL_ONE; sleep 0.05"},
			ForceManaged: true,
			LogRules: []state.TriggerRule{
				{Name: "fail", Pattern: "FAIL_", Label: "Build Fail", Priority: 10, Notify: true},
			},
			Notify: NotifyConfig{
				Protocol:   terminal.NotifyOff,
				OnComplete: true,
			},
			Timing:          state.Timing{MinRunning: 10 * time.Millisecond, FinalDisplay: 10 * time.Millisecond},
			UseCustomTiming: true,
			IO:              PassthroughIO{Stdout: &offOut, Stderr: &offErr},
		})
		if code != 0 {
			t.Fatalf("off exit code = %d, want 0", code)
		}
		if strings.Contains(offOut.String(), "\a") || strings.Contains(offOut.String(), "\x1b]9;") || strings.Contains(offOut.String(), "\x1b]99;;") {
			t.Errorf("NotifyOff must suppress all notifications")
		}
	})

	t.Run("passthrough mode never emits notifications", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), Options{
			Command:          "sh",
			Args:             []string{"-c", "printf 'plain-out'"},
			ForcePassthrough: true,
			Notify: NotifyConfig{
				Protocol:   terminal.NotifyBell,
				OnComplete: true,
			},
			IO: PassthroughIO{Stdout: &stdout, Stderr: &stderr},
		})
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		if stdout.String() != "plain-out" {
			t.Errorf("passthrough stdout = %q, want exact %q", stdout.String(), "plain-out")
		}
	})

	t.Run("ctx cancellation suppresses completion notification", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
		defer cancel()

		var stdout, stderr bytes.Buffer
		_ = Run(ctx, Options{
			Command:      "sh",
			Args:         []string{"-c", "sleep 2"},
			ForceManaged: true,
			Notify: NotifyConfig{
				Protocol:   terminal.NotifyOSC9,
				OnComplete: true,
			},
			Timing:          state.Timing{MinRunning: 10 * time.Millisecond, FinalDisplay: 10 * time.Millisecond},
			UseCustomTiming: true,
			IO:              PassthroughIO{Stdout: &stdout, Stderr: &stderr},
		})
		if strings.Contains(stdout.String(), "\x1b]9;") {
			t.Errorf("canceled command must not emit completion notification: %q", stdout.String())
		}
	})

	t.Run("OnComplete=false suppresses completion notification", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), Options{
			Command:      "sh",
			Args:         []string{"-c", "echo done"},
			ForceManaged: true,
			Notify: NotifyConfig{
				Protocol:   terminal.NotifyOSC9,
				OnComplete: false,
			},
			Timing:          state.Timing{MinRunning: 10 * time.Millisecond, FinalDisplay: 10 * time.Millisecond},
			UseCustomTiming: true,
			IO:              PassthroughIO{Stdout: &stdout, Stderr: &stderr},
		})
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		if strings.Contains(stdout.String(), "\x1b]9;") {
			t.Errorf("OnComplete=false must not emit completion notification")
		}
	})

	t.Run("same-chunk higher-priority rule and fast exit do not drop log_rules notify", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), Options{
			Command:      "sh",
			Args:         []string{"-c", "printf 'WARN_HIT\\nCRIT_HIT\\n'"},
			ForceManaged: true,
			LogRules: []state.TriggerRule{
				{Name: "warn", Pattern: "WARN_HIT", Label: "Warn Hit", Priority: 10, Notify: true},
				{Name: "crit", Pattern: "CRIT_HIT", Label: "Crit Hit", Priority: 20, Notify: false},
			},
			Notify: NotifyConfig{
				Protocol: terminal.NotifyOSC9,
			},
			// MinRunning=0 tests fast-exit drain before stopRunning exits loop.
			Timing:          state.Timing{MinRunning: 0, FinalDisplay: 0},
			UseCustomTiming: true,
			IO:              PassthroughIO{Stdout: &stdout, Stderr: &stderr},
		})
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		if cnt := strings.Count(stdout.String(), "\x1b]9;anim-runner: Warn Hit:"); cnt != 1 {
			t.Errorf("expected 1 Warn Hit notification even with fast exit and higher-priority override, got %d", cnt)
		}
	})

	t.Run("long_running notification still fires after log_rules hit", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), Options{
			Command:      "sh",
			Args:         []string{"-c", "echo WARN_EARLY; sleep 0.16"},
			ForceManaged: true,
			LogRules: []state.TriggerRule{
				{Name: "warn", Pattern: "WARN_EARLY", Label: "Early Warn", Priority: 10, Notify: false},
			},
			Notify: NotifyConfig{
				Protocol:      terminal.NotifyOSC99,
				OnLongRunning: true,
			},
			Timing: state.Timing{
				MinRunning:       10 * time.Millisecond,
				FinalDisplay:     10 * time.Millisecond,
				LongRunningAfter: 40 * time.Millisecond,
			},
			UseCustomTiming: true,
			IO:              PassthroughIO{Stdout: &stdout, Stderr: &stderr},
		})
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		if cnt := strings.Count(stdout.String(), "\x1b]99;;anim-runner: Still running:"); cnt != 1 {
			t.Errorf("expected 1 long_running notification even after log_rules hit, got %d", cnt)
		}
	})

	t.Run("notification payload redacts command arguments and secrets", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		secret := "SUPER_SECRET_TOKEN_12345"
		code := Run(context.Background(), Options{
			Command:      "sh",
			Args:         []string{"-c", "echo ok # " + secret},
			ForceManaged: true,
			Notify: NotifyConfig{
				Protocol:   terminal.NotifyOSC9,
				OnComplete: true,
			},
			Timing:          state.Timing{MinRunning: 10 * time.Millisecond, FinalDisplay: 10 * time.Millisecond},
			UseCustomTiming: true,
			IO:              PassthroughIO{Stdout: &stdout, Stderr: &stderr},
		})
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		out := stdout.String()
		idx := strings.Index(out, "\x1b]9;")
		if idx < 0 {
			t.Fatalf("expected OSC 9 completion notification in output")
		}
		if strings.Contains(out[idx:], secret) {
			t.Errorf("secret leaked into notification payload: %q", out[idx:])
		}
	})
}

func TestFormatNotifyCommand(t *testing.T) {
	tests := []struct {
		cmd  string
		args []string
		want string
	}{
		{cmd: "go", args: []string{"test", "-v", "./..."}, want: "go test"},
		{cmd: "/usr/bin/docker", args: []string{"build", "--build-arg", "TOKEN=secret", "."}, want: "docker build"},
		{cmd: "sh", args: []string{"-c", "curl -H 'Authorization: Bearer secret'"}, want: "sh"},
		{cmd: "curl", args: []string{"-H", "Authorization: Bearer secret", "https://api.example.com"}, want: "curl"},
		{cmd: "psql", args: []string{"postgres://user:pass@host/db"}, want: "psql"},
		{cmd: "make", args: nil, want: "make"},
	}
	for _, tc := range tests {
		if got := formatNotifyCommand(tc.cmd, tc.args); got != tc.want {
			t.Errorf("formatNotifyCommand(%q, %v) = %q, want %q", tc.cmd, tc.args, got, tc.want)
		}
	}
}

func TestRun_AutoRendererUsesDA1Probe(t *testing.T) {
	ideEnv := func(k string) (string, bool) {
		switch k {
		case "TERM":
			return "xterm-256color", true
		case "TERM_PROGRAM":
			return "vscode", true
		case "VSCODE_INJECTION":
			return "1", true
		default:
			return "", false
		}
	}

	t.Run("auto selects sixel when probe reports support in IDE terminal", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		probed := 0
		code := Run(context.Background(), Options{
			Command:         "sh",
			Args:            []string{"-c", "echo ok"},
			ForceManaged:    true,
			RendererMode:    renderer.ModeAuto,
			LookupEnv:       ideEnv,
			ProbeSixel:      func() bool { probed++; return true },
			Timing:          state.Timing{MinRunning: 10 * time.Millisecond, FinalDisplay: 10 * time.Millisecond},
			UseCustomTiming: true,
			IO:              PassthroughIO{Stdout: &stdout, Stderr: &stderr},
		})
		if code != 0 {
			t.Fatalf("exit code = %d, want 0 (stderr=%q)", code, stderr.String())
		}
		if probed != 1 {
			t.Errorf("probe called %d times, want 1", probed)
		}
		if !strings.Contains(stdout.String(), "\x1bP0;1;q") {
			t.Errorf("expected Sixel DCS output when DA1 probe returns true")
		}
	})

	t.Run("auto falls back to halfblock when probe returns false", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		probed := 0
		code := Run(context.Background(), Options{
			Command:         "sh",
			Args:            []string{"-c", "echo ok"},
			ForceManaged:    true,
			RendererMode:    renderer.ModeAuto,
			LookupEnv:       ideEnv,
			ProbeSixel:      func() bool { probed++; return false },
			Timing:          state.Timing{MinRunning: 10 * time.Millisecond, FinalDisplay: 10 * time.Millisecond},
			UseCustomTiming: true,
			IO:              PassthroughIO{Stdout: &stdout, Stderr: &stderr},
		})
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		if probed != 1 {
			t.Errorf("probe called %d times, want 1", probed)
		}
		if strings.Contains(stdout.String(), "\x1bP0;1;q") {
			t.Errorf("unexpected Sixel DCS output when DA1 probe returns false")
		}
	})

	t.Run("explicit renderer skips DA1 probe", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		probed := 0
		code := Run(context.Background(), Options{
			Command:         "sh",
			Args:            []string{"-c", "echo ok"},
			ForceManaged:    true,
			RendererMode:    renderer.ModeHalfBlock,
			LookupEnv:       ideEnv,
			ProbeSixel:      func() bool { probed++; return true },
			Timing:          state.Timing{MinRunning: 10 * time.Millisecond, FinalDisplay: 10 * time.Millisecond},
			UseCustomTiming: true,
			IO:              PassthroughIO{Stdout: &stdout, Stderr: &stderr},
		})
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		if probed != 0 {
			t.Errorf("explicit renderer called probe %d times, want 0", probed)
		}
		if strings.Contains(stdout.String(), "\x1bP0;1;q") {
			t.Errorf("explicit halfblock emitted Sixel DCS")
		}
	})
}
