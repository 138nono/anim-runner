package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/138nono/anim-runner/internal/renderer"
	"github.com/138nono/anim-runner/internal/terminal"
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

func TestParseAndResolve_LogRulesMergeAndValidation(t *testing.T) {
	raw := `
[[log_rules]]
name = "warn"
pattern = "WARN"
ignore_case = true
label = "Warning"
priority = 10
gif = "gifs/warn.gif"

[[commands]]
name = "go"
subcommands = ["test"]

  [[commands.log_rules]]
  name = "warn"
  pattern = "WARN"
  label = "Go Test Warn"
  priority = 15
  gif = "gifs/go_warn.gif"

  [[commands.log_rules]]
  name = "fail"
  pattern = "^--- FAIL:"
  regex = true
  label = "Test Failed"
  priority = 20
`
	cfg, err := Parse([]byte(raw), "/cfg")
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	// Unmatched command inherits global log_rules.
	other := cfg.Resolve("make", nil)
	if len(other.LogRules) != 1 || other.LogRules[0].GIFPath != "/cfg/gifs/warn.gif" {
		t.Fatalf("make LogRules = %+v", other.LogRules)
	}

	// `go test` overrides "warn" by name and appends "fail".
	goTest := cfg.Resolve("go", []string{"test"})
	if len(goTest.LogRules) != 2 {
		t.Fatalf("go test len(LogRules) = %d, want 2", len(goTest.LogRules))
	}
	if goTest.LogRules[0].Label != "Go Test Warn" || goTest.LogRules[0].GIFPath != "/cfg/gifs/go_warn.gif" || goTest.LogRules[0].Priority != 15 {
		t.Errorf("overridden warn rule = %+v", goTest.LogRules[0])
	}
	if goTest.LogRules[1].Name != "fail" || !goTest.LogRules[1].Regex || goTest.LogRules[1].Priority != 20 {
		t.Errorf("appended fail rule = %+v", goTest.LogRules[1])
	}

	// Invalid regex or empty pattern must fail at Parse time.
	if _, err := Parse([]byte("[[log_rules]]\nname = \"bad\"\npattern = \"[unclosed\"\nregex = true\n"), ""); err == nil {
		t.Fatal("expected error for invalid log_rules regex")
	}
	if _, err := Parse([]byte("[[log_rules]]\nname = \"empty\"\npattern = \"\"\n"), ""); err == nil {
		t.Fatal("expected error for empty log_rules pattern")
	}

	// 3-level merge (global -> command-wide -> subcommand) and ~/ path expansion.
	raw3 := `
[[log_rules]]
name = "stage"
pattern = "init"
label = "Global"
gif = "~/gifs/global.gif"

[[commands]]
name = "go"
  [[commands.log_rules]]
  name = "stage"
  pattern = "compile"
  label = "GoCmd"
  gif = "~/gifs/go.gif"

[[commands]]
name = "go"
subcommands = ["test"]
  [[commands.log_rules]]
  name = "stage"
  pattern = "RUN"
  label = "GoTest"
  gif = "~/gifs/go_test.gif"
`
	cfg3, err := Parse([]byte(raw3), "/cfg")
	if err != nil {
		t.Fatalf("Parse(3-level) error = %v", err)
	}
	cfg3.homeDir = "/home/tester"

	goBuild := cfg3.Resolve("go", []string{"build"})
	if len(goBuild.LogRules) != 1 || goBuild.LogRules[0].Label != "GoCmd" || goBuild.LogRules[0].GIFPath != "/home/tester/gifs/go.gif" {
		t.Errorf("go build 2nd-level override = %+v", goBuild.LogRules)
	}
	goTest3 := cfg3.Resolve("go", []string{"test"})
	if len(goTest3.LogRules) != 1 || goTest3.LogRules[0].Label != "GoTest" || goTest3.LogRules[0].GIFPath != "/home/tester/gifs/go_test.gif" {
		t.Errorf("go test 3rd-level override = %+v", goTest3.LogRules)
	}
}

