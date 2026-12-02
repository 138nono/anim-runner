package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/138nono/anim-runner/internal/animation"
	"github.com/138nono/anim-runner/internal/config"
	"github.com/138nono/anim-runner/internal/runner"
	"github.com/138nono/anim-runner/internal/shell"
)

const version = "0.2.0"

type cliConfig struct {
	configPath  string
	runningGIF  string
	successGIF  string
	failureGIF  string
	heightRows  int
	heightSet   bool
	noAnim      bool
	hookMode    bool
	showVersion bool
	command     string
	cmdArgs     []string
}

func parseCLI(args []string, stderr io.Writer) (cliConfig, error) {
	var cfg cliConfig

	fs := flag.NewFlagSet("anim-runner", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&cfg.configPath, "config", "", "path to config.toml (default: $XDG_CONFIG_HOME/anim-runner/config.toml)")
	fs.StringVar(&cfg.runningGIF, "running-gif", "", "path to custom GIF for running state")
	fs.StringVar(&cfg.successGIF, "success-gif", "", "path to custom GIF for success state")
	fs.StringVar(&cfg.failureGIF, "failure-gif", "", "path to custom GIF for failure state")
	fs.IntVar(&cfg.heightRows, "height", animation.DefaultTargetRows, "animation height in terminal rows")
	fs.BoolVar(&cfg.noAnim, "no-anim", false, "disable animation and run in passthrough mode")
	fs.BoolVar(&cfg.hookMode, "hook", false, "run in shell-hook mode (only animate configured commands/subcommands)")
	fs.BoolVar(&cfg.showVersion, "version", false, "print anim-runner version and exit")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "Usage:")
		_, _ = fmt.Fprintln(stderr, "  anim-runner [flags] -- <command> [args...]")
		_, _ = fmt.Fprintln(stderr, "  anim-runner init <bash|zsh> [--config <path>] [--bin <path>]")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		return cliConfig{}, err
	}

	fs.Visit(func(f *flag.Flag) {
		if f.Name == "height" {
			cfg.heightSet = true
		}
	})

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
	fs.StringVar(&binPath, "bin", "anim-runner", "anim-runner binary name or absolute path used in hooks")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "Usage: anim-runner init <bash|zsh> [--config <path>] [--bin <path>]")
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
		_, _ = fmt.Fprintln(stderr, "anim-runner init: missing shell argument (bash or zsh)")
		return 2
	}

	sh, err := shell.ParseShell(shellArg)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "anim-runner init: %v\n", err)
		return 2
	}

	cfg, err := config.Load(configPath)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "anim-runner init: %v\n", err)
		return 1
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
	if len(args) > 0 && args[0] == "init" {
		return runInitSubcommand(args[1:], stdout, stderr)
	}

	cliCfg, err := parseCLI(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		_, _ = fmt.Fprintf(stderr, "anim-runner: %v\n", err)
		return 2
	}

	if cliCfg.showVersion {
		_, _ = fmt.Fprintf(stdout, "anim-runner %s\n", version)
		return 0
	}

	appCfg, err := config.Load(cliCfg.configPath)
	if err != nil {
		if cliCfg.configPath != "" && !cliCfg.hookMode {
			_, _ = fmt.Fprintf(stderr, "anim-runner: %v\n", err)
			return 2
		}
		// Never block wrapped command execution due to a broken config file.
		_, _ = fmt.Fprintf(stderr, "anim-runner: warning: %v (falling back to defaults)\n", err)
		if cliCfg.hookMode {
			return runner.RunPassthrough(context.Background(), cliCfg.command, cliCfg.cmdArgs, runner.PassthroughIO{
				Stdin:  os.Stdin,
				Stdout: stdout,
				Stderr: stderr,
			})
		}
		appCfg = config.DefaultConfig()
	}

	resolved := appCfg.Resolve(cliCfg.command, cliCfg.cmdArgs)
	runOpts := mergeOptions(cliCfg, resolved, stdout, stderr)
	return runner.Run(context.Background(), runOpts)
}

func mergeOptions(cliCfg cliConfig, resolved config.Resolved, stdout, stderr io.Writer) runner.Options {
	forcePassthrough := cliCfg.noAnim || resolved.Passthrough
	if cliCfg.hookMode && !resolved.Matched {
		forcePassthrough = true
	}

	height := resolved.Height
	if cliCfg.heightSet {
		height = cliCfg.heightRows
	}

	runningGIF := resolved.RunningGIF
	if cliCfg.runningGIF != "" {
		runningGIF = cliCfg.runningGIF
	}
	successGIF := resolved.SuccessGIF
	if cliCfg.successGIF != "" {
		successGIF = cliCfg.successGIF
	}
	failureGIF := resolved.FailureGIF
	if cliCfg.failureGIF != "" {
		failureGIF = cliCfg.failureGIF
	}

	return runner.Options{
		Command:          cliCfg.command,
		Args:             cliCfg.cmdArgs,
		ForcePassthrough: forcePassthrough,
		HeightRows:       height,
		RunningGIFPath:   runningGIF,
		SuccessGIFPath:   successGIF,
		FailureGIFPath:   failureGIF,
		Timing:           resolved.Timing,
		UseCustomTiming:  true,
		IO: runner.PassthroughIO{
			Stdin:  os.Stdin,
			Stdout: stdout,
			Stderr: stderr,
		},
	}
}

func main() {
	os.Exit(runMain(os.Args[1:], os.Stdout, os.Stderr))
}
