package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func testEnvLookup(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func TestDoctor_IDEFallbackShowsEnableImagesHint(t *testing.T) {
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe stdin: %v", err)
	}
	defer func() {
		_ = inR.Close()
		_ = inW.Close()
	}()

	// Use temporary *os.File handles for stdout and stderr so fileDescriptor
	// returns valid FDs matching a full interactive TTY session.
	outFile, err := os.CreateTemp(t.TempDir(), "doctor-out-*")
	if err != nil {
		t.Fatalf("CreateTemp stdout: %v", err)
	}
	defer func() { _ = outFile.Close() }()
	errFile, err := os.CreateTemp(t.TempDir(), "doctor-err-*")
	if err != nil {
		t.Fatalf("CreateTemp stderr: %v", err)
	}
	defer func() { _ = errFile.Close() }()

	probed := false
	res := runDoctorWithDeps(nil, doctorDeps{
		stdin:  inR,
		stdout: outFile,
		stderr: errFile,
		lookupEnv: testEnvLookup(map[string]string{
			"TERM":                  "xterm-256color",
			"TERM_PROGRAM":          "vscode",
			"VSCODE_INJECTION":      "1",
			"SSH_CONNECTION":        "10.0.0.1 54321 10.0.0.2 22",
			"XDG_CONFIG_HOME":       t.TempDir(),
			"TERM_PROGRAM_VERSION":  "1.99.0",
			"COLORTERM":             "truecolor",
			"WT_SESSION":            "inherited-wt",
			"KITTY_WINDOW_ID":       "",
			"GHOSTTY_RESOURCES_DIR": "",
		}),
		homeDir: func() (string, error) { return t.TempDir(), nil },
		isTerminal: func(fd uintptr) bool {
			return fd == inR.Fd() || fd == outFile.Fd() || fd == errFile.Fd()
		},
		termSize: func(uintptr) (int, int) { return 120, 36 },
		cellPixelSize: func(uintptr) (int, int, bool) {
			return 10, 20, true
		},
		probeSixel: func(_, _ uintptr, timeout time.Duration) (bool, os.Signal) {
			probed = true
			if timeout != 200*time.Millisecond {
				t.Errorf("expected SSH DA1 timeout 200ms, got %v", timeout)
			}
			return false, nil
		},
	})

	if res.Code != 0 {
		errBytes, _ := os.ReadFile(errFile.Name())
		t.Fatalf("exit code = %d, want 0 (stderr: %s)", res.Code, string(errBytes))
	}
	if !probed {
		t.Fatalf("expected DA1 probe to run")
	}

	outBytes, err := os.ReadFile(outFile.Name())
	if err != nil {
		t.Fatalf("read stdout file: %v", err)
	}
	out := string(outBytes)

	wantSubstrings := []string{
		"anim-runner doctor",
		"Execution mode:  managed",
		"Size:            120x36 (cols x rows)",
		"Cell pixels:     10x20 px (exact)",
		"SSH_CONNECTION:        (set; redacted)",
		"XDG_CONFIG_HOME:       (set; redacted)",
		"Auto-detected:   halfblock",
		"DA1 probe:       ran (timeout=200ms, sixel=false)",
		"terminal.integrated.enableImages",
		"Effective:       bell (when enabled)",
		"Status:          not found (using built-in defaults)",
	}
	for _, want := range wantSubstrings {
		if !strings.Contains(out, want) {
			t.Errorf("doctor output missing %q\n--- output ---\n%s", want, out)
		}
	}
	if strings.Contains(out, "10.0.0.1") {
		t.Errorf("doctor output leaked SSH_CONNECTION IP address:\n%s", out)
	}
}

