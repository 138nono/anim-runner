package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/138nono/anim-runner/internal/animation"
	"github.com/138nono/anim-runner/internal/renderer"
	"github.com/138nono/anim-runner/internal/state"
	"github.com/138nono/anim-runner/internal/terminal"
	"github.com/BurntSushi/toml"
)

const (
	// MaxConfigBytes is the maximum permitted size of a config.toml file (256 KiB).
	MaxConfigBytes = 256 * 1024
	// MaxConfigNestingDepth caps '{' / '[' nesting depth in TOML inputs before
	// decoding to prevent deeply nested inline-table / array OOM bombs.
	MaxConfigNestingDepth = 64
)

// Config represents the user configuration loaded from config.toml.
type Config struct {
	Default             Defaults            `toml:"default"`
	PassthroughCommands []string            `toml:"passthrough_commands"`
	GlobalValueFlags    map[string][]string `toml:"global_value_flags"`
	LogRules            []LogRule           `toml:"log_rules"`
	Commands            []CommandRule       `toml:"commands"`
	Warnings            []string            `toml:"-"`

	baseDir string
	homeDir string
}

// LogRule configures a log-keyword trigger rule in config.toml.
type LogRule struct {
	Name       string `toml:"name"`
	Pattern    string `toml:"pattern"`
	Regex      bool   `toml:"regex"`
	IgnoreCase bool   `toml:"ignore_case"`
	Label      string `toml:"label"`
	GIF        string `toml:"gif"`
	Priority   int    `toml:"priority"`
	Notify     bool   `toml:"notify"`
}

// Defaults defines fallback animation and timing settings.
type Defaults struct {
	Renderer            string `toml:"renderer"`
	Height              int    `toml:"height"`
	MinRunningMS        *int   `toml:"min_running_ms"`
	FinalDisplayMS      *int   `toml:"final_display_ms"`
	LongRunningAfterMS  *int   `toml:"long_running_after_ms"`
	RunningGIF          string `toml:"running_gif"`
	LongRunningGIF      string `toml:"long_running_gif"`
	SuccessGIF          string `toml:"success_gif"`
	FailureGIF          string `toml:"failure_gif"`
	Notify              *bool  `toml:"notify"`
	NotifyProtocol      string `toml:"notify_protocol"`
	NotifyOnComplete    *bool  `toml:"notify_on_complete"`
	NotifyOnLongRunning *bool  `toml:"notify_on_long_running"`
	NotifyMinDurationMS *int   `toml:"notify_min_duration_ms"`
}

// CommandRule binds a command (and optional subcommands) to specific GIFs or passthrough behavior.
type CommandRule struct {
	Name                string    `toml:"name"`
	Subcommands         []string  `toml:"subcommands"`
	GlobalValueFlags    []string  `toml:"global_value_flags"`
	Passthrough         bool      `toml:"passthrough"`
	Renderer            string    `toml:"renderer"`
	Height              int       `toml:"height"`
	LongRunningAfterMS  *int      `toml:"long_running_after_ms"`
	RunningGIF          string    `toml:"running_gif"`
	LongRunningGIF      string    `toml:"long_running_gif"`
	SuccessGIF          string    `toml:"success_gif"`
	FailureGIF          string    `toml:"failure_gif"`
	LogRules            []LogRule `toml:"log_rules"`
	Notify              *bool     `toml:"notify"`
	NotifyProtocol      string    `toml:"notify_protocol"`
	NotifyOnComplete    *bool     `toml:"notify_on_complete"`
	NotifyOnLongRunning *bool     `toml:"notify_on_long_running"`
	NotifyMinDurationMS *int      `toml:"notify_min_duration_ms"`
}

// DefaultPath returns the XDG Base Directory compliant config path:
// $XDG_CONFIG_HOME/anim-runner/config.toml or ~/.config/anim-runner/config.toml.
func DefaultPath(lookupEnv func(string) (string, bool), homeDir func() (string, error)) (string, error) {
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}
	if homeDir == nil {
		homeDir = os.UserHomeDir
	}

	if xdg, ok := lookupEnv("XDG_CONFIG_HOME"); ok && strings.TrimSpace(xdg) != "" {
		return filepath.Join(strings.TrimSpace(xdg), "anim-runner", "config.toml"), nil
	}

	home, err := homeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".config", "anim-runner", "config.toml"), nil
}

