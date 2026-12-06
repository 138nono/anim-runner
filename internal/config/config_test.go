package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/138nono/anim-runner/internal/renderer"
)

func TestDefaultPath_XDGAndFallback(t *testing.T) {
	xdgLookup := func(k string) (string, bool) {
		if k == "XDG_CONFIG_HOME" {
			return "/custom/xdg", true
		}
		return "", false
	}
	fakeHome := func() (string, error) { return "/home/tester", nil }

	got, err := DefaultPath(xdgLookup, fakeHome)
	if err != nil {
		t.Fatalf("DefaultPath(xdg) error = %v", err)
	}
	want := "/custom/xdg/anim-runner/config.toml"
	if got != want {
		t.Errorf("DefaultPath(xdg) = %q, want %q", got, want)
	}

	emptyLookup := func(string) (string, bool) { return "", false }
	got, err = DefaultPath(emptyLookup, fakeHome)
	if err != nil {
		t.Fatalf("DefaultPath(home) error = %v", err)
	}
	want = "/home/tester/.config/anim-runner/config.toml"
	if got != want {
		t.Errorf("DefaultPath(home) = %q, want %q", got, want)
	}
}

func TestParseAndResolve_CommandAndSubcommandPrecedence(t *testing.T) {
	raw := `
passthrough_commands = ["my-repl"]

[default]
height = 8
min_running_ms = 100
final_display_ms = 300
running_gif = "gifs/default_run.gif"
success_gif = "gifs/default_ok.gif"

[[commands]]
name = "go"
running_gif = "gifs/go_run.gif"
failure_gif = "gifs/go_fail.gif"

[[commands]]
name = "go"
subcommands = ["test"]
height = 10
running_gif = "gifs/go_test.gif"

[[commands]]
name = "docker"
subcommands = ["build"]
success_gif = "gifs/docker_ok.gif"

[[commands]]
name = "docker"
subcommands = ["exec"]
passthrough = true
`
	cfg, err := Parse([]byte(raw), "/etc/anim-runner")
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	// go test: inherits default success, command-wide failure, and overrides running + height.
	goTest := cfg.Resolve("/usr/local/go/bin/go", []string{"test", "-v", "./..."})
	if !goTest.Matched || goTest.Passthrough {
		t.Fatalf("go test matched=%v passthrough=%v, want true/false", goTest.Matched, goTest.Passthrough)
	}
	if goTest.Height != 10 {
		t.Errorf("go test height = %d, want 10", goTest.Height)
	}
	if goTest.RunningGIF != "/etc/anim-runner/gifs/go_test.gif" {
		t.Errorf("go test RunningGIF = %q", goTest.RunningGIF)
	}
	if goTest.SuccessGIF != "/etc/anim-runner/gifs/default_ok.gif" {
		t.Errorf("go test SuccessGIF = %q", goTest.SuccessGIF)
	}
	if goTest.FailureGIF != "/etc/anim-runner/gifs/go_fail.gif" {
		t.Errorf("go test FailureGIF = %q", goTest.FailureGIF)
	}
	if goTest.Timing.MinRunning != 100*time.Millisecond || goTest.Timing.FinalDisplay != 300*time.Millisecond {
		t.Errorf("unexpected timing: %+v", goTest.Timing)
	}

	// docker exec: matched as explicit passthrough.
	dockerExec := cfg.Resolve("docker", []string{"exec", "-it", "app", "bash"})
	if !dockerExec.Matched || !dockerExec.Passthrough {
		t.Errorf("docker exec matched=%v passthrough=%v, want true/true", dockerExec.Matched, dockerExec.Passthrough)
	}

	// docker ps: not matched by any docker rule.
	dockerPS := cfg.Resolve("docker", []string{"ps"})
	if dockerPS.Matched {
		t.Errorf("docker ps matched = true, want false")
	}

	// passthrough_commands list.
	repl := cfg.Resolve("my-repl", nil)
	if !repl.Passthrough {
		t.Errorf("my-repl passthrough = false, want true")
	}

	// HookCommandNames should include docker and go (sorted, deduplicated).
	hooks := cfg.HookCommandNames()
	wantHooks := []string{"docker", "go"}
	if len(hooks) != len(wantHooks) || hooks[0] != wantHooks[0] || hooks[1] != wantHooks[1] {
		t.Errorf("HookCommandNames() = %v, want %v", hooks, wantHooks)
	}
}

