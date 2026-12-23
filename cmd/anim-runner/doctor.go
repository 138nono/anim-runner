package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/138nono/anim-runner/internal/config"
	"github.com/138nono/anim-runner/internal/renderer"
	"github.com/138nono/anim-runner/internal/runner"
	"github.com/138nono/anim-runner/internal/terminal"
)

type doctorDeps struct {
	stdin         io.Reader
	stdout        io.Writer
	stderr        io.Writer
	lookupEnv     func(string) (string, bool)
	homeDir       func() (string, error)
	isTerminal    func(uintptr) bool
	termSize      func(uintptr) (int, int)
	cellPixelSize func(uintptr) (int, int, bool)
	probeSixel    func(inFD, outFD uintptr, timeout time.Duration) (bool, os.Signal)
}

func defaultDoctorDeps(stdout, stderr io.Writer) doctorDeps {
	return doctorDeps{
		stdin:         os.Stdin,
		stdout:        stdout,
		stderr:        stderr,
		lookupEnv:     os.LookupEnv,
		homeDir:       os.UserHomeDir,
		isTerminal:    terminal.IsTerminal,
		termSize:      terminal.Size,
		cellPixelSize: terminal.CellPixelSize,
		probeSixel:    terminal.ProbeSixel,
	}
}

func runDoctorSubcommand(args []string, stdout, stderr io.Writer) runner.ExitInfo {
	return runDoctorWithDeps(args, defaultDoctorDeps(stdout, stderr))
}

type doctorEnvVar struct {
	name   string
	redact bool
}

var doctorEnvVars = []doctorEnvVar{
	{name: "TERM"},
	{name: "TERM_PROGRAM"},
	{name: "TERM_PROGRAM_VERSION"},
	{name: "COLORTERM"},
	{name: "WT_SESSION"},
	{name: "KITTY_WINDOW_ID"},
	{name: "GHOSTTY_RESOURCES_DIR", redact: true},
	{name: "VSCODE_INJECTION"},
	{name: "TMUX", redact: true},
	{name: "STY"},
	{name: "ZELLIJ"},
	{name: "SSH_CONNECTION", redact: true},
	{name: "SSH_CLIENT", redact: true},
	{name: "SSH_TTY", redact: true},
	{name: "CI"},
	{name: "ANIM_RUNNER_DISABLE"},
	{name: "XDG_CONFIG_HOME", redact: true},
}

