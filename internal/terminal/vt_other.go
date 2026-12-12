//go:build !windows

package terminal

// OutputGuard is a no-op on non-Windows platforms where ANSI VT processing is native.
type OutputGuard struct{}

// NewOutputGuard returns a no-op guard on non-Windows platforms.
func NewOutputGuard(uintptr) *OutputGuard { return &OutputGuard{} }

// Enable is a no-op on non-Windows platforms.
func (*OutputGuard) Enable() error { return nil }

// Restore is a no-op on non-Windows platforms.
func (*OutputGuard) Restore() {}
