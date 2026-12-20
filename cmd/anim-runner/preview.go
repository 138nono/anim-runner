package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/138nono/anim-runner/assets"
	"github.com/138nono/anim-runner/internal/animation"
	"github.com/138nono/anim-runner/internal/config"
	"github.com/138nono/anim-runner/internal/renderer"
	"github.com/138nono/anim-runner/internal/runner"
	"github.com/138nono/anim-runner/internal/state"
	"github.com/138nono/anim-runner/internal/terminal"
)

const (
	defaultPreviewAllDuration    = 1200 * time.Millisecond
	defaultPreviewSingleDuration = 2500 * time.Millisecond
)

type previewItem struct {
	state state.State
	label string
	anim  *renderer.PrebakedAnimation
}

func runPreviewSubcommand(args []string, stdout, stderr io.Writer) runner.ExitInfo {
	return runPreviewSubcommandWithStdin(args, os.Stdin, stdout, stderr)
}

func runPreviewSubcommandWithStdin(args []string, stdin io.Reader, stdout, stderr io.Writer) runner.ExitInfo {
	var (
		stateArg    string
		rendererRaw string
		rendererSet bool
		gifPath     string
		configPath  string
		heightRows  int
		heightSet   bool
		duration    time.Duration
		durationSet bool
	)

	fs := flag.NewFlagSet("anim-runner preview", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&stateArg, "state", "all", "state to preview (all, running, long_running, success, failure)")
	fs.StringVar(&rendererRaw, "renderer", "", "graphics renderer backend (auto, halfblock, sixel, kitty)")
	fs.StringVar(&gifPath, "gif", "", "path to a custom GIF file to preview")
	fs.StringVar(&configPath, "config", "", "path to config.toml to preview configured default GIFs (when omitted, previews bundled default GIFs)")
	fs.IntVar(&heightRows, "height", animation.DefaultTargetRows, "animation height in terminal rows")
	fs.DurationVar(&duration, "duration", 0, "preview duration per state (e.g. 1.5s)")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "Usage: anim-runner preview [flags]")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return runner.ExitInfo{Code: 0}
		}
		_, _ = fmt.Fprintf(stderr, "anim-runner preview: %v\n", err)
		return runner.ExitInfo{Code: 2}
	}

	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "renderer":
			rendererSet = true
		case "height":
			heightSet = true
		case "duration":
			durationSet = true
		}
	})

	var cliRenderer renderer.Mode
	if rendererSet {
		m, rerr := renderer.ParseMode(rendererRaw)
		if rerr != nil {
			_, _ = fmt.Fprintf(stderr, "anim-runner preview: %v\n", rerr)
			return runner.ExitInfo{Code: 2}
		}
		cliRenderer = m
	}

	if fs.NArg() > 0 {
		fs.Usage()
		_, _ = fmt.Fprintf(stderr, "anim-runner preview: unexpected positional arguments: %s\n", strings.Join(fs.Args(), " "))
		return runner.ExitInfo{Code: 2}
	}

	gifPath = strings.TrimSpace(gifPath)
	configPath = strings.TrimSpace(configPath)
	if gifPath != "" && configPath != "" {
		_, _ = fmt.Fprintln(stderr, "anim-runner preview: --gif and --config cannot be used together")
		return runner.ExitInfo{Code: 2}
	}
	if heightSet && heightRows <= 0 {
		_, _ = fmt.Fprintln(stderr, "anim-runner preview: --height must be positive")
		return runner.ExitInfo{Code: 2}
	}
	if durationSet && duration <= 0 {
		_, _ = fmt.Fprintln(stderr, "anim-runner preview: --duration must be positive")
		return runner.ExitInfo{Code: 2}
	}

	var resolved config.Resolved
	if configPath != "" {
		cfg, err := config.Load(configPath)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "anim-runner preview: %v\n", err)
			return runner.ExitInfo{Code: 2}
		}
		for _, w := range cfg.Warnings {
			_, _ = fmt.Fprintf(stderr, "anim-runner preview: warning: %s\n", w)
		}
		resolved = cfg.Resolve("", nil)
	}

	termW, termH := terminal.DefaultWidth, terminal.DefaultHeight
	var ttyFD uintptr
	hasTTY := false
	if f, ok := stdout.(*os.File); ok && terminal.IsTerminal(f.Fd()) {
		ttyFD = f.Fd()
		hasTTY = true
		termW, termH = terminal.Size(ttyFD)
	}

	targetRows := heightRows
	if !heightSet && configPath != "" && resolved.Height > 0 {
		targetRows = resolved.Height
	}

	reqRenderer := renderer.ModeAuto
	if configPath != "" && resolved.Renderer != "" {
		reqRenderer = resolved.Renderer
	}
	if rendererSet {
		reqRenderer = cliRenderer
	}
	var probeInterrupted os.Signal
	var probeSixel func() bool
	if hasTTY && !terminal.ShouldBypassEnv(os.LookupEnv) {
		if inFile, ok := stdin.(*os.File); ok && inFile != nil && terminal.IsTerminal(inFile.Fd()) {
			inFD := inFile.Fd()
			probeTimeout := terminal.DA1TimeoutForEnv(os.LookupEnv)
			probeSixel = func() bool {
				ok, sig := terminal.ProbeSixel(inFD, ttyFD, probeTimeout)
				if sig != nil {
					probeInterrupted = sig
					return false
				}
				return ok
			}
		}
	}
	concreteRenderer := renderer.ResolveModeWithProbe(reqRenderer, os.LookupEnv, probeSixel)
	if probeInterrupted != nil {
		return runner.ExitInfoFromSignal(probeInterrupted)
	}

	animOpts := runner.ConfigureAnimationOptions(targetRows, concreteRenderer, ttyFD, hasTTY, termH)
	preOpts := renderer.PrebakeOptions{Mode: concreteRenderer}

	items, err := buildPreviewItems(stateArg, gifPath, resolved, animOpts, preOpts)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "anim-runner preview: %v\n", err)
		return runner.ExitInfo{Code: 2}
	}

	if !durationSet {
		if len(items) > 1 {
			duration = defaultPreviewAllDuration
		} else {
			duration = defaultPreviewSingleDuration
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 4)
	signal.Notify(sigCh, previewInterruptSignals()...)
	var (
		sigMu     sync.Mutex
		caughtSig os.Signal
		sigWG     sync.WaitGroup
	)
	sigDone := make(chan struct{})
	sigWG.Add(1)
	go func() {
		defer sigWG.Done()
		select {
		case sig := <-sigCh:
			sigMu.Lock()
			caughtSig = sig
			sigMu.Unlock()
			cancel()
		case <-sigDone:
		}
	}()

	var outGuard *terminal.OutputGuard
	if hasTTY {
		outGuard = terminal.NewOutputGuard(ttyFD)
		_ = outGuard.Enable()
		defer outGuard.Restore()
	}

	footer := terminal.NewFooterRegion(stdout, termW)
	if len(items) > 0 {
		footer.SetCleanupSequence(items[0].anim.CleanupSequence())
	}
	_ = footer.Start()
	defer footer.Restore()

	stopWatch := watchPreviewTerminal(ttyFD, hasTTY, footer)

	for _, item := range items {
		if ctx.Err() != nil {
			break
		}
		playPreviewItem(ctx, footer, item, duration)
	}

	stopWatch()
	close(sigDone)
	signal.Stop(sigCh)
	sigWG.Wait()

	sigMu.Lock()
	sig := caughtSig
	sigMu.Unlock()

	if sig != nil {
		footer.Restore()
		return runner.ExitInfoFromSignal(sig)
	}

	if len(items) > 0 {
		last := items[len(items)-1]
		finalStatus := state.FormatStatus(last.state, last.label, duration, previewExitCode(last.state))
		lines := renderer.ComposeFinalLines(last.anim.FinalFrame(), finalStatus, footer.Width())
		footer.Finish(lines)
	} else {
		footer.Restore()
	}

	return runner.ExitInfo{Code: 0}
}