func runDoctorWithDeps(args []string, deps doctorDeps) runner.ExitInfo {
	var (
		configPath string
		noProbe    bool
	)

	fs := flag.NewFlagSet("anim-runner doctor", flag.ContinueOnError)
	fs.SetOutput(deps.stderr)
	fs.StringVar(&configPath, "config", "", "path to config.toml (default: $XDG_CONFIG_HOME/anim-runner/config.toml)")
	fs.BoolVar(&noProbe, "no-probe", false, "skip active DA1 terminal query and inspect environment variables only")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(deps.stderr, "Usage: anim-runner doctor [--config <path>] [--no-probe]")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return runner.ExitInfo{Code: 0}
		}
		_, _ = fmt.Fprintf(deps.stderr, "anim-runner doctor: %v\n", err)
		return runner.ExitInfo{Code: 2}
	}
	if fs.NArg() > 0 {
		fs.Usage()
		_, _ = fmt.Fprintf(deps.stderr, "anim-runner doctor: unexpected positional arguments: %s\n", strings.Join(fs.Args(), " "))
		return runner.ExitInfo{Code: 2}
	}

	lookupEnv := deps.lookupEnv
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}
	homeDir := deps.homeDir
	if homeDir == nil {
		homeDir = os.UserHomeDir
	}
	homeDirPath, _ := homeDir()
	isTerminal := deps.isTerminal
	if isTerminal == nil {
		isTerminal = terminal.IsTerminal
	}
	termSize := deps.termSize
	if termSize == nil {
		termSize = terminal.Size
	}
	cellPixelSize := deps.cellPixelSize
	if cellPixelSize == nil {
		cellPixelSize = terminal.CellPixelSize
	}
	probeSixelFn := deps.probeSixel
	if probeSixelFn == nil {
		probeSixelFn = terminal.ProbeSixel
	}

	stdinFD, stdinOK := fileDescriptor(deps.stdin)
	stdoutFD, stdoutOK := fileDescriptor(deps.stdout)
	stderrFD, stderrOK := fileDescriptor(deps.stderr)

	stdinTTY := stdinOK && isTerminal(stdinFD)
	stdoutTTY := stdoutOK && isTerminal(stdoutFD)
	stderrTTY := stderrOK && isTerminal(stderrFD)

	// Pick the best available TTY FD for querying terminal dimensions even when
	// stdout is piped (e.g. `anim-runner doctor | pbcopy`).
	var (
		sizeFD     uintptr
		hasSizeTTY bool
	)
	switch {
	case stdoutTTY:
		sizeFD, hasSizeTTY = stdoutFD, true
	case stderrTTY:
		sizeFD, hasSizeTTY = stderrFD, true
	case stdinTTY:
		sizeFD, hasSizeTTY = stdinFD, true
	}

	termW, termH := terminal.DefaultWidth, terminal.DefaultHeight
	cellW, cellH, cellExact := terminal.DefaultCellPixelWidth, terminal.DefaultCellPixelHeight, false
	if hasSizeTTY {
		termW, termH = termSize(sizeFD)
		cellW, cellH, cellExact = cellPixelSize(sizeFD)
	}

	execMode := runner.SelectMode(runner.ModeInput{
		StdinIsTTY:  stdinTTY,
		StdoutIsTTY: stdoutTTY,
		StderrIsTTY: stderrTTY,
		LookupEnv:   lookupEnv,
	})
	bypassReason := describePassthroughReason(stdinTTY, stdoutTTY, stderrTTY, lookupEnv)

	// Load and validate config.toml.
	explicitConfig := strings.TrimSpace(configPath) != ""
	resolvedConfigPath := strings.TrimSpace(configPath)
	var (
		cfg          *config.Config
		configStatus string
		configValid  = true
		configNotes  []string
		configErr    error
	)
	if !explicitConfig {
		p, err := config.DefaultPath(lookupEnv, homeDir)
		if err != nil {
			resolvedConfigPath = "(unavailable)"
			configStatus = fmt.Sprintf("path unavailable (%v; using built-in defaults)", err)
			cfg = config.DefaultConfig()
		} else {
			resolvedConfigPath = p
		}
	}
	if cfg == nil {
		loaded, err := config.Load(resolvedConfigPath)
		if err != nil {
			if !explicitConfig && errors.Is(err, os.ErrNotExist) {
				configStatus = "not found (using built-in defaults)"
				cfg = config.DefaultConfig()
			} else {
				configValid = false
				configErr = err
				configStatus = fmt.Sprintf("invalid (%v)", err)
				cfg = config.DefaultConfig()
			}
		} else {
			cfg = loaded
			configNotes = append(configNotes, cfg.Warnings...)
			configNotes = append(configNotes, cfg.CheckGIFPaths()...)
			if len(configNotes) > 0 {
				configStatus = fmt.Sprintf("valid with %d warning(s)", len(configNotes))
			} else {
				configStatus = "valid"
			}
		}
	}

	// Prepare optional DA1 Sixel probe matching real execution conditions.
	probeTimeout := terminal.DA1TimeoutForEnv(lookupEnv)
	var (
		probeInterrupted os.Signal
		probeSkipReason  string
		probeFn          func() bool
	)
	switch {
	case noProbe:
		probeSkipReason = "--no-probe specified"
	case execMode == runner.ModePassthrough:
		if bypassReason != "" {
			probeSkipReason = fmt.Sprintf("execution mode is passthrough: %s", bypassReason)
		} else {
			probeSkipReason = "execution mode is passthrough"
		}
	default:
		probeFn = func() bool {
			ok, sig := probeSixelFn(stdinFD, stdoutFD, probeTimeout)
			if sig != nil {
				probeInterrupted = sig
				return false
			}
			return ok
		}
	}

	autoRendererDiag := renderer.DiagnoseModeWithProbe(renderer.ModeAuto, lookupEnv, probeFn)
	if probeInterrupted != nil {
		return runner.ExitInfoFromSignal(probeInterrupted)
	}

	configuredRenderer := renderer.Mode(cfg.Default.Renderer)
	if configuredRenderer == "" {
		configuredRenderer = renderer.ModeAuto
	}
	effectiveRendererDiag := autoRendererDiag
	if configuredRenderer != renderer.ModeAuto {
		effectiveRendererDiag = renderer.DiagnoseModeWithProbe(configuredRenderer, lookupEnv, nil)
	}

	autoNotifyDiag := terminal.DiagnoseNotifyMode(terminal.NotifyAuto, lookupEnv)
	configuredNotifyProto := terminal.NotifyMode(cfg.Default.NotifyProtocol)
	if configuredNotifyProto == "" {
		configuredNotifyProto = terminal.NotifyAuto
	}
	effectiveNotifyDiag := autoNotifyDiag
	if configuredNotifyProto != terminal.NotifyAuto {
		effectiveNotifyDiag = terminal.DiagnoseNotifyMode(configuredNotifyProto, lookupEnv)
	}
	resolvedDefault := cfg.Resolve("", nil)

	// Render report to stdout.
	w := deps.stdout
	_, _ = fmt.Fprintln(w, "anim-runner doctor")
	_, _ = fmt.Fprintln(w, "==================")
	_, _ = fmt.Fprintf(w, "Version: %s (%s/%s)\n", formatVersion(), runtime.GOOS, runtime.GOARCH)

	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "[Terminal]")
	_, _ = fmt.Fprintf(w, "  TTY:             stdin=%t, stdout=%t, stderr=%t\n", stdinTTY, stdoutTTY, stderrTTY)
	if execMode == runner.ModePassthrough && bypassReason != "" {
		_, _ = fmt.Fprintf(w, "  Execution mode:  %s (%s)\n", execMode, bypassReason)
	} else {
		_, _ = fmt.Fprintf(w, "  Execution mode:  %s\n", execMode)
	}
	if hasSizeTTY {
		_, _ = fmt.Fprintf(w, "  Size:            %dx%d (cols x rows)\n", termW, termH)
		if cellExact {
			_, _ = fmt.Fprintf(w, "  Cell pixels:     %dx%d px (exact)\n", cellW, cellH)
		} else {
			_, _ = fmt.Fprintf(w, "  Cell pixels:     %dx%d px (fallback; terminal did not report pixel dimensions)\n", cellW, cellH)
		}
	} else {
		_, _ = fmt.Fprintf(w, "  Size:            unavailable (non-TTY; fallback %dx%d)\n", termW, termH)
		_, _ = fmt.Fprintf(w, "  Cell pixels:     %dx%d px (fallback; non-TTY)\n", cellW, cellH)
	}

	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "[Environment]")
	for _, ev := range doctorEnvVars {
		val, ok := lookupEnv(ev.name)
		val = strings.TrimSpace(val)
		display := "(unset)"
		if ok && val != "" {
			if ev.redact {
				display = "(set; redacted)"
			} else {
				display = sanitizeDoctorEnvValue(val)
			}
		}
		_, _ = fmt.Fprintf(w, "  %-22s %s\n", ev.name+":", display)
	}

	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "[Renderer]")
	_, _ = fmt.Fprintf(w, "  Auto-detected:   %s\n", autoRendererDiag.Resolved)
	_, _ = fmt.Fprintf(w, "  Auto reason:     %s\n", autoRendererDiag.Detail)
	switch {
	case autoRendererDiag.Probed:
		_, _ = fmt.Fprintf(w, "  DA1 probe:       ran (timeout=%s, sixel=%t)\n", probeTimeout, autoRendererDiag.ProbeOK)
	case probeSkipReason != "":
		_, _ = fmt.Fprintf(w, "  DA1 probe:       skipped (%s)\n", probeSkipReason)
	default:
		_, _ = fmt.Fprintln(w, "  DA1 probe:       not needed (resolved from environment)")
	}
	if configValid {
		_, _ = fmt.Fprintf(w, "  Configured:      %s (default.renderer)\n", configuredRenderer)
		_, _ = fmt.Fprintf(w, "  Effective:       %s\n", effectiveRendererDiag.Resolved)
	} else {
		_, _ = fmt.Fprintln(w, "  Configured:      unavailable (config invalid)")
		_, _ = fmt.Fprintf(w, "  Effective:       %s (using auto fallback)\n", autoRendererDiag.Resolved)
	}

	if hints := highResRendererHints(autoRendererDiag, effectiveRendererDiag, probeSkipReason); len(hints) > 0 {
		_, _ = fmt.Fprintln(w, "  Hints (Sixel/Kitty):")
		for _, h := range hints {
			_, _ = fmt.Fprintf(w, "    - %s\n", h)
		}
	}

	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "[Notification]")
	_, _ = fmt.Fprintf(w, "  Auto-detected:   %s (%s)\n", autoNotifyDiag.Resolved, autoNotifyDiag.Detail)
	if configValid {
		notifyState := "disabled"
		if resolvedDefault.Notify.Enabled {
			notifyState = "enabled"
		}
		_, _ = fmt.Fprintf(w, "  Configured:      %s (notify=%t, protocol=%s)\n", notifyState, resolvedDefault.Notify.Enabled, configuredNotifyProto)
		if !resolvedDefault.Notify.Enabled && effectiveNotifyDiag.Resolved != terminal.NotifyOff {
			_, _ = fmt.Fprintf(w, "  Effective:       %s (when enabled)\n", effectiveNotifyDiag.Resolved)
		} else {
			_, _ = fmt.Fprintf(w, "  Effective:       %s\n", effectiveNotifyDiag.Resolved)
		}
	} else {
		_, _ = fmt.Fprintln(w, "  Configured:      unavailable (config invalid)")
		if autoNotifyDiag.Resolved != terminal.NotifyOff {
			_, _ = fmt.Fprintf(w, "  Effective:       %s (when enabled)\n", autoNotifyDiag.Resolved)
		} else {
			_, _ = fmt.Fprintf(w, "  Effective:       %s\n", autoNotifyDiag.Resolved)
		}
	}

	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "[Config]")
	_, _ = fmt.Fprintf(w, "  Path:            %s\n", sanitizeDoctorEnvValue(shortenDoctorHome(resolvedConfigPath, homeDirPath)))
	_, _ = fmt.Fprintf(w, "  Status:          %s\n", sanitizeDoctorEnvValue(shortenDoctorHome(configStatus, homeDirPath)))
	if configValid {
		_, _ = fmt.Fprintf(w, "  Defaults:        renderer=%s, height=%d, notify=%t, notify_protocol=%s\n",
			configuredRenderer, cfg.Default.Height, resolvedDefault.Notify.Enabled, configuredNotifyProto)
		hooks := cfg.HookCommandNames()
		if len(hooks) == 0 {
			_, _ = fmt.Fprintln(w, "  Hook commands:   (none)")
		} else {
			_, _ = fmt.Fprintf(w, "  Hook commands:   %s\n", strings.Join(hooks, ", "))
		}
		cmdLogRules := 0
		for _, c := range cfg.Commands {
			cmdLogRules += len(c.LogRules)
		}
		if cmdLogRules > 0 {
			_, _ = fmt.Fprintf(w, "  Log rules:       %d global, %d command-scoped\n", len(cfg.LogRules), cmdLogRules)
		} else {
			_, _ = fmt.Fprintf(w, "  Log rules:       %d\n", len(cfg.LogRules))
		}
		if len(configNotes) > 0 {
			_, _ = fmt.Fprintln(w, "  Warnings:")
			for _, note := range configNotes {
				_, _ = fmt.Fprintf(w, "    - %s\n", sanitizeDoctorEnvValue(shortenDoctorHome(note, homeDirPath)))
			}
		}
	} else if configErr != nil {
		_, _ = fmt.Fprintf(w, "  Error:           %s\n", sanitizeDoctorEnvValue(shortenDoctorHome(configErr.Error(), homeDirPath)))
	}

	if !configValid {
		return runner.ExitInfo{Code: 1}
	}
	return runner.ExitInfo{Code: 0}
}

