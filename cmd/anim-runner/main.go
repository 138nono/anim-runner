package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/138nono/anim-runner/internal/animation"
	"github.com/138nono/anim-runner/internal/config"
	"github.com/138nono/anim-runner/internal/renderer"
	"github.com/138nono/anim-runner/internal/runner"
	"github.com/138nono/anim-runner/internal/shell"
	"github.com/138nono/anim-runner/internal/terminal"
)

// Build metadata injected via `-ldflags "-X main.version=... -X main.commit=... -X main.date=..."`.
var (
	version = "0.4.1"
	commit  = ""
	date    = ""
)

func formatVersion() string {
	if commit != "" && date != "" {
		return fmt.Sprintf("anim-runner %s (%s, %s)", version, commit, date)
	}
	if commit != "" {
		return fmt.Sprintf("anim-runner %s (%s)", version, commit)
	}
	return fmt.Sprintf("anim-runner %s", version)
}

type cliConfig struct {
	configPath             string
	rendererMode           renderer.Mode
	rendererSet            bool
	runningGIF             string
	longRunningGIF         string
	longRunningAfter       time.Duration
	longRunningAfterSet    bool
	successGIF             string
	failureGIF             string
	heightRows             int
	heightSet              bool
	notify                 bool
	notifySet              bool
	notifyProtocol         terminal.NotifyMode
	notifyProtocolSet      bool
	notifyMinDuration      time.Duration
	notifyMinDurationSet   bool
	notifyOnLongRunning    bool
	notifyOnLongRunningSet bool
	noAnim                 bool
	hookMode               bool
	showVersion            bool
	command                string
	cmdArgs                []string
}

func parseCLI(args []string, stderr io.Writer) (cliConfig, error) {
	var cfg cliConfig

	var rendererRaw string
	var notifyProtoRaw string
	fs := flag.NewFlagSet("anim-runner", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&cfg.configPath, "config", "", "path to config.toml (default: $XDG_CONFIG_HOME/anim-runner/config.toml)")
	fs.StringVar(&rendererRaw, "renderer", "", "graphics renderer backend (auto, halfblock, sixel, kitty)")
	fs.StringVar(&cfg.runningGIF, "running-gif", "", "path to custom GIF for running state")
	fs.StringVar(&cfg.longRunningGIF, "long-running-gif", "", "path to custom GIF for long_running state")
	fs.DurationVar(&cfg.longRunningAfter, "long-running-after", 0, "switch to long_running state after duration (e.g. 5s, 0 to disable)")
	fs.StringVar(&cfg.successGIF, "success-gif", "", "path to custom GIF for success state")
	fs.StringVar(&cfg.failureGIF, "failure-gif", "", "path to custom GIF for failure state")
	fs.IntVar(&cfg.heightRows, "height", animation.DefaultTargetRows, "animation height in terminal rows")
	fs.BoolVar(&cfg.notify, "notify", false, "enable opt-in terminal notification on command completion")
	fs.StringVar(&notifyProtoRaw, "notify-protocol", "", "notification protocol (auto, bell, osc9, osc99, off)")
	fs.DurationVar(&cfg.notifyMinDuration, "notify-min-duration", 0, "minimum command duration before sending completion notification (e.g. 10s)")
	fs.BoolVar(&cfg.notifyOnLongRunning, "notify-on-long-running", false, "also send terminal notification when entering long_running state")
	fs.BoolVar(&cfg.noAnim, "no-anim", false, "disable animation and run in passthrough mode")
	fs.BoolVar(&cfg.hookMode, "hook", false, "run in shell-hook mode (only animate configured commands/subcommands)")
	fs.BoolVar(&cfg.showVersion, "version", false, "print anim-runner version and exit")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "Usage:")
		_, _ = fmt.Fprintln(stderr, "  anim-runner [flags] -- <command> [args...]")
		_, _ = fmt.Fprintln(stderr, "  anim-runner init <bash|zsh|powershell> [--config <path>] [--bin <path>]")
		_, _ = fmt.Fprintln(stderr, "  anim-runner preview [--state <all|running|long_running|success|failure>] [--renderer <auto|halfblock|sixel|kitty>] [--gif <path> | --config <path>] [--height <rows>] [--duration <dur>]")
		_, _ = fmt.Fprintln(stderr, "  anim-runner doctor [--config <path>] [--no-probe]")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		return cliConfig{}, err
	}

	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "renderer":
			cfg.rendererSet = true
		case "height":
			cfg.heightSet = true
		case "long-running-after":
			cfg.longRunningAfterSet = true
		case "notify":
			cfg.notifySet = true
		case "notify-protocol":
			cfg.notifyProtocolSet = true
		case "notify-min-duration":
			cfg.notifyMinDurationSet = true
		case "notify-on-long-running":
			cfg.notifyOnLongRunningSet = true
		}
	})

	if cfg.rendererSet {
		mode, rerr := renderer.ParseMode(rendererRaw)
		if rerr != nil {
			return cliConfig{}, rerr
		}
		cfg.rendererMode = mode
	}
	if cfg.notifyProtocolSet {
		proto, perr := terminal.ParseNotifyMode(notifyProtoRaw)
		if perr != nil {
			return cliConfig{}, perr
		}
		cfg.notifyProtocol = proto
	}

	if cfg.showVersion {
		return cfg, nil
	}

	rest := fs.Args()
	if len(rest) == 0 {
		fs.Usage()
		return cliConfig{}, errors.New("missing command to execute")
	}

	cfg.command = rest[0]
	if len(rest) > 1 {
		cfg.cmdArgs = rest[1:]
	}
	return cfg, nil
}