func TestParseAndResolve_Notifications(t *testing.T) {
	// Default config must have notifications strictly opt-in (disabled).
	def := DefaultConfig().Resolve("go", []string{"build"})
	if def.Notify.Enabled {
		t.Errorf("default Notify.Enabled = true, want false")
	}
	if def.Notify.Protocol != terminal.NotifyAuto {
		t.Errorf("default Notify.Protocol = %q, want auto", def.Notify.Protocol)
	}
	if !def.Notify.OnComplete || def.Notify.OnLongRunning || def.Notify.MinDuration != 0 {
		t.Errorf("unexpected default Notify settings: %+v", def.Notify)
	}

	raw := `
[default]
notify = true
notify_protocol = "osc9"
notify_on_complete = true
notify_on_long_running = true
notify_min_duration_ms = 10000

[[log_rules]]
name = "fail"
pattern = "FAIL"
notify = true

[[commands]]
name = "go"
subcommands = ["test"]
notify_protocol = "osc99"
notify_min_duration_ms = 3000

[[commands]]
name = "go"
subcommands = ["vet"]
notify = false
notify_on_long_running = false
`
	cfg, err := Parse([]byte(raw), "")
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	makeRes := cfg.Resolve("make", nil)
	if !makeRes.Notify.Enabled || makeRes.Notify.Protocol != terminal.NotifyOSC9 ||
		!makeRes.Notify.OnComplete || !makeRes.Notify.OnLongRunning ||
		makeRes.Notify.MinDuration != 10*time.Second {
		t.Errorf("make inherited Notify = %+v", makeRes.Notify)
	}
	if len(makeRes.LogRules) != 1 || !makeRes.LogRules[0].Notify {
		t.Errorf("make LogRules Notify not preserved: %+v", makeRes.LogRules)
	}

	goTest := cfg.Resolve("go", []string{"test"})
	if !goTest.Notify.Enabled || goTest.Notify.Protocol != terminal.NotifyOSC99 || goTest.Notify.MinDuration != 3*time.Second {
		t.Errorf("go test overridden Notify = %+v", goTest.Notify)
	}

	goVet := cfg.Resolve("go", []string{"vet"})
	if goVet.Notify.Enabled || goVet.Notify.OnLongRunning || !goVet.Notify.CommandDisabled {
		t.Errorf("go vet disabled Notify = %+v", goVet.Notify)
	}

	// Negative notify_min_duration_ms clamps to 0 and emits a Parse warning.
	negCfg, err := Parse([]byte(`
[default]
notify_min_duration_ms = -500
[[commands]]
name = "go"
notify_min_duration_ms = -100
`), "")
	if err != nil {
		t.Fatalf("Parse(negative notify_min_duration_ms) error = %v", err)
	}
	if len(negCfg.Warnings) != 2 {
		t.Errorf("expected 2 warnings for negative notify_min_duration_ms, got %v", negCfg.Warnings)
	}
	if got := negCfg.Resolve("go", nil).Notify.MinDuration; got != 0 {
		t.Errorf("clamped MinDuration = %v, want 0", got)
	}

	// Invalid notify_protocol must return a Parse error.
	if _, err := Parse([]byte("[default]\nnotify_protocol = \"bogus\"\n"), ""); err == nil {
		t.Fatal("expected error for invalid default.notify_protocol")
	}
	if _, err := Parse([]byte("[[commands]]\nname = \"go\"\nnotify_protocol = \"bogus\"\n"), ""); err == nil {
		t.Fatal("expected error for invalid commands[0].notify_protocol")
	}
}

