package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/138nono/anim-runner/assets"
	"github.com/138nono/anim-runner/internal/config"
	"github.com/138nono/anim-runner/internal/renderer"
	"github.com/138nono/anim-runner/internal/state"
	"github.com/138nono/anim-runner/internal/terminal"
)

func TestParseCLI(t *testing.T) {
	t.Run("double dash separates runner flags and child flags", func(t *testing.T) {
		var stderr bytes.Buffer
		cfg, err := parseCLI([]string{"--height", "8", "--no-anim", "--hook", "--", "go", "test", "-v", "./..."}, &stderr)
		if err != nil {
			t.Fatalf("parseCLI() error = %v", err)
		}
		if cfg.heightRows != 8 || !cfg.heightSet || !cfg.noAnim || !cfg.hookMode {
			t.Errorf("flags not parsed: %+v", cfg)
		}
		if cfg.command != "go" {
			t.Errorf("command = %q, want go", cfg.command)
		}
		wantArgs := []string{"test", "-v", "./..."}
		if len(cfg.cmdArgs) != len(wantArgs) {
			t.Fatalf("cmdArgs = %v, want %v", cfg.cmdArgs, wantArgs)
		}
		for i, want := range wantArgs {
			if cfg.cmdArgs[i] != want {
				t.Errorf("cmdArgs[%d] = %q, want %q", i, cfg.cmdArgs[i], want)
			}
		}
	})

	t.Run("missing command returns error", func(t *testing.T) {
		var stderr bytes.Buffer
		if _, err := parseCLI([]string{"--no-anim"}, &stderr); err == nil {
			t.Fatal("parseCLI() = nil, want error for missing command")
		}
	})

	t.Run("version flag prints version", func(t *testing.T) {
		origCommit, origDate := commit, date
		t.Cleanup(func() { commit, date = origCommit, origDate })
		commit, date = "", ""

		var stdout, stderr bytes.Buffer
		code := runMain([]string{"--version"}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		want := "anim-runner " + version
		if got := strings.TrimSpace(stdout.String()); got != want {
			t.Errorf("version output = %q, want %q", got, want)
		}
	})

	t.Run("formatVersion includes commit and date when injected", func(t *testing.T) {
		origVer, origCommit, origDate := version, commit, date
		t.Cleanup(func() { version, commit, date = origVer, origCommit, origDate })

		version, commit, date = "1.2.3", "abc1234", "2026-12-05"
		if got := formatVersion(); got != "anim-runner 1.2.3 (abc1234, 2026-12-05)" {
			t.Errorf("formatVersion() = %q", got)
		}
	})
}

func TestInitSubcommand(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.toml")
	if err := os.WriteFile(cfgPath, []byte(`
[[commands]]
name = "go"
subcommands = ["build", "test"]

[[commands]]
name = "make"
`), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := runMain([]string{"init", "bash", "--config", cfgPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("init bash exit code = %d, stderr = %q", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "go() {") || !strings.Contains(out, "make() {") {
		t.Errorf("init output missing expected functions:\n%s", out)
	}

	var badOut, badErr bytes.Buffer
	if badCode := runMain([]string{"init", "fish"}, &badOut, &badErr); badCode != 2 {
		t.Fatalf("init fish exit code = %d, want 2", badCode)
	}

	var psOut, psErr bytes.Buffer
	if psCode := runMain([]string{"init", "powershell", "--config", cfgPath}, &psOut, &psErr); psCode != 0 {
		t.Fatalf("init powershell exit code = %d, stderr = %q", psCode, psErr.String())
	}
	if !strings.Contains(psOut.String(), "function global:go {") || !strings.Contains(psOut.String(), "function global:make {") {
		t.Errorf("init powershell output missing expected functions:\n%s", psOut.String())
	}

	// Relative --config and --bin paths must be expanded to absolute paths.
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })
	if err := os.Chdir(tmp); err != nil {
		t.Fatalf("chdir: %v", err)
	}

	var relOut, relErr bytes.Buffer
	relCode := runMain([]string{"init", "bash", "--config", "./config.toml", "--bin", "./anim-runner"}, &relOut, &relErr)
	if relCode != 0 {
		t.Fatalf("init relative paths exit code = %d, stderr = %q", relCode, relErr.String())
	}
	wantAbsCfg := filepath.Join(tmp, "config.toml")
	wantAbsBin := filepath.Join(tmp, "anim-runner")
	if !strings.Contains(relOut.String(), wantAbsCfg) {
		t.Errorf("expected absolute config path %q in hook:\n%s", wantAbsCfg, relOut.String())
	}
	if !strings.Contains(relOut.String(), wantAbsBin) {
		t.Errorf("expected absolute bin path %q in hook:\n%s", wantAbsBin, relOut.String())
	}
}

func TestMergeOptions_HookModeAndPrecedence(t *testing.T) {
	resolvedUnmatched := config.Resolved{
		Matched:    false,
		Height:     7,
		RunningGIF: "/cfg/run.gif",
	}
	opts := mergeOptions(cliConfig{
		command:  "go",
		cmdArgs:  []string{"env"},
		hookMode: true,
	}, resolvedUnmatched, &bytes.Buffer{}, &bytes.Buffer{})
	if !opts.ForcePassthrough {
		t.Errorf("unmatched command in --hook mode must force passthrough")
	}

	resolvedMatched := config.Resolved{
		Matched:    true,
		Height:     7,
		RunningGIF: "/cfg/run.gif",
		SuccessGIF: "/cfg/ok.gif",
	}
	opts2 := mergeOptions(cliConfig{
		command:    "go",
		cmdArgs:    []string{"test"},
		hookMode:   true,
		heightRows: 10,
		heightSet:  true,
		runningGIF: "/cli/run.gif",
	}, resolvedMatched, &bytes.Buffer{}, &bytes.Buffer{})
	if opts2.ForcePassthrough {
		t.Errorf("matched command in --hook mode should not force passthrough")
	}
	if opts2.HeightRows != 10 {
		t.Errorf("HeightRows = %d, want CLI override 10", opts2.HeightRows)
	}
	if opts2.RunningGIFPath != "/cli/run.gif" {
		t.Errorf("RunningGIFPath = %q, want CLI override", opts2.RunningGIFPath)
	}
	if opts2.SuccessGIFPath != "/cfg/ok.gif" {
		t.Errorf("SuccessGIFPath = %q, want config value", opts2.SuccessGIFPath)
	}

	opts3 := mergeOptions(cliConfig{
		command:             "go",
		cmdArgs:             []string{"test"},
		longRunningGIF:      "/cli/long.gif",
		longRunningAfter:    3 * time.Second,
		longRunningAfterSet: true,
	}, resolvedMatched, &bytes.Buffer{}, &bytes.Buffer{})
	if opts3.LongRunningGIFPath != "/cli/long.gif" {
		t.Errorf("LongRunningGIFPath = %q, want /cli/long.gif", opts3.LongRunningGIFPath)
	}
	if opts3.Timing.LongRunningAfter != 3*time.Second {
		t.Errorf("LongRunningAfter = %v, want 3s", opts3.Timing.LongRunningAfter)
	}

	// Explicit --long-running-after 0 must override a non-zero config value.
	resolvedWithLong := config.Resolved{
		Matched: true,
		Height:  6,
		Timing:  state.Timing{LongRunningAfter: 5 * time.Second},
	}
	opts4 := mergeOptions(cliConfig{
		command:             "go",
		cmdArgs:             []string{"test"},
		longRunningAfter:    0,
		longRunningAfterSet: true,
	}, resolvedWithLong, &bytes.Buffer{}, &bytes.Buffer{})
	if opts4.Timing.LongRunningAfter != 0 {
		t.Errorf("explicit --long-running-after 0 got %v, want 0", opts4.Timing.LongRunningAfter)
	}

	// Explicit --renderer CLI flag overrides config renderer.
	opts5 := mergeOptions(cliConfig{
		command:      "go",
		cmdArgs:      []string{"test"},
		rendererMode: renderer.ModeSixel,
		rendererSet:  true,
	}, config.Resolved{Renderer: renderer.ModeHalfBlock}, &bytes.Buffer{}, &bytes.Buffer{})
	if opts5.RendererMode != renderer.ModeSixel {
		t.Errorf("RendererMode = %q, want sixel", opts5.RendererMode)
	}

	opts6 := mergeOptions(cliConfig{command: "go", cmdArgs: []string{"test"}}, config.Resolved{
		LogRules: []state.TriggerRule{{Name: "warn", Pattern: "WARN", Label: "Warning"}},
	}, &bytes.Buffer{}, &bytes.Buffer{})
	if len(opts6.LogRules) != 1 || opts6.LogRules[0].Name != "warn" {
		t.Errorf("mergeOptions did not forward LogRules: %+v", opts6.LogRules)
	}

	// Notification flags parsing & merge precedence.
	var parseErrBuf bytes.Buffer
	notifyCLI, err := parseCLI([]string{
		"--notify",
		"--notify-protocol", "osc99",
		"--notify-min-duration", "15s",
		"--notify-on-long-running",
		"--", "go", "test",
	}, &parseErrBuf)
	if err != nil {
		t.Fatalf("parseCLI(notify flags) error = %v", err)
	}
	if !notifyCLI.notify || !notifyCLI.notifySet ||
		notifyCLI.notifyProtocol != terminal.NotifyOSC99 || !notifyCLI.notifyProtocolSet ||
		notifyCLI.notifyMinDuration != 15*time.Second || !notifyCLI.notifyMinDurationSet ||
		!notifyCLI.notifyOnLongRunning || !notifyCLI.notifyOnLongRunningSet {
		t.Errorf("parsed notify CLI = %+v", notifyCLI)
	}
	if _, err := parseCLI([]string{"--notify-protocol", "bogus", "--", "echo"}, &parseErrBuf); err == nil {
		t.Fatal("expected error for invalid --notify-protocol")
	}

	opts7 := mergeOptions(notifyCLI, config.Resolved{
		Notify: config.NotifySettings{
			Enabled:    false,
			Protocol:   terminal.NotifyBell,
			OnComplete: true,
		},
	}, &bytes.Buffer{}, &bytes.Buffer{})
	if !opts7.Notify.OnComplete || !opts7.Notify.OnLongRunning ||
		opts7.Notify.Protocol != terminal.NotifyOSC99 || opts7.Notify.MinDuration != 15*time.Second {
		t.Errorf("merged CLI notify overrides = %+v", opts7.Notify)
	}

	// Explicit --notify=false must disable config-enabled notifications and log_rules notifications.
	opts8 := mergeOptions(cliConfig{
		command:   "go",
		cmdArgs:   []string{"test"},
		notify:    false,
		notifySet: true,
	}, config.Resolved{
		Notify: config.NotifySettings{
			Enabled:       true,
			Protocol:      terminal.NotifyOSC9,
			OnComplete:    true,
			OnLongRunning: true,
		},
		LogRules: []state.TriggerRule{{Name: "fail", Pattern: "FAIL", Notify: true}},
	}, &bytes.Buffer{}, &bytes.Buffer{})
	if opts8.Notify.OnComplete || opts8.Notify.OnLongRunning || opts8.Notify.Protocol != terminal.NotifyOff {
		t.Errorf("explicit --notify=false should disable all notifications (Protocol=off): %+v", opts8.Notify)
	}

	// Explicit CLI --notify must enable completion notification even when config sets notify_on_complete=false.
	opts8b := mergeOptions(cliConfig{
		command:   "go",
		cmdArgs:   []string{"test"},
		notify:    true,
		notifySet: true,
	}, config.Resolved{
		Notify: config.NotifySettings{
			Enabled:         false,
			CommandDisabled: true,
			Protocol:        terminal.NotifyOSC99,
			OnComplete:      false,
		},
	}, &bytes.Buffer{}, &bytes.Buffer{})
	if !opts8b.Notify.OnComplete || opts8b.Notify.Protocol != terminal.NotifyOSC99 {
		t.Errorf("explicit CLI --notify must override notify_on_complete=false and CommandDisabled: %+v", opts8b.Notify)
	}

	// Command-level notify = false in config.toml suppresses all notifications (including log_rules).
	opts8c := mergeOptions(cliConfig{
		command: "go",
		cmdArgs: []string{"vet"},
	}, config.Resolved{
		Notify: config.NotifySettings{
			Enabled:         false,
			CommandDisabled: true,
			Protocol:        terminal.NotifyOSC9,
			OnComplete:      true,
		},
		LogRules: []state.TriggerRule{{Name: "fail", Pattern: "FAIL", Notify: true}},
	}, &bytes.Buffer{}, &bytes.Buffer{})
	if opts8c.Notify.Protocol != terminal.NotifyOff || opts8c.Notify.OnComplete || opts8c.Notify.OnLongRunning {
		t.Errorf("command-level notify=false must suppress all notifications: %+v", opts8c.Notify)
	}

	// Explicit --notify-on-long-running=false must not re-enable log_rules under command-level notify=false.
	opts8d := mergeOptions(cliConfig{
		command:                "go",
		cmdArgs:                []string{"vet"},
		notifyOnLongRunning:    false,
		notifyOnLongRunningSet: true,
	}, config.Resolved{
		Notify: config.NotifySettings{
			Enabled:         false,
			CommandDisabled: true,
			Protocol:        terminal.NotifyOSC9,
			OnComplete:      true,
		},
		LogRules: []state.TriggerRule{{Name: "fail", Pattern: "FAIL", Notify: true}},
	}, &bytes.Buffer{}, &bytes.Buffer{})
	if opts8d.Notify.Protocol != terminal.NotifyOff || opts8d.Notify.OnComplete || opts8d.Notify.OnLongRunning {
		t.Errorf("explicit --notify-on-long-running=false must keep CommandDisabled suppression: %+v", opts8d.Notify)
	}

	// --notify-on-long-running alone enables only long_running notification.
	opts9 := mergeOptions(cliConfig{
		command:                "go",
		cmdArgs:                []string{"test"},
		notifyOnLongRunning:    true,
		notifyOnLongRunningSet: true,
	}, config.Resolved{
		Notify: config.NotifySettings{
			Enabled:    false,
			Protocol:   terminal.NotifyAuto,
			OnComplete: true,
		},
	}, &bytes.Buffer{}, &bytes.Buffer{})
	if opts9.Notify.OnComplete || !opts9.Notify.OnLongRunning {
		t.Errorf("--notify-on-long-running alone got %+v", opts9.Notify)
	}
}

func TestPreviewSubcommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := runMain([]string{"preview", "--state", "long_running", "--duration", "30ms"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("preview exit code = %d, stderr = %q", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "Still running: preview (long_running)") {
		t.Errorf("preview output missing expected status: %q", out)
	}
	if !strings.Contains(out, "\x1b[?25h") {
		t.Errorf("preview did not restore cursor")
	}

	var allOut, allErr bytes.Buffer
	if allCode := runMain([]string{"preview", "--state", "all", "--duration", "15ms"}, &allOut, &allErr); allCode != 0 {
		t.Fatalf("preview all exit code = %d, stderr = %q", allCode, allErr.String())
	}
	if !strings.Contains(allOut.String(), "Failed (exit 1): preview (failure)") {
		t.Errorf("preview all missing final failure state")
	}

	// --gif previews a custom GIF file cleanly.
	tmp := t.TempDir()
	customGIF := filepath.Join(tmp, "custom.gif")
	if err := os.WriteFile(customGIF, assets.DefaultGIF(state.Running), 0o644); err != nil {
		t.Fatalf("write custom gif: %v", err)
	}
	var gifOut, gifErr bytes.Buffer
	if gifCode := runMain([]string{"preview", "--gif", customGIF, "--duration", "20ms"}, &gifOut, &gifErr); gifCode != 0 {
		t.Fatalf("preview --gif exit code = %d, stderr = %q", gifCode, gifErr.String())
	}
	if !strings.Contains(gifOut.String(), "custom.gif") {
		t.Errorf("preview --gif output missing gif label: %q", gifOut.String())
	}

	// --config applies [default].height and configured GIFs; CLI --height overrides it.
	cfgPath := filepath.Join(tmp, "config.toml")
	cfgTOML := "[default]\nheight = 10\nrunning_gif = \"" + filepath.ToSlash(customGIF) + "\"\n"
	if err := os.WriteFile(cfgPath, []byte(cfgTOML), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	var cfgOut, cfgErr bytes.Buffer
	if cfgCode := runMain([]string{"preview", "--config", cfgPath, "--state", "running", "--duration", "20ms"}, &cfgOut, &cfgErr); cfgCode != 0 {
		t.Fatalf("preview --config exit code = %d, stderr = %q", cfgCode, cfgErr.String())
	}
	if !strings.Contains(cfgOut.String(), "custom.gif") {
		t.Errorf("preview --config did not use configured running_gif: %q", cfgOut.String())
	}
	// Final rendered block for height=10 should have >= 10 graphic rows after the last clear.
	if got := strings.Count(cfgOut.String(), "\r\n"); got < 10 {
		t.Errorf("preview --config height=10 rendered too few lines (%d)", got)
	}

	// Preview with explicit --renderer sixel and --renderer kitty.
	var sixelOut, sixelErr bytes.Buffer
	if c := runMain([]string{"preview", "--renderer", "sixel", "--state", "running", "--duration", "20ms"}, &sixelOut, &sixelErr); c != 0 {
		t.Fatalf("preview --renderer sixel exit code = %d, stderr = %q", c, sixelErr.String())
	}
	if !strings.Contains(sixelOut.String(), "\x1bP0;1;q") {
		t.Errorf("preview --renderer sixel did not emit Sixel DCS")
	}

	var kittyOut, kittyErr bytes.Buffer
	if c := runMain([]string{"preview", "--renderer", "kitty", "--state", "success", "--duration", "20ms"}, &kittyOut, &kittyErr); c != 0 {
		t.Fatalf("preview --renderer kitty exit code = %d, stderr = %q", c, kittyErr.String())
	}
	if !strings.Contains(kittyOut.String(), "\x1b_Ga=T") || !strings.Contains(kittyOut.String(), renderer.KittyCleanupSeq) {
		t.Errorf("preview --renderer kitty did not emit Kitty APC + cleanup")
	}

	// Strict CLI validation cases must all return exit code 2.
	invalidCases := []struct {
		name string
		args []string
	}{
		{name: "invalid state", args: []string{"preview", "--state", "invalid"}},
		{name: "invalid renderer", args: []string{"preview", "--renderer", "bogus"}},
		{name: "extra positional arg", args: []string{"preview", "long_running"}},
		{name: "gif and config together", args: []string{"preview", "--gif", customGIF, "--config", cfgPath}},
		{name: "missing gif path", args: []string{"preview", "--gif", filepath.Join(tmp, "missing.gif")}},
		{name: "zero height", args: []string{"preview", "--height", "0"}},
		{name: "negative height", args: []string{"preview", "--height", "-3"}},
		{name: "zero duration", args: []string{"preview", "--duration", "0"}},
		{name: "negative duration", args: []string{"preview", "--duration", "-1s"}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			var o, e bytes.Buffer
			if c := runMain(tc.args, &o, &e); c != 2 {
				t.Errorf("runMain(%v) = %d, want 2 (stderr=%q)", tc.args, c, e.String())
			}
		})
	}
}
