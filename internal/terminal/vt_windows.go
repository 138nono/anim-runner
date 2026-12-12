//go:build windows

package terminal

import (
	"sync"

	"golang.org/x/sys/windows"
)

// OutputGuard enables Windows Virtual Terminal Processing on a console output
// handle so ANSI/TrueColor/Sixel escape sequences render properly, and restores
// the original console output mode on Restore/Close.
type OutputGuard struct {
	mu     sync.Mutex
	handle windows.Handle
	hasFD  bool
	orig   uint32
	active bool
}

// NewOutputGuard creates an output mode guard for fd.
func NewOutputGuard(fd uintptr) *OutputGuard {
	return &OutputGuard{
		handle: windows.Handle(fd),
		hasFD:  true,
	}
}

// Enable turns on ENABLE_VIRTUAL_TERMINAL_PROCESSING and ENABLE_PROCESSED_OUTPUT.
// Returns an error if the console handle does not support virtual terminal output
// so callers can safely fall back to Passthrough Mode on legacy consoles.
func (g *OutputGuard) Enable() error {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.hasFD || g.active {
		return nil
	}
	var orig uint32
	if err := windows.GetConsoleMode(g.handle, &orig); err != nil {
		return err
	}
	desired := orig | windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING | windows.ENABLE_PROCESSED_OUTPUT
	if desired != orig {
		if err := windows.SetConsoleMode(g.handle, desired); err != nil {
			return err
		}
	}
	g.orig = orig
	g.active = true
	return nil
}

// Restore idempotently restores the original console output mode.
func (g *OutputGuard) Restore() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.active {
		return
	}
	_ = windows.SetConsoleMode(g.handle, g.orig)
	g.active = false
}
