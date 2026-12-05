//go:build !unix

package runner

import (
	"os"
	"syscall"
)

func passthroughNotifySignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM}
}

func isPassthroughNonForwardedSignal(sig os.Signal) bool {
	return sig == os.Interrupt
}