func TestParseAndResolve_GlobalValueFlags(t *testing.T) {
	raw := `
[global_value_flags]
mycli = ["-e", "--env", "--config"]
docker = ["--custom-flag"]

[[commands]]
name = "git"
subcommands = ["status", "push"]
running_gif = "gifs/git.gif"

[[commands]]
name = "docker"
subcommands = ["build"]
running_gif = "gifs/docker_build.gif"

[[commands]]
name = "docker"
subcommands = ["exec"]
passthrough = true

[[commands]]
name = "kubectl"
subcommands = ["apply"]
running_gif = "gifs/k8s.gif"

[[commands]]
name = "make"
subcommands = ["test"]
running_gif = "gifs/make_test.gif"

[[commands]]
name = "terraform"
subcommands = ["plan"]
running_gif = "gifs/tf.gif"

[[commands]]
name = "npm"
subcommands = ["test"]
running_gif = "gifs/npm.gif"

[[commands]]
name = "pnpm"
subcommands = ["build"]
running_gif = "gifs/pnpm.gif"

[[commands]]
name = "yarn"
subcommands = ["build"]
running_gif = "gifs/yarn.gif"

[[commands]]
name = "systemctl"
subcommands = ["status"]
running_gif = "gifs/systemctl.gif"

[[commands]]
name = "mycli"
subcommands = ["deploy"]
running_gif = "gifs/deploy.gif"

[[commands]]
name = "rulecli"
subcommands = ["run"]
global_value_flags = ["-p", "--profile"]
running_gif = "gifs/rulecli.gif"

[[commands]]
name = "widecli"
global_value_flags = ["--workspace"]
running_gif = "gifs/wide.gif"

[[commands]]
name = "widecli"
subcommands = ["deploy"]
running_gif = "gifs/wide_deploy.gif"
`
	cfg, err := Parse([]byte(raw), "/cfg")
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	tests := []struct {
		name            string
		cmd             string
		args            []string
		wantMatched     bool
		wantPassthrough bool
		wantRunningGIF  string
	}{
		{
			name:           "git -C path status",
			cmd:            "git",
			args:           []string{"-C", "/path/to/repo", "status"},
			wantMatched:    true,
			wantRunningGIF: "/cfg/gifs/git.gif",
		},
		{
			name:           "git attached -C/path status",
			cmd:            "git",
			args:           []string{"-C/path/to/repo", "status"},
			wantMatched:    true,
			wantRunningGIF: "/cfg/gifs/git.gif",
		},
		{
			name:           "git bundled short flags -pC path status",
			cmd:            "git",
			args:           []string{"-pC", "/path/to/repo", "status"},
			wantMatched:    true,
			wantRunningGIF: "/cfg/gifs/git.gif",
		},
		{
			name:           "git multiple global value and inline flags",
			cmd:            "git",
			args:           []string{"--no-pager", "-c", "core.autocrlf=false", "--git-dir", "/tmp/.git", "--work-tree=/tmp/wt", "push"},
			wantMatched:    true,
			wantRunningGIF: "/cfg/gifs/git.gif",
		},
		{
			name:        "git dangling value flag does not panic or match",
			cmd:         "git",
			args:        []string{"-C"},
			wantMatched: false,
		},
		{
			name:        "git double dash stops subcommand scan",
			cmd:         "git",
			args:        []string{"-C", "/repo", "--", "status"},
			wantMatched: false,
		},
		{
			name:           "docker --context prod build",
			cmd:            "docker",
			args:           []string{"--context", "prod", "build", "."},
			wantMatched:    true,
			wantRunningGIF: "/cfg/gifs/docker_build.gif",
		},
		{
			name:           "docker inline --context=prod build",
			cmd:            "docker",
			args:           []string{"--context=prod", "build", "."},
			wantMatched:    true,
			wantRunningGIF: "/cfg/gifs/docker_build.gif",
		},
		{
			name:            "docker -H host -c prod exec triggers passthrough",
			cmd:             "docker",
			args:            []string{"-H", "tcp://127.0.0.1:2375", "-c", "prod", "exec", "-it", "app", "bash"},
			wantMatched:     true,
			wantPassthrough: true,
		},
		{
			name:           "docker top-level custom flag extends built-ins",
			cmd:            "docker",
			args:           []string{"--context", "prod", "--custom-flag", "val", "build", "."},
			wantMatched:    true,
			wantRunningGIF: "/cfg/gifs/docker_build.gif",
		},
		{
			name:           "kubectl -n prod --context gke apply",
			cmd:            "kubectl",
			args:           []string{"-n", "prod", "--context", "gke", "apply", "-f", "deploy.yaml"},
			wantMatched:    true,
			wantRunningGIF: "/cfg/gifs/k8s.gif",
		},
		{
			name:           "make -C subdir -f Makefile.ci test",
			cmd:            "make",
			args:           []string{"-C", "./subdir", "-f", "Makefile.ci", "test"},
			wantMatched:    true,
			wantRunningGIF: "/cfg/gifs/make_test.gif",
		},
		{
			name:           "make optional-arg -j does not swallow target",
			cmd:            "make",
			args:           []string{"-j", "test"},
			wantMatched:    true,
			wantRunningGIF: "/cfg/gifs/make_test.gif",
		},
		{
			name:           "terraform -chdir ./infra plan",
			cmd:            "terraform",
			args:           []string{"-chdir", "./infra", "plan"},
			wantMatched:    true,
			wantRunningGIF: "/cfg/gifs/tf.gif",
		},
		{
			name:           "terraform -chdir=./infra plan",
			cmd:            "terraform",
			args:           []string{"-chdir=./infra", "plan"},
			wantMatched:    true,
			wantRunningGIF: "/cfg/gifs/tf.gif",
		},
		{
			name:           "npm --prefix ./web test",
			cmd:            "npm",
			args:           []string{"--prefix", "./web", "test"},
			wantMatched:    true,
			wantRunningGIF: "/cfg/gifs/npm.gif",
		},
		{
			name:           "pnpm -C ./apps/web build",
			cmd:            "pnpm",
			args:           []string{"-C", "./apps/web", "build"},
			wantMatched:    true,
			wantRunningGIF: "/cfg/gifs/pnpm.gif",
		},
		{
			name:           "yarn --cwd ./web build",
			cmd:            "yarn",
			args:           []string{"--cwd", "./web", "build"},
			wantMatched:    true,
			wantRunningGIF: "/cfg/gifs/yarn.gif",
		},
		{
			name:           "systemctl -n 20 -o json status",
			cmd:            "systemctl",
			args:           []string{"-n", "20", "-o", "json", "status", "nginx"},
			wantMatched:    true,
			wantRunningGIF: "/cfg/gifs/systemctl.gif",
		},
		{
			name:           "custom top-level global_value_flags matches deploy",
			cmd:            "mycli",
			args:           []string{"-e", "prod", "--config", "app.yaml", "deploy"},
			wantMatched:    true,
			wantRunningGIF: "/cfg/gifs/deploy.gif",
		},
		{
			name:        "custom top-level global_value_flags does not match unrelated subcommand",
			cmd:         "mycli",
			args:        []string{"--env", "prod", "version"},
			wantMatched: false,
		},
		{
			name:           "per-rule global_value_flags on subcommand rule",
			cmd:            "rulecli",
			args:           []string{"--profile", "staging", "run"},
			wantMatched:    true,
			wantRunningGIF: "/cfg/gifs/rulecli.gif",
		},
		{
			name:           "command-wide global_value_flags propagates to subcommand rule",
			cmd:            "widecli",
			args:           []string{"--workspace", "prod", "deploy"},
			wantMatched:    true,
			wantRunningGIF: "/cfg/gifs/wide_deploy.gif",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := cfg.Resolve(tc.cmd, tc.args)
			if res.Matched != tc.wantMatched {
				t.Errorf("Resolve(%q, %v).Matched = %v, want %v", tc.cmd, tc.args, res.Matched, tc.wantMatched)
			}
			if res.Passthrough != tc.wantPassthrough {
				t.Errorf("Resolve(%q, %v).Passthrough = %v, want %v", tc.cmd, tc.args, res.Passthrough, tc.wantPassthrough)
			}
			if tc.wantRunningGIF != "" && res.RunningGIF != tc.wantRunningGIF {
				t.Errorf("Resolve(%q, %v).RunningGIF = %q, want %q", tc.cmd, tc.args, res.RunningGIF, tc.wantRunningGIF)
			}
		})
	}

	// Validation errors for malformed global_value_flags.
	invalidConfigs := []string{
		"[global_value_flags]\nmycli = [\"context\"]\n",
		"[global_value_flags]\nmycli = [\"-\"]\n",
		"[global_value_flags]\nmycli = [\"--\"]\n",
		"[global_value_flags]\nmycli = [\"--context=prod\"]\n",
		"[global_value_flags]\nmycli = [\"--foo bar\"]\n",
		"[global_value_flags]\n\"\" = [\"-c\"]\n",
		"[[commands]]\nname = \"mycli\"\nglobal_value_flags = [\"bad\"]\n",
	}
	for _, bad := range invalidConfigs {
		if _, err := Parse([]byte(bad), ""); err == nil {
			t.Errorf("expected Parse error for invalid global_value_flags config:\n%s", bad)
		}
	}
}

