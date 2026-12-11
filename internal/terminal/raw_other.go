//go:build !(linux || darwin || freebsd || openbsd || netbsd || dragonfly)

package terminal

// InputGuard is a no-op stub on non-Unix platforms.
type InputGuard struct{}

// NewInputGuard returns a no-op guard on non-Unix platforms.
func NewInputGuard(uintptr) *InputGuard { return &InputGuard{} }

// IsForegroundTTY always returns false on non-Unix platforms.
func IsForegroundTTY(uintptr) bool { return false }

// Enable is a no-op on non-Unix platforms.
func (*InputGuard) Enable() error { return nil }

// Restore is a no-op on non-Unix platforms.
func (*InputGuard) Restore() {}

// Close is a no-op on non-Unix platforms.
func (*InputGuard) Close() {}

// Active always returns false on non-Unix platforms.
func (*InputGuard) Active() bool { return false }