func TestDoctor_KittyAndValidConfigWithWarnings(t *testing.T) {
	cfgDir := t.TempDir()
	cfgPath := filepath.Join(cfgDir, "config.toml")
	raw := `
unknown_top_key = true

[default]
renderer = "halfblock"
height = 10
running_gif = "does_not_exist.gif"
notify = true
notify_protocol = "auto"

[[commands]]
name = "go"
subcommands = ["test"]
`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	var stdout, stderr bytes.Buffer
	res := runDoctorWithDeps([]string{"--config", cfgPath}, doctorDeps{
		stdin:  strings.NewReader(""),
		stdout: &stdout,
		stderr: &stderr,
		lookupEnv: testEnvLookup(map[string]string{
			"TERM":            "xterm-kitty",
			"KITTY_WINDOW_ID": "42",
		}),
		homeDir:    func() (string, error) { return cfgDir, nil },
		isTerminal: func(uintptr) bool { return false },
		probeSixel: func(_, _ uintptr, _ time.Duration) (bool, os.Signal) {
			t.Error("probeSixel must not be called for KITTY_WINDOW_ID or non-TTY")
			return false, nil
		},
	})

	if res.Code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr: %s)", res.Code, stderr.String())
	}

	out := stdout.String()
	wantSubstrings := []string{
		"Auto-detected:   kitty",
		"Configured:      halfblock (default.renderer)",
		"Effective:       halfblock",
		`default.renderer is pinned to "halfblock"`,
		"Auto-detected:   osc99",
		"Configured:      enabled (notify=true, protocol=auto)",
		"Status:          valid with 2 warning(s)",
		`unknown config key "unknown_top_key"`,
		"default.running_gif",
	}
	for _, want := range wantSubstrings {
		if !strings.Contains(out, want) {
			t.Errorf("doctor output missing %q\n--- output ---\n%s", want, out)
		}
	}
}

func TestDoctor_MultiplexerAndNoProbe(t *testing.T) {
	var stdout, stderr bytes.Buffer
	res := runDoctorWithDeps([]string{"--no-probe"}, doctorDeps{
		stdin:  strings.NewReader(""),
		stdout: &stdout,
		stderr: &stderr,
		lookupEnv: testEnvLookup(map[string]string{
			"TERM":            "tmux-256color",
			"TMUX":            "/tmp/tmux-1000/default,1,0",
			"XDG_CONFIG_HOME": t.TempDir(),
		}),
		homeDir:    func() (string, error) { return t.TempDir(), nil },
		isTerminal: func(uintptr) bool { return false },
		probeSixel: func(_, _ uintptr, _ time.Duration) (bool, os.Signal) {
			t.Error("probeSixel should not run with --no-probe or TMUX")
			return true, nil
		},
	})

	if res.Code != 0 {
		t.Fatalf("exit code = %d, want 0", res.Code)
	}
	out := stdout.String()
	if !strings.Contains(out, "TMUX is set (terminal multiplexer)") {
		t.Errorf("missing tmux reason:\n%s", out)
	}
	if !strings.Contains(out, "DA1 probe:       skipped (--no-probe specified)") {
		t.Errorf("missing --no-probe skip status:\n%s", out)
	}
	if !strings.Contains(out, "Terminal multiplexers (tmux / screen / zellij)") {
		t.Errorf("missing multiplexer hint:\n%s", out)
	}
}

func TestDoctor_InvalidConfigReturnsExitCode1(t *testing.T) {
	cfgDir := t.TempDir()
	badPath := filepath.Join(cfgDir, "bad.toml")
	if err := os.WriteFile(badPath, []byte("[default]\nrenderer = \"bogus\"\n"), 0o600); err != nil {
		t.Fatalf("write bad config: %v", err)
	}

	var stdout, stderr bytes.Buffer
	res := runDoctorWithDeps([]string{"--config", badPath, "--no-probe"}, doctorDeps{
		stdin:      strings.NewReader(""),
		stdout:     &stdout,
		stderr:     &stderr,
		lookupEnv:  testEnvLookup(map[string]string{"TERM": "xterm-256color"}),
		homeDir:    func() (string, error) { return cfgDir, nil },
		isTerminal: func(uintptr) bool { return false },
	})

	if res.Code != 1 {
		t.Fatalf("exit code = %d, want 1", res.Code)
	}
	out := stdout.String()
	if !strings.Contains(out, "Status:          invalid") {
		t.Errorf("expected invalid config status in output:\n%s", out)
	}
	if !strings.Contains(out, "unknown renderer") {
		t.Errorf("expected parse error details in output:\n%s", out)
	}
}

