//go:build windows

package terminal

import (
	"sync"

	"golang.org/x/sys/windows"
)

// InputGuard manages switching a Windows console stdin handle into non-line,
// no-echo forwarding mode while keeping ENABLE_PROCESSED_INPUT active so Ctrl+C
// still generates CTRL_C_EVENT for signal handling, and reliably restoring the
// original console mode on exit or interruption.
type InputGuard struct {
	mu     sync.Mutex
	handle windows.Handle
	hasFD  bool
	orig   uint32
	active bool
	closed bool
}

// NewInputGuard creates a guard for fd. Console mode is not modified until Enable is called.
func NewInputGuard(fd uintptr) *InputGuard {
	return &InputGuard{
		handle: windows.Handle(fd),
		hasFD:  true,
	}
}

// IsForegroundTTY reports whether fd is attached to a Windows console.
func IsForegroundTTY(fd uintptr) bool {
	return IsTerminal(fd)
}

// Enable switches the guarded console handle into unbuffered, no-echo input mode
// while preserving Ctrl+C signal processing (ENABLE_PROCESSED_INPUT).
func (g *InputGuard) Enable() error {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.hasFD || g.closed || g.active {
		return nil
	}
	if !IsTerminal(uintptr(g.handle)) {
		return nil
	}

	var cur uint32
	if err := windows.GetConsoleMode(g.handle, &cur); err != nil {
		return err
	}

	// Disable line buffering and local echo so interactive prompts (y/N, passwords)
	// are forwarded immediately to ConPTY, while keeping ENABLE_PROCESSED_INPUT
	// so Ctrl+C triggers os.Interrupt cleanly.
	base := (cur &^ (windows.ENABLE_LINE_INPUT | windows.ENABLE_ECHO_INPUT | windows.ENABLE_WINDOW_INPUT | windows.ENABLE_MOUSE_INPUT)) | windows.ENABLE_PROCESSED_INPUT
	desired := base | windows.ENABLE_VIRTUAL_TERMINAL_INPUT

	if err := windows.SetConsoleMode(g.handle, desired); err != nil {
		// Fall back without ENABLE_VIRTUAL_TERMINAL_INPUT on older console hosts.
		if err2 := windows.SetConsoleMode(g.handle, base); err2 != nil {
			return err2
		}
	}

	g.orig = cur
	g.active = true
	return nil
}

// Restore restores the saved original console input mode.
func (g *InputGuard) Restore() {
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

// Close permanently restores the saved original console input mode and prevents
// any subsequent Enable call from re-applying forwarding mode.
func (g *InputGuard) Close() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	g.closed = true
	if !g.active {
		return
	}
	_ = windows.SetConsoleMode(g.handle, g.orig)
	g.active = false
}

// Active reports whether the guarded console handle is currently in forwarding mode.
func (g *InputGuard) Active() bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.active
}
