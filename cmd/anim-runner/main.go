package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/138nono/anim-runner/internal/animation"
	"github.com/138nono/anim-runner/internal/runner"
	"github.com/138nono/anim-runner/internal/state"
)

const version = "0.1.0-mvp"

type cliConfig struct {
	runningGIF  string
	successGIF  string
	failureGIF  string
	heightRows  int
	noAnim      bool
	showVersion bool
	command     string
	cmdArgs     []string
}

func parseCLI(args []string, stderr io.Writer) (cliConfig, error) {
	var cfg cliConfig

	fs := flag.NewFlagSet("anim-runner", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&cfg.runningGIF, "running-gif", "", "path to custom GIF for running state")
	fs.StringVar(&cfg.successGIF, "success-gif", "", "path to custom GIF for success state")
	fs.StringVar(&cfg.failureGIF, "failure-gif", "", "path to custom GIF for failure state")
	fs.IntVar(&cfg.heightRows, "height", animation.DefaultTargetRows, "animation height in terminal rows")
	fs.BoolVar(&cfg.noAnim, "no-anim", false, "disable animation and run in passthrough mode")
	fs.BoolVar(&cfg.showVersion, "version", false, "print anim-runner version and exit")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "Usage: anim-runner [flags] -- <command> [args...]")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		return cliConfig{}, err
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

func runMain(args []string, stdout, stderr io.Writer) int {
	cfg, err := parseCLI(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		_, _ = fmt.Fprintf(stderr, "anim-runner: %v\n", err)
		return 2
	}

	if cfg.showVersion {
		_, _ = fmt.Fprintf(stdout, "anim-runner %s\n", version)
		return 0
	}

	return runner.Run(context.Background(), runner.Options{
		Command:          cfg.command,
		Args:             cfg.cmdArgs,
		ForcePassthrough: cfg.noAnim,
		HeightRows:       cfg.heightRows,
		RunningGIFPath:   cfg.runningGIF,
		SuccessGIFPath:   cfg.successGIF,
		FailureGIFPath:   cfg.failureGIF,
		Timing:           state.DefaultTiming(),
		IO: runner.PassthroughIO{
			Stdin:  os.Stdin,
			Stdout: stdout,
			Stderr: stderr,
		},
	})
}

func main() {
	os.Exit(runMain(os.Args[1:], os.Stdout, os.Stderr))
}