func TestDoctor_ExplicitMissingConfigReturnsExitCode1(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nonexistent.toml")
	var stdout, stderr bytes.Buffer
	res := runDoctorWithDeps([]string{"--config", missing, "--no-probe"}, doctorDeps{
		stdin:      strings.NewReader(""),
		stdout:     &stdout,
		stderr:     &stderr,
		lookupEnv:  testEnvLookup(nil),
		homeDir:    func() (string, error) { return t.TempDir(), nil },
		isTerminal: func(uintptr) bool { return false },
	})

	if res.Code != 1 {
		t.Fatalf("exit code = %d, want 1", res.Code)
	}
	if !strings.Contains(stdout.String(), "Status:          invalid") {
		t.Errorf("expected invalid config status:\n%s", stdout.String())
	}
}

func TestDoctor_ProbeInterruptedPropagatesSignal(t *testing.T) {
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	defer func() {
		_ = inR.Close()
		_ = inW.Close()
	}()
	outFile, err := os.CreateTemp(t.TempDir(), "doctor-sig-*")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	defer func() { _ = outFile.Close() }()
	errFile, err := os.CreateTemp(t.TempDir(), "doctor-sig-err-*")
	if err != nil {
		t.Fatalf("CreateTemp stderr: %v", err)
	}
	defer func() { _ = errFile.Close() }()

	res := runDoctorWithDeps(nil, doctorDeps{
		stdin:     inR,
		stdout:    outFile,
		stderr:    errFile,
		lookupEnv: testEnvLookup(map[string]string{"TERM": "xterm-256color", "XDG_CONFIG_HOME": t.TempDir()}),
		homeDir:   func() (string, error) { return t.TempDir(), nil },
		isTerminal: func(fd uintptr) bool {
			return fd == inR.Fd() || fd == outFile.Fd() || fd == errFile.Fd()
		},
		termSize:      func(uintptr) (int, int) { return 80, 24 },
		cellPixelSize: func(uintptr) (int, int, bool) { return 9, 18, false },
		probeSixel: func(_, _ uintptr, _ time.Duration) (bool, os.Signal) {
			return false, syscall.SIGINT
		},
	})

	if res.Signal != syscall.SIGINT {
		t.Fatalf("Signal = %v, want SIGINT", res.Signal)
	}
	if res.Code == 0 {
		t.Fatalf("Code = 0 on SIGINT, want non-zero")
	}
}