func TestNormalizeCommandNameForOS_Windows(t *testing.T) {
	tests := []struct {
		in   string
		goos string
		want string
	}{
		{in: `C:\Program Files\Go\bin\go.exe`, goos: "windows", want: "go"},
		{in: `C:\Program Files\nodejs\NPM.CMD`, goos: "windows", want: "npm"},
		{in: `tools/build.BAT`, goos: "windows", want: "build"},
		{in: `go`, goos: "windows", want: "go"},
		{in: `/usr/local/bin/Go`, goos: "linux", want: "Go"},
	}
	for _, tc := range tests {
		if got := normalizeCommandNameForOS(tc.in, tc.goos); got != tc.want {
			t.Errorf("normalizeCommandNameForOS(%q, %q) = %q, want %q", tc.in, tc.goos, got, tc.want)
		}
	}
}

func TestCheckGIFPaths(t *testing.T) {
	dir := t.TempDir()
	okGIF := filepath.Join(dir, "ok.gif")
	if err := os.WriteFile(okGIF, []byte("GIF89a"), 0o600); err != nil {
		t.Fatalf("write ok.gif: %v", err)
	}
	subDir := filepath.Join(dir, "adir")
	if err := os.Mkdir(subDir, 0o755); err != nil {
		t.Fatalf("mkdir adir: %v", err)
	}

	raw := `
[default]
running_gif = "ok.gif"
failure_gif = "missing_fail.gif"

[[log_rules]]
name = "warn"
pattern = "WARN"
gif = "adir"

[[commands]]
name = "go"
subcommands = ["test"]
success_gif = "missing_go_ok.gif"
`
	cfg, err := Parse([]byte(raw), dir)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	issues := cfg.CheckGIFPaths()
	if len(issues) != 3 {
		t.Fatalf("CheckGIFPaths() returned %d issues (%v), want 3", len(issues), issues)
	}
}

