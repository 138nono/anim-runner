package runner

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/138nono/anim-runner/assets"
	"github.com/138nono/anim-runner/internal/animation"
	"github.com/138nono/anim-runner/internal/renderer"
	"github.com/138nono/anim-runner/internal/state"
	"github.com/138nono/anim-runner/internal/terminal"
)

// NotifyConfig controls opt-in terminal notifications during Managed Mode.
type NotifyConfig struct {
	Protocol      terminal.NotifyMode
	OnComplete    bool
	OnLongRunning bool
	MinDuration   time.Duration
}

// Options controls a single anim-runner execution.
type Options struct {
	Command            string
	Args               []string
	ForcePassthrough   bool
	ForceManaged       bool
	RendererMode       renderer.Mode
	HeightRows         int
	RunningGIFPath     string
	LongRunningGIFPath string
	SuccessGIFPath     string
	FailureGIFPath     string
	LogRules           []state.TriggerRule
	Notify             NotifyConfig
	Timing             state.Timing
	UseCustomTiming    bool
	IO                 PassthroughIO
	LookupEnv          func(string) (string, bool)
	ProbeSixel         func() bool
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

	inFile := os.Stdin
	if opts.IO.Stdin != nil {
		if f, ok := opts.IO.Stdin.(*os.File); ok {
			inFile = f
		} else {
			inFile = nil
		}
	}
	outFile := os.Stdout
	if opts.IO.Stdout != nil {
		if f, ok := opts.IO.Stdout.(*os.File); ok {
			outFile = f
		} else {
			outFile = nil
		}
	}

	ttyFD := stdoutFD
	hasTTY := false
	termW, termH := terminal.DefaultWidth, terminal.DefaultHeight
	if outFile != nil && terminal.IsTerminal(outFile.Fd()) {
		ttyFD = outFile.Fd()
		hasTTY = true
		termW, termH = terminal.Size(ttyFD)
	}

	warnOut := opts.IO.Stderr
	if warnOut == nil {
		warnOut = os.Stderr
	}

	var logMatcher *state.LogMatcher
	var activeRules []state.TriggerRule
	if len(opts.LogRules) > 0 {
		lm, lmErr := state.NewLogMatcher(opts.LogRules)
		if lmErr != nil {
			_, _ = fmt.Fprintf(warnOut, "anim-runner: warning: invalid log_rules: %v (disabling log triggers)\n", lmErr)
			opts.LogRules = nil
		} else {
			logMatcher = lm
			activeRules = opts.LogRules
		}
	}

	var probeInterrupted os.Signal
	probeSixel := opts.ProbeSixel
	if probeSixel == nil && hasTTY && inFile != nil && terminal.IsTerminal(inFile.Fd()) {
		inFD := inFile.Fd()
		probeTimeout := terminal.DA1TimeoutForEnv(opts.LookupEnv)
		probeSixel = func() bool {
			ok, sig := terminal.ProbeSixel(inFD, ttyFD, probeTimeout)
			if sig != nil {
				probeInterrupted = sig
				return false
			}
			return ok
		}
	}

	concreteRenderer := renderer.ResolveModeWithProbe(opts.RendererMode, opts.LookupEnv, probeSixel)
	if probeInterrupted != nil {
		return ExitInfoFromSignal(probeInterrupted)
	}
	anims, err := loadAnimations(opts, concreteRenderer, ttyFD, hasTTY, termH, warnOut)
	if err != nil && concreteRenderer != renderer.ModeHalfBlock {
		// Fall back to halfblock before giving up to Passthrough Mode.
		_, _ = fmt.Fprintf(warnOut, "anim-runner: warning: %s renderer failed: %v (falling back to halfblock)\n", concreteRenderer, err)
		anims, err = loadAnimations(opts, renderer.ModeHalfBlock, ttyFD, hasTTY, termH, warnOut)
	}
	if err != nil {
		// Renderer/GIF failure must never block child execution.
		_, _ = fmt.Fprintf(warnOut, "anim-runner: warning: animation unavailable: %v (running in passthrough)\n", err)
		return RunPassthroughResult(ctx, opts.Command, opts.Args, opts.IO)
	}

	timing := opts.Timing
	if !opts.UseCustomTiming && timing.MinRunning == 0 && timing.FinalDisplay == 0 && timing.LongRunningAfter == 0 {
		timing = state.DefaultTiming()
	}

	out := opts.IO.Stdout
	if out == nil {
		out = os.Stdout
	}

	notifyCfg := opts.Notify
	if notifyCfg.Protocol != terminal.NotifyOff && hasAnyNotifyTrigger(notifyCfg, activeRules) {
		notifyCfg.Protocol = terminal.ResolveNotifyMode(notifyCfg.Protocol, opts.LookupEnv)
	} else {
		notifyCfg.Protocol = terminal.NotifyOff
	}

	var managedStdin *os.File
	if opts.IO.Stdin == nil {
		if terminal.IsTerminal(stdinFD) {
			managedStdin = os.Stdin
		}
	} else if f, ok := opts.IO.Stdin.(*os.File); ok && f != nil {
		if f != os.Stdin || terminal.IsTerminal(f.Fd()) {
			managedStdin = f
		}
	}

	return RunManagedResult(ctx, opts.Command, opts.Args, ManagedConfig{
		Stdin:      managedStdin,
		Out:        out,
		WarnOut:    warnOut,
		TTYFD:      ttyFD,
		HasTTYFD:   hasTTY,
		Width:      termW,
		Height:     termH,
		Timing:     timing,
		Anims:      anims,
		LogRules:   activeRules,
		LogMatcher: logMatcher,
		Notify:     notifyCfg,
	}, opts.IO)
}