func TestDoctor_CLIArgumentValidationAndRouting(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := runMain([]string{"doctor", "--help"}, &stdout, &stderr); code != 0 {
		t.Fatalf("doctor --help exit code = %d, want 0", code)
	}
	if !strings.Contains(stderr.String(), "Usage: anim-runner doctor") {
		t.Errorf("missing doctor usage in stderr: %q", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := runMain([]string{"doctor", "unexpected-arg"}, &stdout, &stderr); code != 2 {
		t.Fatalf("doctor unexpected positional arg exit code = %d, want 2", code)
	}

	stdout.Reset()
	stderr.Reset()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if code := runMain([]string{"doctor", "--no-probe"}, &stdout, &stderr); code != 0 {
		t.Fatalf("runMain(doctor --no-probe) exit code = %d, want 0 (stderr: %s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "anim-runner doctor") {
		t.Errorf("runMain(doctor --no-probe) missing header:\n%s", stdout.String())
	}
}

func TestDoctor_StderrNonTTYSkipsProbe(t *testing.T) {
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	defer func() {
		_ = inR.Close()
		_ = inW.Close()
	}()
	outFile, err := os.CreateTemp(t.TempDir(), "doctor-stderr-nontty-*")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	defer func() { _ = outFile.Close() }()

	var stderr bytes.Buffer
	res := runDoctorWithDeps(nil, doctorDeps{
		stdin:     inR,
		stdout:    outFile,
		stderr:    &stderr,
		lookupEnv: testEnvLookup(map[string]string{"TERM": "xterm-256color", "XDG_CONFIG_HOME": t.TempDir()}),
		homeDir:   func() (string, error) { return t.TempDir(), nil },
		isTerminal: func(fd uintptr) bool {
			return fd == inR.Fd() || fd == outFile.Fd()
		},
		termSize:      func(uintptr) (int, int) { return 100, 30 },
		cellPixelSize: func(uintptr) (int, int, bool) { return 9, 18, false },
		probeSixel: func(_, _ uintptr, _ time.Duration) (bool, os.Signal) {
			t.Error("probeSixel must be skipped when stderr is not a TTY (passthrough mode)")
			return true, nil
		},
	})

	if res.Code != 0 {
		t.Fatalf("exit code = %d, want 0", res.Code)
	}
	outBytes, err := os.ReadFile(outFile.Name())
	if err != nil {
		t.Fatalf("read stdout: %v", err)
	}
	out := string(outBytes)
	want := []string{
		"Execution mode:  passthrough (stderr is not a TTY)",
		"Size:            100x30 (cols x rows)",
		"DA1 probe:       skipped (execution mode is passthrough: stderr is not a TTY)",
	}
	for _, s := range want {
		if !strings.Contains(out, s) {
			t.Errorf("missing %q in output:\n%s", s, out)
		}
	}
}

func TestDoctor_StdoutPipedFallsBackToStderrSize(t *testing.T) {
	errFile, err := os.CreateTemp(t.TempDir(), "doctor-pipe-err-*")
	if err != nil {
		t.Fatalf("CreateTemp stderr: %v", err)
	}
	defer func() { _ = errFile.Close() }()

	var stdout bytes.Buffer
	res := runDoctorWithDeps([]string{"--no-probe"}, doctorDeps{
		stdin:      strings.NewReader(""),
		stdout:     &stdout,
		stderr:     errFile,
		lookupEnv:  testEnvLookup(map[string]string{"TERM": "xterm-256color", "XDG_CONFIG_HOME": t.TempDir()}),
		homeDir:    func() (string, error) { return t.TempDir(), nil },
		isTerminal: func(fd uintptr) bool { return fd == errFile.Fd() },
		termSize:   func(uintptr) (int, int) { return 132, 43 },
		cellPixelSize: func(uintptr) (int, int, bool) {
			return 11, 22, true
		},
	})
	if res.Code != 0 {
		t.Fatalf("exit code = %d, want 0", res.Code)
	}
	out := stdout.String()
	if !strings.Contains(out, "Size:            132x43 (cols x rows)") {
		t.Errorf("expected fallback to stderr TTY size:\n%s", out)
	}
	if !strings.Contains(out, "Cell pixels:     11x22 px (exact)") {
		t.Errorf("expected fallback to stderr TTY cell pixels:\n%s", out)
	}
}

func TestDoctor_RedactsSensitiveEnvAndEscapesControlChars(t *testing.T) {
	var stdout, stderr bytes.Buffer
	res := runDoctorWithDeps([]string{"--no-probe"}, doctorDeps{
		stdin:  strings.NewReader(""),
		stdout: &stdout,
		stderr: &stderr,
		lookupEnv: testEnvLookup(map[string]string{
			"TERM":                  "xterm\x1b[31m-256color",
			"TMUX":                  "/tmp/tmux-1000/default,9999,0",
			"GHOSTTY_RESOURCES_DIR": "/home/secretuser/ghostty",
			"SSH_TTY":               "/dev/pts/42",
			"XDG_CONFIG_HOME":       "/home/secretuser/xdg",
			"ANIM_RUNNER_DISABLE":   "1",
			"CI":                    "true",
		}),
		homeDir:    func() (string, error) { return t.TempDir(), nil },
		isTerminal: func(uintptr) bool { return false },
	})
	if res.Code != 0 {
		t.Fatalf("exit code = %d, want 0", res.Code)
	}
	out := stdout.String()

	for _, leaked := range []string{"/tmp/tmux-1000/default", "/home/secretuser/ghostty", "/dev/pts/42", "\x1b[31m"} {
		if strings.Contains(out, leaked) {
			t.Errorf("doctor output leaked sensitive or raw-control string %q:\n%s", leaked, out)
		}
	}
	want := []string{
		`TERM:                  "xterm\x1b[31m-256color"`,
		"TMUX:                  (set; redacted)",
		"GHOSTTY_RESOURCES_DIR: (set; redacted)",
		"SSH_TTY:               (set; redacted)",
		"XDG_CONFIG_HOME:       (set; redacted)",
		"ANIM_RUNNER_DISABLE is set; CI is set",
	}
	for _, s := range want {
		if !strings.Contains(out, s) {
			t.Errorf("missing %q in output:\n%s", s, out)
		}
	}
}

func TestDoctor_PinnedSixelSuppressesHintsAndCountsCommandLogRules(t *testing.T) {
	cfgDir := t.TempDir()
	cfgPath := filepath.Join(cfgDir, "config.toml")
	raw := `
[default]
renderer = "sixel"

[[log_rules]]
name = "global-err"
pattern = "ERROR"

[[commands]]
name = "go"
subcommands = ["test"]

[[commands.log_rules]]
name = "go-fail"
pattern = "FAIL"
`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	var stdout, stderr bytes.Buffer
	res := runDoctorWithDeps([]string{"--config", cfgPath, "--no-probe"}, doctorDeps{
		stdin:  strings.NewReader(""),
		stdout: &stdout,
		stderr: &stderr,
		lookupEnv: testEnvLookup(map[string]string{
			"TERM": "tmux-256color",
			"TMUX": "/tmp/tmux-1000/default,1,0",
		}),
		homeDir:    func() (string, error) { return cfgDir, nil },
		isTerminal: func(uintptr) bool { return false },
	})
	if res.Code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr: %s)", res.Code, stderr.String())
	}
	out := stdout.String()
	if strings.Contains(out, "Hints (Sixel/Kitty):") {
		t.Errorf("unexpected halfblock hints when effective renderer is pinned to sixel:\n%s", out)
	}
	if !strings.Contains(out, "Log rules:       1 global, 1 command-scoped") {
		t.Errorf("expected global and command-scoped log rule counts:\n%s", out)
	}
	if !strings.Contains(out, "Effective:       bell (when enabled)") {
		t.Errorf("expected '(when enabled)' on disabled notification:\n%s", out)
	}
}

func TestDoctor_InvalidConfigWithDumbTermOmitsWhenEnabledOnOff(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.toml")
	var stdout, stderr bytes.Buffer
	res := runDoctorWithDeps([]string{"--config", missing, "--no-probe"}, doctorDeps{
		stdin:      strings.NewReader(""),
		stdout:     &stdout,
		stderr:     &stderr,
		lookupEnv:  testEnvLookup(map[string]string{"TERM": "dumb"}),
		homeDir:    func() (string, error) { return t.TempDir(), nil },
		isTerminal: func(uintptr) bool { return false },
	})
	if res.Code != 1 {
		t.Fatalf("exit code = %d, want 1", res.Code)
	}
	out := stdout.String()
	if strings.Contains(out, "Effective:       off (when enabled)") {
		t.Errorf("must not append '(when enabled)' when effective notification is off:\n%s", out)
	}
	if !strings.Contains(out, "Effective:       off\n") {
		t.Errorf("expected 'Effective:       off' in output:\n%s", out)
	}
}

func TestDoctor_ShortensHomeDirInConfigPathErrorsAndWarnings(t *testing.T) {
	secretHome := filepath.Join(t.TempDir(), "secret-alice-home")
	cfgDir := filepath.Join(secretHome, ".config", "anim-runner")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatalf("mkdir cfgDir: %v", err)
	}
	cfgPath := filepath.Join(cfgDir, "config.toml")
	if err := os.WriteFile(cfgPath, []byte("[default]\nrunning_gif = \"missing.gif\"\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	var stdout, stderr bytes.Buffer
	res := runDoctorWithDeps([]string{"--no-probe"}, doctorDeps{
		stdin:      strings.NewReader(""),
		stdout:     &stdout,
		stderr:     &stderr,
		lookupEnv:  testEnvLookup(map[string]string{"TERM": "xterm-256color"}),
		homeDir:    func() (string, error) { return secretHome, nil },
		isTerminal: func(uintptr) bool { return false },
	})
	if res.Code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr: %s)", res.Code, stderr.String())
	}
	out := stdout.String()
	if strings.Contains(out, "secret-alice-home") {
		t.Fatalf("doctor leaked home directory username in valid/warning output:\n%s", out)
	}
	wantConfigRel := "~" + string(filepath.Separator) + filepath.Join(".config", "anim-runner", "config.toml")
	if !strings.Contains(out, "Path:            "+wantConfigRel) {
		t.Errorf("expected shortened config path %q in output:\n%s", wantConfigRel, out)
	}
	wantWarnGif := "~" + string(filepath.Separator) + filepath.Join(".config", "anim-runner", "missing.gif")
	if !strings.Contains(out, "valid with 1 warning(s)") || !strings.Contains(out, wantWarnGif) {
		t.Errorf("expected shortened warning path %q in output:\n%s", wantWarnGif, out)
	}

	// Also verify invalid/missing explicit config path under homeDir does not leak username.
	stdout.Reset()
	stderr.Reset()
	missingInHome := filepath.Join(secretHome, "missing-custom.toml")
	resErr := runDoctorWithDeps([]string{"--config", missingInHome, "--no-probe"}, doctorDeps{
		stdin:      strings.NewReader(""),
		stdout:     &stdout,
		stderr:     &stderr,
		lookupEnv:  testEnvLookup(map[string]string{"TERM": "xterm-256color"}),
		homeDir:    func() (string, error) { return secretHome, nil },
		isTerminal: func(uintptr) bool { return false },
	})
	if resErr.Code != 1 {
		t.Fatalf("exit code = %d, want 1", resErr.Code)
	}
	errOut := stdout.String()
	if strings.Contains(errOut, "secret-alice-home") {
		t.Fatalf("doctor leaked home directory username in error output:\n%s", errOut)
	}
	wantMissingRel := "~" + string(filepath.Separator) + "missing-custom.toml"
	if !strings.Contains(errOut, "Path:            "+wantMissingRel) {
		t.Errorf("expected shortened error path %q in output:\n%s", wantMissingRel, errOut)
	}
	var errorLine string
	for _, line := range strings.Split(errOut, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "Error:") {
			errorLine = line
			break
		}
	}
	if !strings.Contains(errorLine, wantMissingRel) {
		t.Errorf("expected shortened path %q in Error line %q:\n%s", wantMissingRel, errorLine, errOut)
	}

	// Unit-check boundary rules (Unix, Windows, %q-escaped Windows, root, and prefix collisions).
	unitCases := []struct {
		name string
		in   string
		home string
		want string
	}{
		{
			name: "unix path and quoted warning",
			in:   `default.running_gif ("/home/alice/.config/a.gif"): stat /home/alice/.config/a.gif: no such file`,
			home: "/home/alice/",
			want: `default.running_gif ("~/.config/a.gif"): stat ~/.config/a.gif: no such file`,
		},
		{
			name: "windows raw and %q escaped paths",
			in:   `default.running_gif ("C:\\Users\\alice\\gifs\\a.gif"): CreateFile C:\Users\alice\gifs\a.gif: missing`,
			home: `C:\Users\alice\`,
			want: `default.running_gif ("~\\gifs\\a.gif"): CreateFile ~\gifs\a.gif: missing`,
		},
		{
			name: "does not corrupt sibling prefix or mid-path match",
			in:   `/home/alice2/config.toml and /chroot/home/alice/config.toml`,
			home: "/home/alice",
			want: `/home/alice2/config.toml and /chroot/home/alice/config.toml`,
		},
		{
			name: "ignores root home directories",
			in:   `/etc/anim-runner/config.toml and C:\anim-runner\config.toml`,
			home: "/",
			want: `/etc/anim-runner/config.toml and C:\anim-runner\config.toml`,
		},
		{
			name: "ignores windows drive root",
			in:   `C:\Users\alice\config.toml`,
			home: `C:\`,
			want: `C:\Users\alice\config.toml`,
		},
		{
			name: "windows forward-slash path",
			in:   `default.running_gif ("C:/Users/alice/gifs/a.gif"): open C:/Users/alice/gifs/a.gif: missing`,
			home: `C:\Users\alice\`,
			want: `default.running_gif ("~/gifs/a.gif"): open ~/gifs/a.gif: missing`,
		},
		{
			name: "multiline error message, colon boundary, and exact home match",
			in:   "error:\n/home/alice/config.toml\npath:/home/alice/a.gif\n\"/home/alice\"",
			home: "/home/alice",
			want: "error:\n~/config.toml\npath:~/a.gif\n\"~\"",
		},
	}
	for _, tc := range unitCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shortenDoctorHome(tc.in, tc.home); got != tc.want {
				t.Errorf("shortenDoctorHome(%q, %q) = %q, want %q", tc.in, tc.home, got, tc.want)
			}
		})
	}
}