// DefaultConfig returns a ready-to-use configuration when no config.toml is present.
func DefaultConfig() *Config {
	minRun := int(state.DefaultMinRunningDuration / time.Millisecond)
	finalDisp := int(state.DefaultFinalDisplayDuration / time.Millisecond)
	longAfter := int(state.DefaultLongRunningAfter / time.Millisecond)
	home, _ := os.UserHomeDir()

	return &Config{
		Default: Defaults{
			Renderer:           string(renderer.ModeAuto),
			Height:             animation.DefaultTargetRows,
			MinRunningMS:       &minRun,
			FinalDisplayMS:     &finalDisp,
			LongRunningAfterMS: &longAfter,
			NotifyProtocol:     string(terminal.NotifyAuto),
		},
		Commands: []CommandRule{
			{
				Name:        "go",
				Subcommands: []string{"build", "test", "vet"},
			},
			{
				Name:        "docker",
				Subcommands: []string{"build"},
			},
		},
		homeDir: home,
	}
}

// Load reads config.toml from path. If path is empty, it checks DefaultPath and
// returns DefaultConfig cleanly when the default config file does not exist.
func Load(path string) (*Config, error) {
	explicit := strings.TrimSpace(path) != ""
	target := strings.TrimSpace(path)
	if !explicit {
		var err error
		target, err = DefaultPath(os.LookupEnv, os.UserHomeDir)
		if err != nil {
			return DefaultConfig(), nil
		}
	}

	data, err := readRegularConfigFile(target, MaxConfigBytes)
	if err != nil {
		if !explicit && errors.Is(err, os.ErrNotExist) {
			return DefaultConfig(), nil
		}
		return nil, fmt.Errorf("read config %q: %w", target, err)
	}

	cfg, err := Parse(data, filepath.Dir(target))
	if err != nil {
		return nil, fmt.Errorf("parse config %q: %w", target, err)
	}
	return cfg, nil
}

func readRegularConfigFile(path string, maxBytes int64) ([]byte, error) {
	f, info, err := openRegularFileNonBlocking(path)
	if f != nil {
		defer func() {
			_ = f.Close()
		}()
	}
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, errors.New("path is a directory, expected a config file")
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("path is not a regular file, expected a config file")
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("file size %d exceeds %d-byte limit", info.Size(), maxBytes)
	}

	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("file size exceeds %d-byte limit", maxBytes)
	}
	return data, nil
}