func buildPreviewItems(stateArg, gifPath string, resolved config.Resolved, animOpts animation.Options, preOpts renderer.PrebakeOptions) ([]previewItem, error) {
	if gifPath != "" {
		seq, err := animation.DecodeFile(gifPath, animOpts)
		if err != nil {
			return nil, err
		}
		pre, err := renderer.PrebakeWithOptions(seq, preOpts)
		if err != nil {
			return nil, err
		}
		st := state.Running
		if s := strings.ToLower(strings.TrimSpace(stateArg)); s != "" && s != "all" {
			parsed, perr := state.Parse(s)
			if perr != nil {
				return nil, perr
			}
			st = parsed
		}
		return []previewItem{{
			state: st,
			label: filepath.Base(gifPath),
			anim:  pre,
		}}, nil
	}

	var states []state.State
	if strings.EqualFold(strings.TrimSpace(stateArg), "all") || strings.TrimSpace(stateArg) == "" {
		states = state.All()
	} else {
		parsed, err := state.Parse(stateArg)
		if err != nil {
			return nil, err
		}
		states = []state.State{parsed}
	}

	items := make([]previewItem, 0, len(states))
	for _, st := range states {
		customPath := configuredPreviewGIF(resolved, st)
		pre, err := loadPreviewAnimation(customPath, st, animOpts, preOpts)
		if err != nil {
			return nil, err
		}
		label := fmt.Sprintf("preview (%s)", st)
		if customPath != "" {
			label = fmt.Sprintf("preview %s (%s)", st, filepath.Base(customPath))
		}
		items = append(items, previewItem{
			state: st,
			label: label,
			anim:  pre,
		})
	}
	return items, nil
}

func configuredPreviewGIF(resolved config.Resolved, st state.State) string {
	switch st {
	case state.Running:
		return resolved.RunningGIF
	case state.LongRunning:
		return resolved.LongRunningGIF
	case state.Success:
		return resolved.SuccessGIF
	case state.Failure:
		return resolved.FailureGIF
	default:
		return ""
	}
}

func loadPreviewAnimation(customPath string, st state.State, animOpts animation.Options, preOpts renderer.PrebakeOptions) (*renderer.PrebakedAnimation, error) {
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
	return renderer.PrebakeWithOptions(seq, preOpts)
}

func playPreviewItem(ctx context.Context, footer *terminal.FooterRegion, item previewItem, duration time.Duration) {
	start := time.Now()
	deadline := start.Add(duration)
	exitCode := previewExitCode(item.state)
	frameIdx := 0

	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return
		}

		frame := item.anim.FrameAt(frameIdx)
		frameIdx++

		status := state.FormatStatus(item.state, item.label, time.Since(start), exitCode)
		lines := renderer.ComposeLines(frame, status, footer.Width())
		footer.RenderFooter(lines)

		wait := frame.Delay
		if wait <= 0 {
			wait = 100 * time.Millisecond
		}
		if wait > remaining {
			wait = remaining
		}

		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return
		}
	}
}

func previewExitCode(st state.State) int {
	if st == state.Failure {
		return 1
	}
	return 0
}
