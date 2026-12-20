//go:build !(linux || darwin || freebsd || openbsd || netbsd || dragonfly || windows)

package terminal

import "time"

// ProbeSixel is a safe no-op returning false on unsupported platforms.
func ProbeSixel(uintptr, uintptr, time.Duration) bool {
	return false
}
