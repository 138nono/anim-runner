//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package terminal

import (
	"sync"

	"golang.org/x/sys/unix"
)

// InputGuard manages switching a TTY stdin file descriptor into non-canonical,
// no-echo forwarding mode while preserving ISIG (Ctrl+C / Ctrl+Z / Ctrl+\) and
// OPOST (output newline translation), and reliably restoring the original
// termios state on exit, interruption, or SIGTSTP/SIGCONT.
type InputGuard struct {
	mu     sync.Mutex
	fd     int
	hasFD  bool
	orig   *unix.Termios
	active bool
	closed bool
}

// NewInputGuard creates a guard for fd. Terminal state is not modified until Enable is called.
func NewInputGuard(fd uintptr) *InputGuard {
	return &InputGuard{
		fd:    int(fd),
		hasFD: true,
	}
}

// IsForegroundTTY reports whether fd is a terminal safe to configure and read
// without triggering SIGTTIN/SIGTTOU in a backgrounded job.
func IsForegroundTTY(fd uintptr) bool {
	if !IsTerminal(fd) {
		return false
	}
	pgrp, err := unix.IoctlGetInt(int(fd), unix.TIOCGPGRP)
	if err == nil && pgrp != unix.Getpgrp() {
		return false
	}
	return true
}

// Enable switches the guarded TTY into non-canonical, no-echo input mode.
// It is a safe no-op if the guard is already active, closed, or not attached
// to a foreground TTY.
func (g *InputGuard) Enable() error {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.hasFD || g.closed || g.active {
		return nil
	}
	// Best-effort foreground check before tcsetattr: we intentionally do not
	// ignore SIGTTOU process-wide so we neither mutate a foreground shell's
	// termios if backgrounded nor leak SIG_IGN to child processes.
	if !IsForegroundTTY(uintptr(g.fd)) {
		return nil
	}

	cur, err := unix.IoctlGetTermios(g.fd, ioctlReadTermios)
	if err != nil {
		return err
	}

	raw := *cur
	raw.Iflag &^= unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	raw.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.IEXTEN
	raw.Cc[unix.VMIN] = 1
	raw.Cc[unix.VTIME] = 0

	if err := unix.IoctlSetTermios(g.fd, ioctlWriteTermios, &raw); err != nil {
		return err
	}
	origCopy := *cur
	g.orig = &origCopy
	g.active = true
	return nil
}

// Restore restores the saved original termios state so the controlling shell
// regains a clean cooked terminal (e.g. during SIGTSTP). Enable may be called
// again later (e.g. on SIGCONT).
func (g *InputGuard) Restore() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.active || g.orig == nil {
		return
	}
	_ = unix.IoctlSetTermios(g.fd, ioctlWriteTermios, g.orig)
	g.active = false
}

// Close permanently restores the saved original termios state and prevents any
// subsequent Enable call from re-applying input mode.
func (g *InputGuard) Close() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	g.closed = true
	if !g.active || g.orig == nil {
		return
	}
	_ = unix.IoctlSetTermios(g.fd, ioctlWriteTermios, g.orig)
	g.active = false
}

// Active reports whether the guarded TTY is currently in forwarding input mode.
func (g *InputGuard) Active() bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.active
}
