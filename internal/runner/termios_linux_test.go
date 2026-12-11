//go:build linux

package runner

import "golang.org/x/sys/unix"

func getTermios(fd uintptr) (*unix.Termios, error) {
	return unix.IoctlGetTermios(int(fd), unix.TCGETS)
}
