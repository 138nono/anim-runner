//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package terminal

import (
	"bufio"
	"bytes"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

func setCookedBaseline(t *testing.T, fd int) unix.Termios {
	t.Helper()
	orig, err := unix.IoctlGetTermios(fd, ioctlReadTermios)
	if err != nil {
		t.Fatalf("IoctlGetTermios error = %v", err)
	}
	base := *orig
	base.Iflag |= unix.ICRNL | unix.IXON
	base.Oflag |= unix.OPOST
	base.Lflag |= unix.ECHO | unix.ICANON | unix.ISIG | unix.IEXTEN
	if err := unix.IoctlSetTermios(fd, ioctlWriteTermios, &base); err != nil {
		t.Fatalf("IoctlSetTermios error = %v", err)
	}
	return base
}

func assertTermiosRestored(t *testing.T, fd int, want unix.Termios) {
	t.Helper()
	got, err := unix.IoctlGetTermios(fd, ioctlReadTermios)
	if err != nil {
		t.Fatalf("IoctlGetTermios(after) error = %v", err)
	}
	if got.Iflag != want.Iflag || got.Oflag != want.Oflag || got.Lflag != want.Lflag {
		t.Errorf("termios not restored: got (I=%x O=%x L=%x), want (I=%x O=%x L=%x)",
			got.Iflag, got.Oflag, got.Lflag, want.Iflag, want.Oflag, want.Lflag)
	}
}

func TestProbeSixel_PTYResponses(t *testing.T) {
	t.Run("detects sixel across split chunks and restores termios", func(t *testing.T) {
		ptmx, tty, err := pty.Open()
		if err != nil {
			t.Fatalf("pty.Open() error = %v", err)
		}
		defer func() {
			_ = ptmx.Close()
			_ = tty.Close()
		}()

		baseline := setCookedBaseline(t, int(tty.Fd()))

		done := make(chan []byte, 1)
		go func() {
			buf := make([]byte, 32)
			n, _ := ptmx.Read(buf)
			if bytes.Contains(buf[:n], []byte(DA1Query)) {
				_, _ = ptmx.Write([]byte("\x1b[?1;"))
				time.Sleep(3 * time.Millisecond)
				_, _ = ptmx.Write([]byte("2;4c"))
			}
			done <- buf[:n]
		}()

		if ok, sig := ProbeSixel(tty.Fd(), tty.Fd(), 200*time.Millisecond); !ok || sig != nil {
			t.Errorf("ProbeSixel() = (%v, %v), want (true, nil)", ok, sig)
		}
		assertTermiosRestored(t, int(tty.Fd()), baseline)

		gotQuery := <-done
		if !bytes.Contains(gotQuery, []byte(DA1Query)) {
			t.Errorf("PTY master received %q, want %q", gotQuery, DA1Query)
		}
	})

	t.Run("returns false promptly on non-sixel DA1 response", func(t *testing.T) {
		ptmx, tty, err := pty.Open()
		if err != nil {
			t.Fatalf("pty.Open() error = %v", err)
		}
		defer func() {
			_ = ptmx.Close()
			_ = tty.Close()
		}()

		baseline := setCookedBaseline(t, int(tty.Fd()))

		done := make(chan struct{})
		go func() {
			defer close(done)
			buf := make([]byte, 32)
			n, _ := ptmx.Read(buf)
			if bytes.Contains(buf[:n], []byte(DA1Query)) {
				_, _ = ptmx.Write([]byte("\x1b[?1;2c"))
			}
		}()

		start := time.Now()
		if ok, sig := ProbeSixel(tty.Fd(), tty.Fd(), 400*time.Millisecond); ok || sig != nil {
			t.Errorf("ProbeSixel() = (%v, %v), want (false, nil)", ok, sig)
		}
		elapsed := time.Since(start)
		if elapsed > 250*time.Millisecond {
			t.Errorf("ProbeSixel took %v on immediate non-sixel DA1 reply, expected prompt return", elapsed)
		}
		<-done
		assertTermiosRestored(t, int(tty.Fd()), baseline)
	})

	t.Run("times out safely without hanging when terminal does not respond", func(t *testing.T) {
		ptmx, tty, err := pty.Open()
		if err != nil {
			t.Fatalf("pty.Open() error = %v", err)
		}
		defer func() {
			_ = ptmx.Close()
			_ = tty.Close()
		}()

		baseline := setCookedBaseline(t, int(tty.Fd()))

		start := time.Now()
		if ok, sig := ProbeSixel(tty.Fd(), tty.Fd(), 35*time.Millisecond); ok || sig != nil {
			t.Errorf("ProbeSixel() = (%v, %v) on silent terminal, want (false, nil)", ok, sig)
		}
		elapsed := time.Since(start)
		if elapsed > 300*time.Millisecond {
			t.Errorf("ProbeSixel took %v, expected ~35ms timeout", elapsed)
		}
		assertTermiosRestored(t, int(tty.Fd()), baseline)
	})

	t.Run("preserves pre-existing typeahead without emitting DA1 or consuming input", func(t *testing.T) {
		ptmx, tty, err := pty.Open()
		if err != nil {
			t.Fatalf("pty.Open() error = %v", err)
		}
		defer func() {
			_ = ptmx.Close()
			_ = tty.Close()
		}()

		baseline := setCookedBaseline(t, int(tty.Fd()))

		// Simulate user typing ahead BEFORE ProbeSixel runs (without pressing Enter).
		if _, err := ptmx.Write([]byte("typed")); err != nil {
			t.Fatalf("ptmx.Write typeahead error = %v", err)
		}
		// Give the kernel PTY line discipline a moment to enqueue the bytes.
		time.Sleep(10 * time.Millisecond)

		if ok, sig := ProbeSixel(tty.Fd(), tty.Fd(), 100*time.Millisecond); ok || sig != nil {
			t.Errorf("ProbeSixel() = (%v, %v) with pending typeahead, want (false, nil)", ok, sig)
		}
		assertTermiosRestored(t, int(tty.Fd()), baseline)

		// Verify DA1 query was NOT emitted to the PTY master.
		masterPoll := []unix.PollFd{{Fd: int32(ptmx.Fd()), Events: unix.POLLIN}}
		if n, err := unix.Poll(masterPoll, 15); err == nil && n > 0 && masterPoll[0].Revents&unix.POLLIN != 0 {
			out := make([]byte, 64)
			nr, _ := unix.Read(int(ptmx.Fd()), out)
			if bytes.Contains(out[:nr], []byte(DA1Query)) {
				t.Errorf("DA1 query must not be sent when typeahead is pending, master saw %q", out[:nr])
			}
		}

		// Finish the line and confirm the original typeahead bytes remain intact.
		// Switching ICANON off/on inserts an N_TTY read boundary after "typed",
		// so read through the terminating newline rather than assuming a single Read().
		if _, err := ptmx.Write([]byte("\n")); err != nil {
			t.Fatalf("ptmx.Write newline error = %v", err)
		}
		gotLine, err := bufio.NewReader(tty).ReadString('\n')
		if err != nil {
			t.Fatalf("ReadString('\\n') error = %v", err)
		}
		if gotLine != "typed\n" {
			t.Errorf("preserved typeahead = %q, want %q", gotLine, "typed\n")
		}
	})

	t.Run("mismatched TTY devices skip probing without emitting DA1", func(t *testing.T) {
		ptmx1, tty1, err := pty.Open()
		if err != nil {
			t.Fatalf("pty.Open(1) error = %v", err)
		}
		defer func() {
			_ = ptmx1.Close()
			_ = tty1.Close()
		}()
		ptmx2, tty2, err := pty.Open()
		if err != nil {
			t.Fatalf("pty.Open(2) error = %v", err)
		}
		defer func() {
			_ = ptmx2.Close()
			_ = tty2.Close()
		}()

		if ok, sig := ProbeSixel(tty1.Fd(), tty2.Fd(), 50*time.Millisecond); ok || sig != nil {
			t.Errorf("ProbeSixel(mismatched TTYs) = (%v, %v), want (false, nil)", ok, sig)
		}

		masterPoll := []unix.PollFd{{Fd: int32(ptmx2.Fd()), Events: unix.POLLIN}}
		if n, err := unix.Poll(masterPoll, 15); err == nil && n > 0 && masterPoll[0].Revents&unix.POLLIN != 0 {
			out := make([]byte, 64)
			nr, _ := unix.Read(int(ptmx2.Fd()), out)
			t.Errorf("expected no output written to mismatched outFD, got %q", out[:nr])
		}
	})

	t.Run("non-TTY pipes return false immediately", func(t *testing.T) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatalf("os.Pipe() error = %v", err)
		}
		defer func() {
			_ = r.Close()
			_ = w.Close()
		}()

		if ok, sig := ProbeSixel(r.Fd(), w.Fd(), 50*time.Millisecond); ok || sig != nil {
			t.Errorf("ProbeSixel(pipe) = (%v, %v), want (false, nil)", ok, sig)
		}
	})

	t.Run("cancel pipe interrupts poll promptly and restores termios", func(t *testing.T) {
		ptmx, tty, err := pty.Open()
		if err != nil {
			t.Fatalf("pty.Open() error = %v", err)
		}
		defer func() {
			_ = ptmx.Close()
			_ = tty.Close()
		}()

		baseline := setCookedBaseline(t, int(tty.Fd()))

		cancelR, cancelW, err := os.Pipe()
		if err != nil {
			t.Fatalf("os.Pipe() error = %v", err)
		}
		defer func() {
			_ = cancelR.Close()
		}()

		go func() {
			time.Sleep(15 * time.Millisecond)
			_ = cancelW.Close()
		}()

		start := time.Now()
		if probeSixelUnix(int(tty.Fd()), int(tty.Fd()), int(cancelR.Fd()), 500*time.Millisecond) {
			t.Errorf("probeSixelUnix() = true on canceled poll, want false")
		}
		if elapsed := time.Since(start); elapsed > 250*time.Millisecond {
			t.Errorf("probeSixelUnix took %v after cancel pipe closed, expected prompt return", elapsed)
		}
		assertTermiosRestored(t, int(tty.Fd()), baseline)
	})

	t.Run("real SIGINT interrupts ProbeSixel, restores termios, and returns signal", func(t *testing.T) {
		ptmx, tty, err := pty.Open()
		if err != nil {
			t.Fatalf("pty.Open() error = %v", err)
		}
		defer func() {
			_ = ptmx.Close()
			_ = tty.Close()
		}()

		baseline := setCookedBaseline(t, int(tty.Fd()))

		sent := make(chan struct{})
		go func() {
			defer close(sent)
			var acc []byte
			buf := make([]byte, 32)
			for len(acc) < 32 {
				n, rerr := ptmx.Read(buf)
				if n > 0 {
					acc = append(acc, buf[:n]...)
					if bytes.Contains(acc, []byte(DA1Query)) {
						// Receiving DA1Query guarantees ProbeSixel has already registered
						// signal.Notify and switched termios to non-canonical no-echo mode.
						_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
						return
					}
				}
				if rerr != nil {
					return
				}
			}
		}()

		start := time.Now()
		ok, sig := ProbeSixel(tty.Fd(), tty.Fd(), 500*time.Millisecond)
		assertTermiosRestored(t, int(tty.Fd()), baseline)
		_ = ptmx.Close()
		<-sent

		if ok {
			t.Errorf("ProbeSixel() hasSixel = true on SIGINT, want false")
		}
		if sig != syscall.SIGINT {
			t.Errorf("ProbeSixel() signal = %v, want SIGINT", sig)
		}
		if elapsed := time.Since(start); elapsed > 250*time.Millisecond {
			t.Errorf("ProbeSixel took %v after SIGINT, expected prompt return", elapsed)
		}
	})
}
