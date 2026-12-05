package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/138nono/anim-runner/internal/config"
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
		var stdout, stderr bytes.Buffer
		code := runMain([]string{"--version"}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		if !strings.Contains(stdout.String(), "anim-runner") {
			t.Errorf("version output = %q", stdout.String())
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

	var badOut, badErr bytes.Buffer
	if badCode := runMain([]string{"preview", "--state", "invalid"}, &badOut, &badErr); badCode != 2 {
		t.Fatalf("preview invalid state exit code = %d, want 2", badCode)
	}
}
