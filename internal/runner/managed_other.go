//go:build !unix && !windows

package runner

import "context"

// RunManagedResult falls back transparently to Passthrough Mode on platforms
// where neither POSIX PTYs nor Windows ConPTY are available.
func RunManagedResult(ctx context.Context, command string, args []string, _ ManagedConfig, fallbackIO PassthroughIO) ExitInfo {
	return RunPassthroughResult(ctx, command, args, fallbackIO)
}