func TestLoad_MissingDefaultReturnsDefaultsAndExplicitErrors(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load(\"\") with missing default file error = %v", err)
	}
	if len(cfg.HookCommandNames()) == 0 {
		t.Errorf("DefaultConfig should provide default hook commands")
	}

	if _, err := Load(filepath.Join(tmp, "does-not-exist.toml")); err == nil {
		t.Fatal("Load(explicit missing path) = nil, want error")
	}

	cfgPath := filepath.Join(tmp, "config.toml")
	if err := os.WriteFile(cfgPath, []byte("[default]\nheight = 7\n"), 0o644); err != nil {
		t.Fatalf("write temp config: %v", err)
	}
	loaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load(valid) error = %v", err)
	}
	if loaded.Default.Height != 7 {
		t.Errorf("loaded height = %d, want 7", loaded.Default.Height)
	}
}

func TestParse_ExplicitEmptyCommandsAndUnknownKeyWarnings(t *testing.T) {
	raw := `
commands = []

[default]
unknown_option = 100
`
	cfg, err := Parse([]byte(raw), "")
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if got := cfg.HookCommandNames(); len(got) != 0 {
		t.Errorf("explicit commands = [] should yield 0 hook commands, got %v", got)
	}
	if len(cfg.Warnings) != 1 || cfg.Warnings[0] != `unknown config key "default.unknown_option"` {
		t.Errorf("Warnings = %v, want unknown key warning for default.unknown_option", cfg.Warnings)
	}
}

func TestParseAndResolve_LongRunningOverrides(t *testing.T) {
	raw := `
[default]
long_running_after_ms = 5000
long_running_gif = "gifs/default_long.gif"

[[commands]]
name = "go"
subcommands = ["test"]
long_running_after_ms = 2000
long_running_gif = "gifs/test_long.gif"

[[commands]]
name = "go"
subcommands = ["build"]
long_running_after_ms = 0
`
	cfg, err := Parse([]byte(raw), "/cfg")
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	goTest := cfg.Resolve("go", []string{"test"})
	if goTest.Timing.LongRunningAfter != 2*time.Second {
		t.Errorf("go test LongRunningAfter = %v, want 2s", goTest.Timing.LongRunningAfter)
	}
	if goTest.LongRunningGIF != "/cfg/gifs/test_long.gif" {
		t.Errorf("go test LongRunningGIF = %q", goTest.LongRunningGIF)
	}

	goBuild := cfg.Resolve("go", []string{"build"})
	if goBuild.Timing.LongRunningAfter != 0 {
		t.Errorf("go build LongRunningAfter = %v, want 0 (disabled)", goBuild.Timing.LongRunningAfter)
	}
	if goBuild.LongRunningGIF != "/cfg/gifs/default_long.gif" {
		t.Errorf("go build LongRunningGIF = %q, want default", goBuild.LongRunningGIF)
	}
}

func TestParseAndResolve_RendererPrecedenceAndValidation(t *testing.T) {
	raw := `
[default]
renderer = "halfblock"

[[commands]]
name = "go"
renderer = "sixel"

[[commands]]
name = "go"
subcommands = ["test"]
renderer = "kitty"
`
	cfg, err := Parse([]byte(raw), "")
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if got := cfg.Resolve("make", nil).Renderer; got != renderer.ModeHalfBlock {
		t.Errorf("make renderer = %q, want halfblock", got)
	}
	if got := cfg.Resolve("go", []string{"build"}).Renderer; got != renderer.ModeSixel {
		t.Errorf("go build renderer = %q, want sixel", got)
	}
	if got := cfg.Resolve("go", []string{"test"}).Renderer; got != renderer.ModeKitty {
		t.Errorf("go test renderer = %q, want kitty", got)
	}

	if _, err := Parse([]byte("[default]\nrenderer = \"bogus\"\n"), ""); err == nil {
		t.Fatal("expected error for invalid default.renderer, got nil")
	}
}