func runInitSubcommand(args []string, stdout, stderr io.Writer) int {
	var configPath string
	var binPath string

	fs := flag.NewFlagSet("anim-runner init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&configPath, "config", "", "path to config.toml")
	fs.StringVar(&binPath, "bin", "anim-runner", "anim-runner binary name or path used in hooks")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "Usage: anim-runner init <bash|zsh|powershell> [--config <path>] [--bin <path>]")
		fs.PrintDefaults()
	}

	// Allow both `init bash --config ...` and `init --config ... bash`.
	shellArg, flagArgs := splitInitArgs(args)
	if err := fs.Parse(flagArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		_, _ = fmt.Fprintf(stderr, "anim-runner init: %v\n", err)
		return 2
	}
	if shellArg == "" {
		if rest := fs.Args(); len(rest) > 0 {
			shellArg = rest[0]
		}
	}
	if shellArg == "" {
		fs.Usage()
		_, _ = fmt.Fprintln(stderr, "anim-runner init: missing shell argument (bash, zsh, or powershell)")
		return 2
	}

	sh, err := shell.ParseShell(shellArg)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "anim-runner init: %v\n", err)
		return 2
	}

	// Convert relative --config / --bin paths to absolute paths so generated hooks
	// continue to work after changing directories.
	if trimmed := strings.TrimSpace(configPath); trimmed != "" {
		absCfg, absErr := filepath.Abs(trimmed)
		if absErr != nil {
			_, _ = fmt.Fprintf(stderr, "anim-runner init: resolve config path: %v\n", absErr)
			return 1
		}
		configPath = absCfg
	}
	if trimmed := strings.TrimSpace(binPath); trimmed != "" && (strings.ContainsRune(trimmed, os.PathSeparator) || strings.ContainsRune(trimmed, '/')) {
		absBin, absErr := filepath.Abs(trimmed)
		if absErr != nil {
			_, _ = fmt.Fprintf(stderr, "anim-runner init: resolve bin path: %v\n", absErr)
			return 1
		}
		binPath = absBin
	}

	cfg, err := config.Load(configPath)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "anim-runner init: %v\n", err)
		return 1
	}
	for _, w := range cfg.Warnings {
		_, _ = fmt.Fprintf(stderr, "anim-runner init: warning: %s\n", w)
	}

	script, err := shell.GenerateInitScript(shell.Options{
		Shell:      sh,
		Commands:   cfg.HookCommandNames(),
		BinaryPath: binPath,
		ConfigPath: configPath,
	})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "anim-runner init: %v\n", err)
		return 1
	}

	_, _ = io.WriteString(stdout, script)
	return 0
}

func splitInitArgs(args []string) (shellName string, flagArgs []string) {
	if len(args) > 0 && len(args[0]) > 0 && args[0][0] != '-' {
		return args[0], args[1:]
	}
	return "", args
}

func runMain(args []string, stdout, stderr io.Writer) int {
	return runMainResult(args, stdout, stderr).Code
}

func runMainResult(args []string, stdout, stderr io.Writer) runner.ExitInfo {
	if len(args) > 0 {
		switch args[0] {
		case "init":
			return runner.ExitInfo{Code: runInitSubcommand(args[1:], stdout, stderr)}
		case "preview":
			return runPreviewSubcommand(args[1:], stdout, stderr)
		case "doctor":
			return runDoctorSubcommand(args[1:], stdout, stderr)
		}
	}

	cliCfg, err := parseCLI(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return runner.ExitInfo{Code: 0}
		}
		_, _ = fmt.Fprintf(stderr, "anim-runner: %v\n", err)
		return runner.ExitInfo{Code: 2}
	}

	if cliCfg.showVersion {
		_, _ = fmt.Fprintln(stdout, formatVersion())
		return runner.ExitInfo{Code: 0}
	}

	appCfg, err := config.Load(cliCfg.configPath)
	if err != nil {
		if cliCfg.configPath != "" && !cliCfg.hookMode {
			_, _ = fmt.Fprintf(stderr, "anim-runner: %v\n", err)
			return runner.ExitInfo{Code: 2}
		}
		// Never block wrapped command execution due to a broken config file.
		_, _ = fmt.Fprintf(stderr, "anim-runner: warning: %v (falling back to defaults)\n", err)
		if cliCfg.hookMode {
			return runner.RunPassthroughResult(context.Background(), cliCfg.command, cliCfg.cmdArgs, runner.PassthroughIO{
				Stdin:  os.Stdin,
				Stdout: stdout,
				Stderr: stderr,
			})
		}
		appCfg = config.DefaultConfig()
	} else {
		for _, w := range appCfg.Warnings {
			_, _ = fmt.Fprintf(stderr, "anim-runner: warning: %s\n", w)
		}
	}

	resolved := appCfg.Resolve(cliCfg.command, cliCfg.cmdArgs)
	runOpts := mergeOptions(cliCfg, resolved, stdout, stderr)
	return runner.RunResult(context.Background(), runOpts)
}