// Parse decodes TOML bytes into a normalized Config rooted at baseDir.
func Parse(data []byte, baseDir string) (*Config, error) {
	if len(data) > MaxConfigBytes {
		return nil, fmt.Errorf("config size %d exceeds %d-byte limit", len(data), MaxConfigBytes)
	}
	if err := checkTOMLNestingDepth(data, MaxConfigNestingDepth); err != nil {
		return nil, err
	}

	var cfg Config
	md, err := toml.Decode(string(data), &cfg)
	if err != nil {
		return nil, err
	}

	home, _ := os.UserHomeDir()
	cfg.baseDir = baseDir
	cfg.homeDir = home

	for _, key := range md.Undecoded() {
		cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("unknown config key %q", key.String()))
	}

	if strings.TrimSpace(cfg.Default.Renderer) == "" {
		cfg.Default.Renderer = string(renderer.ModeAuto)
	} else {
		mode, rerr := renderer.ParseMode(cfg.Default.Renderer)
		if rerr != nil {
			return nil, fmt.Errorf("default.renderer: %w", rerr)
		}
		cfg.Default.Renderer = string(mode)
	}
	if strings.TrimSpace(cfg.Default.NotifyProtocol) == "" {
		cfg.Default.NotifyProtocol = string(terminal.NotifyAuto)
	} else {
		proto, nerr := terminal.ParseNotifyMode(cfg.Default.NotifyProtocol)
		if nerr != nil {
			return nil, fmt.Errorf("default.notify_protocol: %w", nerr)
		}
		cfg.Default.NotifyProtocol = string(proto)
	}
	if cfg.Default.NotifyMinDurationMS != nil && *cfg.Default.NotifyMinDurationMS < 0 {
		cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("default.notify_min_duration_ms is negative (%d); clamping to 0", *cfg.Default.NotifyMinDurationMS))
	}
	if err := validateLogRules("log_rules", cfg.LogRules); err != nil {
		return nil, err
	}
	for cmdName, flags := range cfg.GlobalValueFlags {
		if normalizeCommandName(cmdName) == "" {
			return nil, fmt.Errorf("global_value_flags: command name must not be empty")
		}
		norm, ferr := validateGlobalValueFlags(fmt.Sprintf("global_value_flags[%q]", cmdName), flags)
		if ferr != nil {
			return nil, ferr
		}
		cfg.GlobalValueFlags[cmdName] = norm
	}
	for i := range cfg.Commands {
		if len(cfg.Commands[i].GlobalValueFlags) > 0 {
			norm, ferr := validateGlobalValueFlags(fmt.Sprintf("commands[%d].global_value_flags", i), cfg.Commands[i].GlobalValueFlags)
			if ferr != nil {
				return nil, ferr
			}
			cfg.Commands[i].GlobalValueFlags = norm
		}
		if strings.TrimSpace(cfg.Commands[i].Renderer) != "" {
			mode, rerr := renderer.ParseMode(cfg.Commands[i].Renderer)
			if rerr != nil {
				return nil, fmt.Errorf("commands[%d].renderer: %w", i, rerr)
			}
			cfg.Commands[i].Renderer = string(mode)
		}
		if strings.TrimSpace(cfg.Commands[i].NotifyProtocol) != "" {
			proto, nerr := terminal.ParseNotifyMode(cfg.Commands[i].NotifyProtocol)
			if nerr != nil {
				return nil, fmt.Errorf("commands[%d].notify_protocol: %w", i, nerr)
			}
			cfg.Commands[i].NotifyProtocol = string(proto)
		}
		if cfg.Commands[i].NotifyMinDurationMS != nil && *cfg.Commands[i].NotifyMinDurationMS < 0 {
			cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("commands[%d].notify_min_duration_ms is negative (%d); clamping to 0", i, *cfg.Commands[i].NotifyMinDurationMS))
		}
		if err := validateLogRules(fmt.Sprintf("commands[%d].log_rules", i), cfg.Commands[i].LogRules); err != nil {
			return nil, err
		}
	}

	if cfg.Default.Height <= 0 {
		cfg.Default.Height = animation.DefaultTargetRows
	}
	if cfg.Default.MinRunningMS == nil {
		v := int(state.DefaultMinRunningDuration / time.Millisecond)
		cfg.Default.MinRunningMS = &v
	}
	if cfg.Default.FinalDisplayMS == nil {
		v := int(state.DefaultFinalDisplayDuration / time.Millisecond)
		cfg.Default.FinalDisplayMS = &v
	}
	if cfg.Default.LongRunningAfterMS == nil {
		v := int(state.DefaultLongRunningAfter / time.Millisecond)
		cfg.Default.LongRunningAfterMS = &v
	}
	if !md.IsDefined("commands") {
		cfg.Commands = DefaultConfig().Commands
	}

	return &cfg, nil
}

func (c *Config) resolvePath(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, "~/") && c.homeDir != "" {
		return filepath.Join(c.homeDir, p[2:])
	}
	if filepath.IsAbs(p) || c.baseDir == "" {
		return p
	}
	return filepath.Join(c.baseDir, p)
}

// CheckGIFPaths validates that any custom GIF file paths referenced in the
// configuration exist and are readable regular files (not directories).
// It returns human-readable issue descriptions for any missing or unreadable paths.
func (c *Config) CheckGIFPaths() []string {
	if c == nil {
		return nil
	}
	var issues []string
	check := func(field, raw string) {
		resolved := c.resolvePath(raw)
		if resolved == "" {
			return
		}
		f, info, err := openRegularFileNonBlocking(resolved)
		if f != nil {
			defer func() {
				_ = f.Close()
			}()
		}
		if err != nil {
			issues = append(issues, fmt.Sprintf("%s (%q): %v", field, resolved, err))
			return
		}
		if info.IsDir() {
			issues = append(issues, fmt.Sprintf("%s (%q): path is a directory, expected a GIF file", field, resolved))
			return
		}
		if !info.Mode().IsRegular() {
			issues = append(issues, fmt.Sprintf("%s (%q): path is not a regular file, expected a GIF file", field, resolved))
			return
		}
		if info.Size() > animation.MaxGIFBytes {
			issues = append(issues, fmt.Sprintf("%s (%q): file size %d exceeds %d-byte limit", field, resolved, info.Size(), animation.MaxGIFBytes))
			return
		}
	}

	check("default.running_gif", c.Default.RunningGIF)
	check("default.long_running_gif", c.Default.LongRunningGIF)
	check("default.success_gif", c.Default.SuccessGIF)
	check("default.failure_gif", c.Default.FailureGIF)
	for i, r := range c.LogRules {
		check(fmt.Sprintf("log_rules[%d].gif", i), r.GIF)
	}
	for i, cmd := range c.Commands {
		prefix := fmt.Sprintf("commands[%d]", i)
		if name := strings.TrimSpace(cmd.Name); name != "" {
			prefix = fmt.Sprintf("commands[%d](%s)", i, name)
		}
		check(prefix+".running_gif", cmd.RunningGIF)
		check(prefix+".long_running_gif", cmd.LongRunningGIF)
		check(prefix+".success_gif", cmd.SuccessGIF)
		check(prefix+".failure_gif", cmd.FailureGIF)
		for j, r := range cmd.LogRules {
			check(fmt.Sprintf("%s.log_rules[%d].gif", prefix, j), r.GIF)
		}
	}
	return issues
}