func hasAnyNotifyTrigger(cfg NotifyConfig, rules []state.TriggerRule) bool {
	if cfg.OnComplete || cfg.OnLongRunning {
		return true
	}
	for _, r := range rules {
		if r.Notify {
			return true
		}
	}
	return false
}

// ConfigureAnimationOptions computes pixel and cell scaling parameters for the
// chosen concrete renderer mode.
func ConfigureAnimationOptions(targetRows int, mode renderer.Mode, ttyFD uintptr, hasTTY bool, termHeight int) animation.Options {
	animOpts := animation.DefaultOptions()
	if targetRows > 0 {
		animOpts.TargetRows = targetRows
	}
	if maxRows := terminal.MaxAnimationRows(termHeight, animation.DefaultTargetRows); animOpts.TargetRows > maxRows {
		animOpts.TargetRows = maxRows
	}

	if mode != renderer.ModeSixel && mode != renderer.ModeKitty {
		return animOpts
	}

	cellW, cellH, exact := terminal.DefaultCellPixelWidth, terminal.DefaultCellPixelHeight, false
	if hasTTY {
		cellW, cellH, exact = terminal.CellPixelSize(ttyFD)
	}
	animOpts.CellPixelW = cellW
	animOpts.CellPixelH = cellH

	if mode == renderer.ModeSixel {
		// Sixel renders in 6px vertical bands; floor height below rows*cellH so
		// the final band never touches or scrolls past the bottom row.
		animOpts.PixelHeightBand = 6
		animOpts.PixelHeightMargin = 1
		if !exact {
			// When TIOCGWINSZ pixel size is unavailable (e.g. WSL2 ConPTY 0x0),
			// cap pixel height conservatively for small-font terminals (~12px/row).
			animOpts.MaxPixelHPerRow = 12
		}
	}
	return animOpts
}

func loadAnimations(opts Options, mode renderer.Mode, ttyFD uintptr, hasTTY bool, termHeight int, warnOut io.Writer) (Animations, error) {
	animOpts := ConfigureAnimationOptions(opts.HeightRows, mode, ttyFD, hasTTY, termHeight)
	preOpts := renderer.PrebakeOptions{Mode: mode}

	running, err := loadStateAnimation(opts.RunningGIFPath, state.Running, animOpts, preOpts, warnOut)
	if err != nil {
		return Animations{}, err
	}
	longRunning, err := loadStateAnimation(opts.LongRunningGIFPath, state.LongRunning, animOpts, preOpts, warnOut)
	if err != nil {
		return Animations{}, err
	}
	success, err := loadStateAnimation(opts.SuccessGIFPath, state.Success, animOpts, preOpts, warnOut)
	if err != nil {
		return Animations{}, err
	}
	failure, err := loadStateAnimation(opts.FailureGIFPath, state.Failure, animOpts, preOpts, warnOut)
	if err != nil {
		return Animations{}, err
	}

	var triggers []*renderer.PrebakedAnimation
	if len(opts.LogRules) > 0 {
		triggers = make([]*renderer.PrebakedAnimation, len(opts.LogRules))
		gifCache := make(map[string]*renderer.PrebakedAnimation)
		for i, rule := range opts.LogRules {
			if rule.GIFPath == "" {
				triggers[i] = longRunning
				continue
			}
			if cached, ok := gifCache[rule.GIFPath]; ok {
				triggers[i] = cached
				continue
			}
			loaded := loadTriggerAnimation(rule, animOpts, preOpts, longRunning, warnOut)
			gifCache[rule.GIFPath] = loaded
			triggers[i] = loaded
		}
	}

	return Animations{
		Running:     running,
		LongRunning: longRunning,
		Success:     success,
		Failure:     failure,
		Triggers:    triggers,
	}, nil
}

func loadTriggerAnimation(rule state.TriggerRule, animOpts animation.Options, preOpts renderer.PrebakeOptions, fallback *renderer.PrebakedAnimation, warnOut io.Writer) *renderer.PrebakedAnimation {
	seq, err := animation.DecodeFile(rule.GIFPath, animOpts)
	if err == nil {
		if pre, perr := renderer.PrebakeWithOptions(seq, preOpts); perr == nil {
			return pre
		} else {
			err = perr
		}
	}
	if warnOut != nil {
		_, _ = fmt.Fprintf(warnOut, "anim-runner: warning: failed to load log rule %q gif %q: %v (using default)\n", rule.EffectiveLabel(), rule.GIFPath, err)
	}
	return fallback
}

func loadStateAnimation(customPath string, st state.State, animOpts animation.Options, preOpts renderer.PrebakeOptions, warnOut io.Writer) (*renderer.PrebakedAnimation, error) {
	if customPath != "" {
		seq, err := animation.DecodeFile(customPath, animOpts)
		if err == nil {
			if pre, perr := renderer.PrebakeWithOptions(seq, preOpts); perr == nil {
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
	return renderer.PrebakeWithOptions(seq, preOpts)
}