func mergeOptions(cliCfg cliConfig, resolved config.Resolved, stdout, stderr io.Writer) runner.Options {
	forcePassthrough := cliCfg.noAnim || resolved.Passthrough
	if cliCfg.hookMode && !resolved.Matched {
		forcePassthrough = true
	}

	rendererMode := resolved.Renderer
	if rendererMode == "" {
		rendererMode = renderer.ModeAuto
	}
	if cliCfg.rendererSet {
		rendererMode = cliCfg.rendererMode
	}

	height := resolved.Height
	if cliCfg.heightSet {
		height = cliCfg.heightRows
	}

	runningGIF := resolved.RunningGIF
	if cliCfg.runningGIF != "" {
		runningGIF = cliCfg.runningGIF
	}
	longRunningGIF := resolved.LongRunningGIF
	if cliCfg.longRunningGIF != "" {
		longRunningGIF = cliCfg.longRunningGIF
	}
	successGIF := resolved.SuccessGIF
	if cliCfg.successGIF != "" {
		successGIF = cliCfg.successGIF
	}
	failureGIF := resolved.FailureGIF
	if cliCfg.failureGIF != "" {
		failureGIF = cliCfg.failureGIF
	}

	timing := resolved.Timing
	if cliCfg.longRunningAfterSet {
		timing.LongRunningAfter = max(0, cliCfg.longRunningAfter)
	}

	notifyEnabled := resolved.Notify.Enabled
	if cliCfg.notifySet {
		notifyEnabled = cliCfg.notify
	}
	notifyOnComplete := notifyEnabled && resolved.Notify.OnComplete
	if cliCfg.notifySet && cliCfg.notify {
		notifyOnComplete = true
	}
	notifyOnLongRunning := notifyEnabled && resolved.Notify.OnLongRunning
	if cliCfg.notifyOnLongRunningSet {
		if cliCfg.notifySet && !cliCfg.notify {
			notifyOnLongRunning = false
		} else {
			notifyOnLongRunning = cliCfg.notifyOnLongRunning
		}
	}
	notifyProtocol := resolved.Notify.Protocol
	if notifyProtocol == "" {
		notifyProtocol = terminal.NotifyAuto
	}
	if cliCfg.notifyProtocolSet {
		notifyProtocol = cliCfg.notifyProtocol
	}
	// Explicit --notify=false or command-level notify=false suppresses all notifications
	// including log_rules[].notify unless explicitly re-enabled via CLI flags.
	cliEnableLongRunning := cliCfg.notifyOnLongRunningSet && cliCfg.notifyOnLongRunning
	if (cliCfg.notifySet && !cliCfg.notify) || (!cliCfg.notifySet && !cliEnableLongRunning && resolved.Notify.CommandDisabled) {
		notifyProtocol = terminal.NotifyOff
		notifyOnComplete = false
		notifyOnLongRunning = false
	}
	notifyMinDuration := resolved.Notify.MinDuration
	if cliCfg.notifyMinDurationSet {
		notifyMinDuration = max(0, cliCfg.notifyMinDuration)
	}

	return runner.Options{
		Command:            cliCfg.command,
		Args:               cliCfg.cmdArgs,
		ForcePassthrough:   forcePassthrough,
		RendererMode:       rendererMode,
		HeightRows:         height,
		RunningGIFPath:     runningGIF,
		LongRunningGIFPath: longRunningGIF,
		SuccessGIFPath:     successGIF,
		FailureGIFPath:     failureGIF,
		LogRules:           resolved.LogRules,
		Notify: runner.NotifyConfig{
			Protocol:      notifyProtocol,
			OnComplete:    notifyOnComplete,
			OnLongRunning: notifyOnLongRunning,
			MinDuration:   notifyMinDuration,
		},
		Timing:          timing,
		UseCustomTiming: true,
		IO: runner.PassthroughIO{
			Stdin:  os.Stdin,
			Stdout: stdout,
			Stderr: stderr,
		},
	}
}

func main() {
	res := runMainResult(os.Args[1:], os.Stdout, os.Stderr)
	reraiseSignal(res.Signal)
	os.Exit(res.Code)
}
