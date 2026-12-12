package config

import (
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/138nono/anim-runner/internal/renderer"
	"github.com/138nono/anim-runner/internal/state"
	"github.com/138nono/anim-runner/internal/terminal"
)

// NotifySettings holds resolved opt-in terminal notification preferences.
type NotifySettings struct {
	Enabled         bool
	CommandDisabled bool
	Protocol        terminal.NotifyMode
	OnComplete      bool
	OnLongRunning   bool
	MinDuration     time.Duration
}

// Resolved holds effective runtime settings for a specific command invocation.
type Resolved struct {
	Matched        bool
	Passthrough    bool
	Renderer       renderer.Mode
	Height         int
	Timing         state.Timing
	RunningGIF     string
	LongRunningGIF string
	SuccessGIF     string
	FailureGIF     string
	LogRules       []state.TriggerRule
	Notify         NotifySettings
}

// Resolve computes effective settings for the given command and arguments.
// Command-wide rules are applied first, followed by more specific subcommand rules.
func (c *Config) Resolve(command string, args []string) Resolved {
	if c == nil {
		c = DefaultConfig()
	}

	defRenderer, err := renderer.ParseMode(c.Default.Renderer)
	if err != nil {
		defRenderer = renderer.ModeAuto
	}

	defNotifyProto, nerr := terminal.ParseNotifyMode(c.Default.NotifyProtocol)
	if nerr != nil {
		defNotifyProto = terminal.NotifyAuto
	}
	notifyCfg := NotifySettings{
		Enabled:       c.Default.Notify != nil && *c.Default.Notify,
		Protocol:      defNotifyProto,
		OnComplete:    c.Default.NotifyOnComplete == nil || *c.Default.NotifyOnComplete,
		OnLongRunning: c.Default.NotifyOnLongRunning != nil && *c.Default.NotifyOnLongRunning,
	}
	if c.Default.NotifyMinDurationMS != nil {
		notifyCfg.MinDuration = time.Duration(max(0, *c.Default.NotifyMinDurationMS)) * time.Millisecond
	}

	res := Resolved{
		Renderer:       defRenderer,
		Height:         c.Default.Height,
		Timing:         c.defaultTiming(),
		RunningGIF:     c.resolvePath(c.Default.RunningGIF),
		LongRunningGIF: c.resolvePath(c.Default.LongRunningGIF),
		SuccessGIF:     c.resolvePath(c.Default.SuccessGIF),
		FailureGIF:     c.resolvePath(c.Default.FailureGIF),
		LogRules:       c.convertLogRules(c.LogRules),
		Notify:         notifyCfg,
	}

	cmdBase := normalizeCommandName(command)
	if cmdBase == "" {
		return res
	}

	for _, pt := range c.PassthroughCommands {
		if normalizeCommandName(pt) == cmdBase {
			res.Passthrough = true
			break
		}
	}

	baseFlags := baseValueFlagsForCommand(cmdBase, c.GlobalValueFlags)

	// Pass 1: command-wide rules (no subcommands filter).
	for _, rule := range c.Commands {
		if normalizeCommandName(rule.Name) != cmdBase || len(rule.Subcommands) > 0 {
			continue
		}
		res.Matched = true
		c.applyRule(&res, rule)
		if len(rule.GlobalValueFlags) > 0 {
			baseFlags = mergeValueFlags(baseFlags, rule.GlobalValueFlags)
		}
	}

	// Pass 2: subcommand-specific rules (override command-wide rules).
	baseSubcmd := extractSubcommand(args, baseFlags)
	for _, rule := range c.Commands {
		if normalizeCommandName(rule.Name) != cmdBase || len(rule.Subcommands) == 0 {
			continue
		}
		subcmd := baseSubcmd
		if len(rule.GlobalValueFlags) > 0 {
			subcmd = extractSubcommand(args, mergeValueFlags(baseFlags, rule.GlobalValueFlags))
		}
		if subcmd == "" || !containsFold(rule.Subcommands, subcmd) {
			continue
		}
		res.Matched = true
		c.applyRule(&res, rule)
	}

	return res
}