func fileDescriptor(v any) (uintptr, bool) {
	if f, ok := v.(*os.File); ok && f != nil {
		return f.Fd(), true
	}
	return 0, false
}

func sanitizeDoctorEnvValue(s string) string {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return strconv.Quote(s)
		}
	}
	return s
}

// shortenDoctorHome replaces occurrences of the user's home directory prefix
// in diagnostic paths and error/warning messages with "~" so pasting
// `anim-runner doctor` output into public Issues does not leak OS usernames.
func shortenDoctorHome(s, home string) string {
	home = strings.TrimSpace(home)
	if s == "" || home == "" {
		return s
	}
	trimmed := strings.TrimRight(home, `/\`)
	if trimmed == "" || strings.HasSuffix(trimmed, ":") {
		return s
	}

	out := replacePathPrefixTokens(s, trimmed, `\/`)
	if strings.Contains(trimmed, `\`) {
		escaped := strings.ReplaceAll(trimmed, `\`, `\\`)
		out = replacePathPrefixTokens(out, escaped, `\/`)
		slashed := strings.ReplaceAll(trimmed, `\`, `/`)
		out = replacePathPrefixTokens(out, slashed, `\/`)
	}
	return out
}

func replacePathPrefixTokens(s, prefix, seps string) string {
	if prefix == "" || !strings.Contains(s, prefix) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	start := 0
	for {
		idx := strings.Index(s[start:], prefix)
		if idx < 0 {
			b.WriteString(s[start:])
			break
		}
		absIdx := start + idx
		afterIdx := absIdx + len(prefix)
		validStart := absIdx == 0 || isPathTokenStartBoundary(s[absIdx-1])
		validEnd := afterIdx == len(s) || strings.ContainsRune(seps, rune(s[afterIdx])) || isPathTokenEndBoundary(s[afterIdx])
		if validStart && validEnd {
			b.WriteString(s[start:absIdx])
			b.WriteByte('~')
			start = afterIdx
		} else {
			b.WriteString(s[start : absIdx+1])
			start = absIdx + 1
		}
	}
	return b.String()
}

func isPathTokenStartBoundary(b byte) bool {
	switch b {
	case ' ', '\t', '\r', '\n', '"', '\'', '(', '[', '=', ':':
		return true
	default:
		return false
	}
}

func isPathTokenEndBoundary(b byte) bool {
	switch b {
	case ' ', '\t', '\r', '\n', '"', '\'', ')', ']', ':', ';', ',':
		return true
	default:
		return false
	}
}

func describePassthroughReason(stdinTTY, stdoutTTY, stderrTTY bool, lookupEnv func(string) (string, bool)) string {
	reasons := terminal.BypassEnvReasons(lookupEnv)
	var nonTTY []string
	if !stdinTTY {
		nonTTY = append(nonTTY, "stdin")
	}
	if !stdoutTTY {
		nonTTY = append(nonTTY, "stdout")
	}
	if !stderrTTY {
		nonTTY = append(nonTTY, "stderr")
	}
	if len(nonTTY) > 0 {
		reasons = append(reasons, strings.Join(nonTTY, "/")+" is not a TTY")
	}
	return strings.Join(reasons, "; ")
}

func highResRendererHints(autoDiag, effectiveDiag renderer.Diagnosis, probeSkipReason string) []string {
	if effectiveDiag.Resolved != renderer.ModeHalfBlock {
		return nil
	}

	var hints []string

	// Case 1: Auto-detection found Sixel/Kitty, but config pinned halfblock.
	if effectiveDiag.Reason == renderer.ReasonExplicit && effectiveDiag.Resolved == renderer.ModeHalfBlock && autoDiag.Resolved != renderer.ModeHalfBlock {
		hints = append(hints, fmt.Sprintf(`default.renderer is pinned to "halfblock" in config.toml; set renderer = "auto" (or %q) to enable high-resolution rendering.`, autoDiag.Resolved))
		return hints
	}

	switch autoDiag.Reason {
	case renderer.ReasonIDEFallback:
		hints = append(hints, `In VS Code / Cursor / Antigravity / Windsurf, set "terminal.integrated.enableImages": true in your IDE settings.json and restart the integrated terminal.`)
		if !autoDiag.Probed && probeSkipReason != "" {
			hints = append(hints, fmt.Sprintf(`DA1 probing was skipped (%s); re-run "anim-runner doctor" directly in an interactive terminal to verify Sixel detection.`, probeSkipReason))
		}
		hints = append(hints, `After enabling images, renderer = "auto" detects Sixel automatically (or set renderer = "sixel" in config.toml to skip startup probing on high-latency links).`)
	case renderer.ReasonMultiplexer:
		hints = append(hints, `Terminal multiplexers (tmux / screen / zellij) automatically fall back to "halfblock" to avoid terminal corruption.`)
		hints = append(hints, `Run outside the multiplexer for automatic Sixel/Kitty detection, or explicitly pass --renderer sixel|kitty only if your terminal and multiplexer passthrough support it.`)
	case renderer.ReasonNonGraphicsTerm:
		hints = append(hints, `This terminal does not support Sixel or Kitty graphics protocols.`)
		hints = append(hints, `Switch to a Kitty-capable terminal (Kitty, Ghostty, WezTerm) or a Sixel-capable terminal (Windows Terminal v1.22+, foot, mlterm, mintty) for high-resolution animations.`)
	case renderer.ReasonUnknownFallback:
		if !autoDiag.Probed && probeSkipReason != "" {
			hints = append(hints, fmt.Sprintf(`DA1 Sixel probing was skipped (%s); run "anim-runner doctor" directly in an interactive terminal to test dynamic Sixel detection.`, probeSkipReason))
		}
		hints = append(hints, `For high-resolution rendering, use a Kitty-capable terminal (Kitty, Ghostty, WezTerm) or a Sixel-capable terminal (Windows Terminal v1.22+, foot, mlterm, mintty, or xterm.js IDE terminals with "terminal.integrated.enableImages": true).`)
		hints = append(hints, `If your terminal supports Sixel or Kitty (e.g. over high-latency SSH where DA1 times out), set renderer = "sixel" or renderer = "kitty" in config.toml (or pass --renderer).`)
	}

	if effectiveDiag.Reason == renderer.ReasonExplicit && effectiveDiag.Resolved == renderer.ModeHalfBlock {
		hints = append(hints, `Note: default.renderer is also explicitly set to "halfblock" in config.toml; change it to "auto", "sixel", or "kitty" once your terminal is ready.`)
	}

	return hints
}
