package runner

import (
	"context"
	"os"

	"github.com/138nono/anim-runner/assets"
	"github.com/138nono/anim-runner/internal/animation"
	"github.com/138nono/anim-runner/internal/renderer"
	"github.com/138nono/anim-runner/internal/state"
	"github.com/138nono/anim-runner/internal/terminal"
)

// Options controls a single anim-runner execution.
type Options struct {
	Command          string
	Args             []string
	ForcePassthrough bool
	ForceManaged     bool
	HeightRows       int
	RunningGIFPath   string
	SuccessGIFPath   string
	FailureGIFPath   string
	Timing           state.Timing
	UseCustomTiming  bool
	IO               PassthroughIO
	LookupEnv        func(string) (string, bool)
}

// Run selects Managed or Passthrough Mode and executes the target command,
// returning the child's exact exit code.
func Run(ctx context.Context, opts Options) int {
	stdoutFD := os.Stdout.Fd()
	stderrFD := os.Stderr.Fd()

	mode := SelectMode(ModeInput{
		Command:          opts.Command,
		ForcePassthrough: opts.ForcePassthrough,
		ForceManaged:     opts.ForceManaged,
		StdoutIsTTY:      terminal.IsTerminal(stdoutFD),
		StderrIsTTY:      terminal.IsTerminal(stderrFD),
		LookupEnv:        opts.LookupEnv,
	})

	if mode == ModePassthrough {
		return RunPassthrough(ctx, opts.Command, opts.Args, opts.IO)
	}

	anims, err := loadAnimations(opts)
	if err != nil {
		// Renderer/GIF failure must never block child execution.
		return RunPassthrough(ctx, opts.Command, opts.Args, opts.IO)
	}

	timing := opts.Timing
	if !opts.UseCustomTiming && timing.MinRunning == 0 && timing.FinalDisplay == 0 {
		timing = state.DefaultTiming()
	}

	out := opts.IO.Stdout
	if out == nil {
		out = os.Stdout
	}

	return RunManaged(ctx, opts.Command, opts.Args, ManagedConfig{
		Out:      out,
		TTYFD:    stdoutFD,
		HasTTYFD: terminal.IsTerminal(stdoutFD),
		Timing:   timing,
		Anims:    anims,
	}, opts.IO)
}

func loadAnimations(opts Options) (Animations, error) {
	animOpts := animation.DefaultOptions()
	if opts.HeightRows > 0 {
		animOpts.TargetRows = opts.HeightRows
	}

	running, err := loadStateAnimation(opts.RunningGIFPath, state.Running, animOpts)
	if err != nil {
		return Animations{}, err
	}
	success, err := loadStateAnimation(opts.SuccessGIFPath, state.Success, animOpts)
	if err != nil {
		return Animations{}, err
	}
	failure, err := loadStateAnimation(opts.FailureGIFPath, state.Failure, animOpts)
	if err != nil {
		return Animations{}, err
	}

	return Animations{
		Running: running,
		Success: success,
		Failure: failure,
	}, nil
}

func loadStateAnimation(customPath string, st state.State, animOpts animation.Options) (*renderer.PrebakedAnimation, error) {
	var seq *animation.Sequence
	var err error
	if customPath != "" {
		seq, err = animation.DecodeFile(customPath, animOpts)
	} else {
		seq, err = animation.DecodeBytes(assets.DefaultGIF(st), animOpts)
	}
	if err != nil {
		return nil, err
	}
	return renderer.Prebake(seq)
}
