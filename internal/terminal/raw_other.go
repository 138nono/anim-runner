//go:build !(linux || darwin || freebsd || openbsd || netbsd || dragonfly || windows)

package terminal

// InputGuard is a no-op stub on unsupported platforms.
type InputGuard struct{}

// NewInputGuard returns a no-op guard on unsupported platforms.
func NewInputGuard(uintptr) *InputGuard { return &InputGuard{} }

// IsForegroundTTY always returns false on unsupported platforms.
func IsForegroundTTY(uintptr) bool { return false }

// Enable is a no-op on unsupported platforms.
func (*InputGuard) Enable() error { return nil }

// Restore is a no-op on unsupported platforms.
func (*InputGuard) Restore() {}

// Close is a no-op on unsupported platforms.
func (*InputGuard) Close() {}

// Active always returns false on unsupported platforms.
func (*InputGuard) Active() bool { return false }
