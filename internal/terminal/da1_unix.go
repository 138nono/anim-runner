//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package terminal

import (
	"errors"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// ProbeSixel queries the attached foreground TTY with DA1 (`\x1b[c`) and reports
// whether the terminal advertises Sixel graphics support (attribute `4`).
//
// Safety guarantees:
//   - Only runs when inFD and outFD refer to the same foreground TTY device.
//   - Switches stdin to non-canonical, no-echo mode before writing `\x1b[c` and
//     restores the original termios unconditionally (including on SIGINT/SIGTERM/
//     SIGHUP/SIGQUIT/SIGTSTP).
//   - Checks for pre-existing unread stdin bytes (typeahead) right after entering
//     non-canonical mode and aborts without writing or reading if any are present,
//     preventing loss of pre-existing user typeahead.
//   - Returns promptly once a complete DA1 response arrives or when timeout elapses.
//   - If a termination signal (SIGINT/SIGTERM/SIGHUP/SIGQUIT) interrupts the
//     probe, ProbeSixel restores termios and returns (false, sig) so callers can
//     abort cleanly without launching child processes. On SIGTSTP, ProbeSixel
//     restores termios, self-stops via SIGSTOP, and returns (false, nil) upon
//     SIGCONT (falling back to halfblock for that invocation).
func ProbeSixel(inFD, outFD uintptr, timeout time.Duration) (bool, os.Signal) {
	if timeout <= 0 {
		timeout = DefaultDA1Timeout
	}
	if !IsForegroundTTY(inFD) || !IsForegroundTTY(outFD) {
		return false, nil
	}
	if !sameTTYDevice(int(inFD), int(outFD)) {
		return false, nil
	}

	cancelR, cancelW, err := os.Pipe()
	if err != nil {
		return false, nil
	}
	var closeCancelWOnce sync.Once
	closeCancelW := func() {
		closeCancelWOnce.Do(func() {
			_ = cancelW.Close()
		})
	}
	defer func() {
		closeCancelW()
		_ = cancelR.Close()
	}()

	// Intercept termination/suspend signals while termios is temporarily modified
	// so we never leave the user's shell in no-echo raw mode.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGTSTP)

	stopWatch := make(chan struct{})
	watchDone := make(chan struct{})
	var caughtSig os.Signal
	go func() {
		defer close(watchDone)
		select {
		case sig := <-sigCh:
			caughtSig = sig
			closeCancelW()
		case <-stopWatch:
		}
	}()

	result := probeSixelUnix(int(inFD), int(outFD), int(cancelR.Fd()), timeout)

	close(stopWatch)
	<-watchDone
	signal.Stop(sigCh)
	if caughtSig == nil {
		select {
		case sig := <-sigCh:
			caughtSig = sig
		default:
		}
	}

	if caughtSig != nil {
		if sysSig, ok := caughtSig.(syscall.Signal); ok && sysSig == syscall.SIGTSTP {
			_ = syscall.Kill(os.Getpid(), syscall.SIGSTOP)
			// After SIGCONT resume, fall back safely to halfblock without re-probing.
			return false, nil
		}
		return false, caughtSig
	}

	return result, nil
}

func probeSixelUnix(inFD, outFD, cancelFD int, timeout time.Duration) bool {
	guard := NewInputGuard(uintptr(inFD))
	if err := guard.Enable(); err != nil || !guard.Active() {
		return false
	}
	defer guard.Close()

	// Check for already-buffered user typeahead now that ICANON is disabled
	// (an incomplete line typed before startup becomes visible to poll(0) here)
	// and before emitting DA1 so we never consume or discard user keystrokes.
	if hasPendingOrCanceled(inFD, cancelFD) {
		return false
	}

	deadline := time.Now().Add(timeout)
	if !writeDA1Unix(outFD, cancelFD, []byte(DA1Query), deadline) {
		return false
	}

	var (
		buf = make([]byte, 0, 64)
		tmp = make([]byte, 64)
		fds = []unix.PollFd{
			{Fd: int32(inFD), Events: unix.POLLIN},
			{Fd: int32(cancelFD), Events: unix.POLLIN},
		}
	)

	for len(buf) < maxDA1ResponseBytes {
		rem := time.Until(deadline)
		if rem <= 0 {
			return false
		}
		ms := int(rem.Milliseconds())
		if ms <= 0 {
			ms = 1
		}

		fds[0].Revents = 0
		fds[1].Revents = 0
		n, err := unix.Poll(fds, ms)
		if err != nil {
			if errors.Is(err, unix.EINTR) {
				continue
			}
			return false
		}
		if fds[1].Revents != 0 {
			return false
		}
		if n == 0 {
			return false
		}
		if fds[0].Revents&(unix.POLLERR|unix.POLLNVAL) != 0 {
			return false
		}
		if fds[0].Revents&unix.POLLIN == 0 {
			if fds[0].Revents&unix.POLLHUP != 0 {
				return false
			}
			continue
		}

		readCap := maxDA1ResponseBytes - len(buf)
		if readCap > len(tmp) {
			readCap = len(tmp)
		}
		nr, rerr := unix.Read(inFD, tmp[:readCap])
		if rerr != nil {
			if errors.Is(rerr, unix.EINTR) {
				continue
			}
			return false
		}
		if nr <= 0 {
			return false
		}
		buf = append(buf, tmp[:nr]...)
		if found, hasSixel := ParseDA1Sixel(buf); found {
			return hasSixel
		}
	}

	return false
}

func sameTTYDevice(fd1, fd2 int) bool {
	if fd1 == fd2 {
		return true
	}
	var st1, st2 unix.Stat_t
	if err := unix.Fstat(fd1, &st1); err != nil {
		return false
	}
	if err := unix.Fstat(fd2, &st2); err != nil {
		return false
	}
	return st1.Dev == st2.Dev && st1.Ino == st2.Ino && st1.Rdev == st2.Rdev
}

func hasPendingOrCanceled(inFD, cancelFD int) bool {
	fds := []unix.PollFd{
		{Fd: int32(inFD), Events: unix.POLLIN},
		{Fd: int32(cancelFD), Events: unix.POLLIN},
	}
	for {
		fds[0].Revents = 0
		fds[1].Revents = 0
		n, err := unix.Poll(fds, 0)
		if err != nil {
			if errors.Is(err, unix.EINTR) {
				continue
			}
			return true
		}
		if n == 0 {
			return false
		}
		return fds[0].Revents != 0 || fds[1].Revents != 0
	}
}

func writeDA1Unix(outFD, cancelFD int, data []byte, deadline time.Time) bool {
	fds := []unix.PollFd{
		{Fd: int32(outFD), Events: unix.POLLOUT},
		{Fd: int32(cancelFD), Events: unix.POLLIN},
	}
	for len(data) > 0 {
		rem := time.Until(deadline)
		if rem <= 0 {
			return false
		}
		ms := int(rem.Milliseconds())
		if ms <= 0 {
			ms = 1
		}

		fds[0].Revents = 0
		fds[1].Revents = 0
		n, err := unix.Poll(fds, ms)
		if err != nil {
			if errors.Is(err, unix.EINTR) {
				continue
			}
			return false
		}
		if n == 0 || fds[1].Revents != 0 {
			return false
		}
		if fds[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
			return false
		}
		if fds[0].Revents&unix.POLLOUT == 0 {
			continue
		}

		nw, werr := unix.Write(outFD, data)
		if werr != nil {
			if errors.Is(werr, unix.EINTR) {
				continue
			}
			return false
		}
		if nw <= 0 {
			return false
		}
		data = data[nw:]
	}
	return true
}
