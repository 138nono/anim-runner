//go:build !(linux || darwin || freebsd || openbsd || netbsd || dragonfly || windows)

package terminal

import (
	"os"
	"time"
)

// ProbeSixel is a safe no-op returning (false, nil) on unsupported platforms.
func ProbeSixel(uintptr, uintptr, time.Duration) (bool, os.Signal) {
	return false, nil
}
