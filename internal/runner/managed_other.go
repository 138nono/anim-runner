//go:build !unix

package runner

import (
	"context"
	"io"
	"os"

	"github.com/138nono/anim-runner/internal/renderer"
	"github.com/138nono/anim-runner/internal/state"
)

// Animations bundles pre-baked animations for each lifecycle state and optional log triggers.
type Animations struct {
	Running     *renderer.PrebakedAnimation
	LongRunning *renderer.PrebakedAnimation
	Success     *renderer.PrebakedAnimation
	Failure     *renderer.PrebakedAnimation
	Triggers    []*renderer.PrebakedAnimation
}

// ManagedConfig configures Managed PTY execution.
type ManagedConfig struct {
	Stdin      *os.File
	Out        io.Writer
	WarnOut    io.Writer
	TTYFD      uintptr
	HasTTYFD   bool
	Width      int
	Height     int
	Timing     state.Timing
	Anims      Animations
	LogRules   []state.TriggerRule
	LogMatcher *state.LogMatcher
	Notify     NotifyConfig
}

// RunManaged falls back transparently to Passthrough Mode on non-Unix platforms
// where POSIX PTYs are unavailable.
func RunManaged(ctx context.Context, command string, args []string, cfg ManagedConfig, fallbackIO PassthroughIO) int {
	return RunManagedResult(ctx, command, args, cfg, fallbackIO).Code
}

// RunManagedResult falls back transparently to Passthrough Mode on non-Unix platforms.
func RunManagedResult(ctx context.Context, command string, args []string, _ ManagedConfig, fallbackIO PassthroughIO) ExitInfo {
	return RunPassthroughResult(ctx, command, args, fallbackIO)
}