func (c *Config) defaultTiming() state.Timing {
	minMS := int(state.DefaultMinRunningDuration / time.Millisecond)
	finalMS := int(state.DefaultFinalDisplayDuration / time.Millisecond)
	longMS := int(state.DefaultLongRunningAfter / time.Millisecond)
	if c.Default.MinRunningMS != nil {
		minMS = max(0, *c.Default.MinRunningMS)
	}
	if c.Default.FinalDisplayMS != nil {
		finalMS = max(0, *c.Default.FinalDisplayMS)
	}
	if c.Default.LongRunningAfterMS != nil {
		longMS = max(0, *c.Default.LongRunningAfterMS)
	}
	return state.Timing{
		MinRunning:       time.Duration(minMS) * time.Millisecond,
		FinalDisplay:     time.Duration(finalMS) * time.Millisecond,
		LongRunningAfter: time.Duration(longMS) * time.Millisecond,
	}
}

func validateLogRules(scope string, rules []LogRule) error {
	if len(rules) == 0 {
		return nil
	}
	triggers := make([]state.TriggerRule, 0, len(rules))
	for _, r := range rules {
		triggers = append(triggers, state.TriggerRule{
			Name:       r.Name,
			Pattern:    r.Pattern,
			Regex:      r.Regex,
			IgnoreCase: r.IgnoreCase,
			Label:      r.Label,
			GIFPath:    r.GIF,
			Priority:   r.Priority,
			Notify:     r.Notify,
		})
	}
	if _, err := state.NewLogMatcher(triggers); err != nil {
		return fmt.Errorf("%s: %w", scope, err)
	}
	return nil
}

// checkTOMLNestingDepth bounds '{' and '[' nesting depth in TOML inputs
// (skipping comments and quoted string literals) before invoking toml.Decode
// so deeply nested inline tables or arrays cannot trigger OOM.
func checkTOMLNestingDepth(data []byte, maxDepth int) error {
	depth := 0
	n := len(data)
	for i := 0; i < n; i++ {
		switch data[i] {
		case '#':
			for i < n && data[i] != '\n' {
				i++
			}
		case '"':
			if i+2 < n && data[i+1] == '"' && data[i+2] == '"' {
				i += 3
				for i < n {
					if data[i] == '\\' {
						i += 2
						continue
					}
					if i+2 < n && data[i] == '"' && data[i+1] == '"' && data[i+2] == '"' {
						i += 2
						for i+1 < n && data[i+1] == '"' {
							i++
						}
						break
					}
					i++
				}
			} else {
				i++
				for i < n && data[i] != '\n' {
					if data[i] == '\\' {
						i += 2
						continue
					}
					if data[i] == '"' {
						break
					}
					i++
				}
			}
		case '\'':
			if i+2 < n && data[i+1] == '\'' && data[i+2] == '\'' {
				i += 3
				for i < n {
					if i+2 < n && data[i] == '\'' && data[i+1] == '\'' && data[i+2] == '\'' {
						i += 2
						for i+1 < n && data[i+1] == '\'' {
							i++
						}
						break
					}
					i++
				}
			} else {
				i++
				for i < n && data[i] != '\n' && data[i] != '\'' {
					i++
				}
			}
		case '{', '[':
			depth++
			if depth > maxDepth {
				return fmt.Errorf("config nesting depth exceeds maximum %d", maxDepth)
			}
		case '}', ']':
			if depth > 0 {
				depth--
			}
		}
	}
	return nil
}
