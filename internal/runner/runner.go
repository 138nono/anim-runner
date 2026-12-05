package runner

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/138nono/anim-runner/assets"
	"github.com/138nono/anim-runner/internal/animation"
	"github.com/138nono/anim-runner/internal/renderer"
	"github.com/138nono/anim-runner/internal/state"
	"github.com/138nono/anim-runner/internal/terminal"
)

// Options controls a single anim-runner execution.
type Options struct {
	Command            string
	Args               []string
	ForcePassthrough   bool
	ForceManaged       bool
	HeightRows         int
	RunningGIFPath     string
	LongRunningGIFPath string
	SuccessGIFPath     string
	FailureGIFPath     string
	Timing             state.Timing
	UseCustomTiming    bool
	IO                 PassthroughIO
	LookupEnv          func(string) (string, bool)
}

// Run selects Managed or Passthrough Mode and executes the target command,
// returning the child's exact exit code.
func Run(ctx context.Context, opts Options) int {
	return RunResult(ctx, opts).Code
}

// RunResult selects Managed or Passthrough Mode and returns full ExitInfo
// including any terminating signal.
func RunResult(ctx context.Context, opts Options) ExitInfo {
	stdinFD := os.Stdin.Fd()
	stdoutFD := os.Stdout.Fd()
	stderrFD := os.Stderr.Fd()

	mode := SelectMode(ModeInput{
		Command:          opts.Command,
		ForcePassthrough: opts.ForcePassthrough,
		ForceManaged:     opts.ForceManaged,
		StdinIsTTY:       terminal.IsTerminal(stdinFD),
		StdoutIsTTY:      terminal.IsTerminal(stdoutFD),
		StderrIsTTY:      terminal.IsTerminal(stderrFD),
		LookupEnv:        opts.LookupEnv,
	})

	if mode == ModePassthrough {
		return RunPassthroughResult(ctx, opts.Command, opts.Args, opts.IO)
	}

	termW, termH := terminal.DefaultWidth, terminal.DefaultHeight
	hasTTY := terminal.IsTerminal(stdoutFD)
	if hasTTY {
		termW, termH = terminal.Size(stdoutFD)
	}

	warnOut := opts.IO.Stderr
	if warnOut == nil {
		warnOut = os.Stderr
	}

	anims, err := loadAnimations(opts, termH, warnOut)
	if err != nil {
		// Renderer/GIF failure must never block child execution.
		_, _ = fmt.Fprintf(warnOut, "anim-runner: warning: animation unavailable: %v (running in passthrough)\n", err)
		return RunPassthroughResult(ctx, opts.Command, opts.Args, opts.IO)
	}

	timing := opts.Timing
	if !opts.UseCustomTiming && timing.MinRunning == 0 && timing.FinalDisplay == 0 {
		timing = state.DefaultTiming()
	}

	out := opts.IO.Stdout
	if out == nil {
		out = os.Stdout
	}

	return RunManagedResult(ctx, opts.Command, opts.Args, ManagedConfig{
		Out:      out,
		TTYFD:    stdoutFD,
		HasTTYFD: hasTTY,
		Width:    termW,
		Height:   termH,
		Timing:   timing,
		Anims:    anims,
	}, opts.IO)
}

func loadAnimations(opts Options, termHeight int, warnOut io.Writer) (Animations, error) {
	animOpts := animation.DefaultOptions()
	if opts.HeightRows > 0 {
		animOpts.TargetRows = opts.HeightRows
	}
	// Clamp animation height so the footer never exceeds the terminal viewport.
	if maxRows := clampTargetRows(termHeight); animOpts.TargetRows > maxRows {
		animOpts.TargetRows = maxRows
	}

	running, err := loadStateAnimation(opts.RunningGIFPath, state.Running, animOpts, warnOut)
	if err != nil {
		return Animations{}, err
	}
	longRunning, err := loadStateAnimation(opts.LongRunningGIFPath, state.LongRunning, animOpts, warnOut)
	if err != nil {
		return Animations{}, err
	}
	success, err := loadStateAnimation(opts.SuccessGIFPath, state.Success, animOpts, warnOut)
	if err != nil {
		return Animations{}, err
	}
	failure, err := loadStateAnimation(opts.FailureGIFPath, state.Failure, animOpts, warnOut)
	if err != nil {
		return Animations{}, err
	}

	return Animations{
		Running:     running,
		LongRunning: longRunning,
		Success:     success,
		Failure:     failure,
	}, nil
}

func clampTargetRows(termHeight int) int {
	if termHeight <= 0 {
		return animation.DefaultTargetRows
	}
	// Leave at least 4 lines for log output, separator, and pending partial line.
	maxRows := termHeight - 4
	if maxRows < 2 {
		return 2
	}
	return maxRows
}

func loadStateAnimation(customPath string, st state.State, animOpts animation.Options, warnOut io.Writer) (*renderer.PrebakedAnimation, error) {
	if customPath != "" {
		seq, err := animation.DecodeFile(customPath, animOpts)
		if err == nil {
			if pre, perr := renderer.Prebake(seq); perr == nil {
				return pre, nil
			} else {
				err = perr
			}
		}
		if warnOut != nil {
			_, _ = fmt.Fprintf(warnOut, "anim-runner: warning: failed to load %s gif %q: %v (using default)\n", st, customPath, err)
		}
	}

	seq, err := animation.DecodeBytes(assets.DefaultGIF(st), animOpts)
	if err != nil {
		return nil, err
	}
	return renderer.Prebake(seq)
}
