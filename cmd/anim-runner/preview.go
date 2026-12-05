package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/138nono/anim-runner/assets"
	"github.com/138nono/anim-runner/internal/animation"
	"github.com/138nono/anim-runner/internal/config"
	"github.com/138nono/anim-runner/internal/renderer"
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

func runPreviewSubcommand(args []string, stdout, stderr io.Writer) int {
	var (
		stateArg   string
		gifPath    string
		configPath string
		heightRows int
		duration   time.Duration
	)

	fs := flag.NewFlagSet("anim-runner preview", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&stateArg, "state", "all", "state to preview (all, running, long_running, success, failure)")
	fs.StringVar(&gifPath, "gif", "", "path to a custom GIF file to preview")
	fs.StringVar(&configPath, "config", "", "path to config.toml to preview configured default GIFs")
	fs.IntVar(&heightRows, "height", animation.DefaultTargetRows, "animation height in terminal rows")
	fs.DurationVar(&duration, "duration", 0, "preview duration per state (e.g. 1.5s)")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "Usage: anim-runner preview [flags]")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		_, _ = fmt.Fprintf(stderr, "anim-runner preview: %v\n", err)
		return 2
	}

	termW, termH := terminal.DefaultWidth, terminal.DefaultHeight
	if f, ok := stdout.(*os.File); ok && terminal.IsTerminal(f.Fd()) {
		termW, termH = terminal.Size(f.Fd())
	}

	animOpts := animation.DefaultOptions()
	if heightRows > 0 {
		animOpts.TargetRows = heightRows
	}
	if maxRows := max(2, termH-4); animOpts.TargetRows > maxRows {
		animOpts.TargetRows = maxRows
	}

	items, err := buildPreviewItems(stateArg, gifPath, configPath, animOpts, stderr)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "anim-runner preview: %v\n", err)
		return 2
	}

	if duration <= 0 {
		if len(items) > 1 {
			duration = defaultPreviewAllDuration
		} else {
			duration = defaultPreviewSingleDuration
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	footer := terminal.NewFooterRegion(stdout, termW)
	_ = footer.Start()
	defer footer.Restore()

	for _, item := range items {
		if ctx.Err() != nil {
			break
		}
		playPreviewItem(ctx, footer, item, duration)
	}

	if len(items) > 0 && ctx.Err() == nil {
		last := items[len(items)-1]
		finalStatus := state.FormatStatus(last.state, last.label, duration, previewExitCode(last.state))
		lines := renderer.ComposeLines(last.anim.FinalFrame(), finalStatus, footer.Width())
		footer.Finish(lines)
	} else {
		footer.Restore()
	}

	return 0
}

func buildPreviewItems(stateArg, gifPath, configPath string, animOpts animation.Options, stderr io.Writer) ([]previewItem, error) {
	if trimmed := strings.TrimSpace(gifPath); trimmed != "" {
		seq, err := animation.DecodeFile(trimmed, animOpts)
		if err != nil {
			return nil, err
		}
		pre, err := renderer.Prebake(seq)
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
			label: trimmed,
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

	var resolved config.Resolved
	if strings.TrimSpace(configPath) != "" {
		cfg, err := config.Load(configPath)
		if err != nil {
			return nil, err
		}
		for _, w := range cfg.Warnings {
			_, _ = fmt.Fprintf(stderr, "anim-runner preview: warning: %s\n", w)
		}
		resolved = cfg.Resolve("", nil)
	}

	items := make([]previewItem, 0, len(states))
	for _, st := range states {
		customPath := configuredPreviewGIF(resolved, st)
		pre, err := loadPreviewAnimation(customPath, st, animOpts)
		if err != nil {
			return nil, err
		}
		label := fmt.Sprintf("preview (%s)", st)
		if customPath != "" {
			label = fmt.Sprintf("preview %s (%s)", st, customPath)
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

func loadPreviewAnimation(customPath string, st state.State, animOpts animation.Options) (*renderer.PrebakedAnimation, error) {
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