// HookCommandNames returns the deduplicated, sorted list of commands that should
// be wrapped by `anim-runner init <shell>`.
func (c *Config) HookCommandNames() []string {
	if c == nil {
		c = DefaultConfig()
	}

	active := make(map[string]bool)
	for _, rule := range c.Commands {
		name := normalizeCommandName(rule.Name)
		if name == "" {
			continue
		}
		if !rule.Passthrough {
			active[name] = true
		}
	}

	names := make([]string, 0, len(active))
	for name := range active {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (c *Config) applyRule(res *Resolved, rule CommandRule) {
	if rule.Passthrough {
		res.Passthrough = true
	}
	if strings.TrimSpace(rule.Renderer) != "" {
		if m, err := renderer.ParseMode(rule.Renderer); err == nil {
			res.Renderer = m
		}
	}
	if rule.Height > 0 {
		res.Height = rule.Height
	}
	if rule.LongRunningAfterMS != nil {
		res.Timing.LongRunningAfter = time.Duration(max(0, *rule.LongRunningAfterMS)) * time.Millisecond
	}
	if p := c.resolvePath(rule.RunningGIF); p != "" {
		res.RunningGIF = p
	}
	if p := c.resolvePath(rule.LongRunningGIF); p != "" {
		res.LongRunningGIF = p
	}
	if p := c.resolvePath(rule.SuccessGIF); p != "" {
		res.SuccessGIF = p
	}
	if p := c.resolvePath(rule.FailureGIF); p != "" {
		res.FailureGIF = p
	}
	if len(rule.LogRules) > 0 {
		res.LogRules = mergeTriggerRules(res.LogRules, c.convertLogRules(rule.LogRules))
	}
	if rule.Notify != nil {
		res.Notify.Enabled = *rule.Notify
		res.Notify.CommandDisabled = !*rule.Notify
	}
	if strings.TrimSpace(rule.NotifyProtocol) != "" {
		if p, err := terminal.ParseNotifyMode(rule.NotifyProtocol); err == nil {
			res.Notify.Protocol = p
		}
	}
	if rule.NotifyOnComplete != nil {
		res.Notify.OnComplete = *rule.NotifyOnComplete
	}
	if rule.NotifyOnLongRunning != nil {
		res.Notify.OnLongRunning = *rule.NotifyOnLongRunning
	}
	if rule.NotifyMinDurationMS != nil {
		res.Notify.MinDuration = time.Duration(max(0, *rule.NotifyMinDurationMS)) * time.Millisecond
	}
}

func (c *Config) convertLogRules(rules []LogRule) []state.TriggerRule {
	if len(rules) == 0 {
		return nil
	}
	out := make([]state.TriggerRule, 0, len(rules))
	for _, r := range rules {
		out = append(out, state.TriggerRule{
			Name:       strings.TrimSpace(r.Name),
			Pattern:    r.Pattern,
			Regex:      r.Regex,
			IgnoreCase: r.IgnoreCase,
			Label:      strings.TrimSpace(r.Label),
			GIFPath:    c.resolvePath(r.GIF),
			Priority:   r.Priority,
			Notify:     r.Notify,
		})
	}
	return out
}

func mergeTriggerRules(base, overrides []state.TriggerRule) []state.TriggerRule {
	out := make([]state.TriggerRule, len(base))
	copy(out, base)
	for _, ov := range overrides {
		replaced := false
		if ov.Name != "" {
			for i := range out {
				if strings.EqualFold(out[i].Name, ov.Name) {
					out[i] = ov
					replaced = true
					break
				}
			}
		}
		if !replaced {
			out = append(out, ov)
		}
	}
	return out
}

func normalizeCommandName(cmd string) string {
	return normalizeCommandNameForOS(cmd, runtime.GOOS)
}

func normalizeCommandNameForOS(cmd, goos string) string {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return ""
	}
	if goos == "windows" {
		if idx := strings.LastIndexAny(trimmed, `/\`); idx >= 0 {
			trimmed = trimmed[idx+1:]
		}
		base := strings.ToLower(trimmed)
		for _, ext := range []string{".exe", ".cmd", ".bat", ".com"} {
			if strings.HasSuffix(base, ext) && len(base) > len(ext) {
				return base[:len(base)-len(ext)]
			}
		}
		return base
	}
	return filepath.Base(trimmed)
}

func containsFold(items []string, target string) bool {
	for _, item := range items {
		if strings.EqualFold(strings.TrimSpace(item), target) {
			return true
		}
	}
	return false
}
