//go:build unix

package runner

import (
	"os"
	"syscall"
)

func passthroughNotifySignals() []os.Signal {
	return []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP}
}

func isPassthroughNonForwardedSignal(sig os.Signal) bool {
	return sig == syscall.SIGINT
}
