package runner

import (
	"strings"

	"github.com/138nono/anim-runner/internal/terminal"
)

// Mode represents how a child command is executed.
type Mode int

const (
	// ModeManaged runs the child under a PTY with bottom-anchored animation rendering.
	ModeManaged Mode = iota
	// ModePassthrough runs the child directly with unmodified stdin/stdout/stderr.
	ModePassthrough
)

func (m Mode) String() string {
	switch m {
	case ModeManaged:
		return "managed"
	case ModePassthrough:
		return "passthrough"
	default:
		return "unknown"
	}
}

// ModeInput provides environment and TTY signals used to choose an execution mode.
type ModeInput struct {
	Command          string
	ForcePassthrough bool
	ForceManaged     bool
	StdinIsTTY       bool
	StdoutIsTTY      bool
	StderrIsTTY      bool
	LookupEnv        func(string) (string, bool)
}

var interactiveCommands = map[string]struct{}{
	"vim":    {},
	"nvim":   {},
	"vi":     {},
	"nano":   {},
	"less":   {},
	"more":   {},
	"man":    {},
	"top":    {},
	"htop":   {},
	"ssh":    {},
	"tmux":   {},
	"screen": {},
	"fzf":    {},
}

// SelectMode chooses between Managed Mode and Passthrough Mode.
func SelectMode(in ModeInput) Mode {
	if in.ForcePassthrough {
		return ModePassthrough
	}
	if in.ForceManaged {
		return ModeManaged
	}
	if terminal.ShouldBypassEnv(in.LookupEnv) {
		return ModePassthrough
	}
	if !in.StdinIsTTY || !in.StdoutIsTTY || !in.StderrIsTTY {
		return ModePassthrough
	}
	if isInteractiveCommand(in.Command) {
		return ModePassthrough
	}
	return ModeManaged
}

func isInteractiveCommand(command string) bool {
	trimmed := strings.TrimRight(strings.TrimSpace(command), `/\`)
	if idx := strings.LastIndexAny(trimmed, `/\`); idx >= 0 {
		trimmed = trimmed[idx+1:]
	}
	base := strings.ToLower(trimmed)
	for _, ext := range []string{".exe", ".cmd", ".bat", ".com"} {
		if strings.HasSuffix(base, ext) && len(base) > len(ext) {
			base = base[:len(base)-len(ext)]
			break
		}
	}
	_, ok := interactiveCommands[base]
	return ok
}
