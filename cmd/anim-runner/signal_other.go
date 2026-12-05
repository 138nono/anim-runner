//go:build !unix

package main

import "syscall"

func reraiseSignal(syscall.Signal) {
	// Non-Unix platforms (e.g. Windows) do not use POSIX signal re-raising.
}