func TestLoad_RejectsDirectoryAndOversizedFile(t *testing.T) {
	dir := t.TempDir()
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "directory") {
		t.Fatalf("Load(dir) error = %v, want directory error", err)
	}

	hugePath := filepath.Join(dir, "huge.toml")
	f, err := os.Create(hugePath)
	if err != nil {
		t.Fatalf("create huge.toml: %v", err)
	}
	if err := f.Truncate(MaxConfigBytes + 1); err != nil {
		_ = f.Close()
		t.Fatalf("truncate huge.toml: %v", err)
	}
	_ = f.Close()

	if _, err := Load(hugePath); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("Load(huge.toml) error = %v, want size limit error", err)
	}

	// Direct Parse() calls must also enforce MaxConfigBytes and MaxConfigNestingDepth.
	oversized := bytes.Repeat([]byte(" "), MaxConfigBytes+1)
	if _, err := Parse(oversized, dir); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("Parse(oversized) error = %v, want size limit error", err)
	}

	var deepTOML strings.Builder
	deepTOML.WriteString("a = ")
	for i := 0; i < MaxConfigNestingDepth+5; i++ {
		deepTOML.WriteString("{a=")
	}
	deepTOML.WriteByte('1')
	for i := 0; i < MaxConfigNestingDepth+5; i++ {
		deepTOML.WriteByte('}')
	}
	if _, err := Parse([]byte(deepTOML.String()), dir); err == nil || !strings.Contains(err.Error(), "nesting depth") {
		t.Fatalf("Parse(deeply nested inline table) error = %v, want nesting depth error", err)
	}

	// Braces/brackets inside comments and string literals must not trigger false positives.
	manyCommentAndRegexBraces := strings.Repeat("# {{{[[[\n", MaxConfigNestingDepth+10) +
		"[[log_rules]]\nname = \"re\"\npattern = \"" + strings.Repeat("\\\\[", MaxConfigNestingDepth+5) + "\"\n"
	if _, err := Parse([]byte(manyCommentAndRegexBraces), dir); err != nil {
		t.Fatalf("Parse(braces in comments and strings) unexpected error: %v", err)
	}
}
