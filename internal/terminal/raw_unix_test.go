//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package terminal

import (
	"os"
	"testing"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

func TestInputGuard_EnableRestoreClose(t *testing.T) {
	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Fatalf("pty.Open() error = %v", err)
	}
	defer func() {
		_ = ptmx.Close()
		_ = tty.Close()
	}()

	orig, err := unix.IoctlGetTermios(int(tty.Fd()), ioctlReadTermios)
	if err != nil {
		t.Fatalf("IoctlGetTermios(orig) error = %v", err)
	}
	// Ensure baseline cooked flags are enabled before testing transitions.
	baseline := *orig
	baseline.Iflag |= unix.ICRNL | unix.IXON
	baseline.Oflag |= unix.OPOST
	baseline.Lflag |= unix.ECHO | unix.ICANON | unix.ISIG | unix.IEXTEN
	if err := unix.IoctlSetTermios(int(tty.Fd()), ioctlWriteTermios, &baseline); err != nil {
		t.Fatalf("IoctlSetTermios(baseline) error = %v", err)
	}

	guard := NewInputGuard(tty.Fd())
	if guard.Active() {
		t.Fatalf("guard should not be active before Enable()")
	}

	if err := guard.Enable(); err != nil {
		t.Fatalf("Enable() error = %v", err)
	}
	if !guard.Active() {
		t.Fatalf("guard.Active() = false after Enable()")
	}

	activeState, err := unix.IoctlGetTermios(int(tty.Fd()), ioctlReadTermios)
	if err != nil {
		t.Fatalf("IoctlGetTermios(active) error = %v", err)
	}
	if activeState.Lflag&(unix.ECHO|unix.ECHONL|unix.ICANON|unix.IEXTEN) != 0 {
		t.Errorf("expected ECHO/ECHONL/ICANON/IEXTEN cleared, got Lflag=0x%x", activeState.Lflag)
	}
	if activeState.Lflag&unix.ISIG == 0 {
		t.Errorf("expected ISIG preserved for Ctrl+C/Ctrl+Z signal delivery, got Lflag=0x%x", activeState.Lflag)
	}
	if activeState.Oflag&unix.OPOST == 0 {
		t.Errorf("expected OPOST preserved, got Oflag=0x%x", activeState.Oflag)
	}
	if activeState.Iflag&(unix.ICRNL|unix.IXON|unix.INLCR|unix.IGNCR|unix.ISTRIP) != 0 {
		t.Errorf("expected input translation/flow-control flags cleared, got Iflag=0x%x", activeState.Iflag)
	}
	if activeState.Cc[unix.VMIN] != 1 || activeState.Cc[unix.VTIME] != 0 {
		t.Errorf("expected VMIN=1 VTIME=0, got VMIN=%d VTIME=%d", activeState.Cc[unix.VMIN], activeState.Cc[unix.VTIME])
	}

	// Restore (e.g. on SIGTSTP) must bring back exact baseline termios.
	guard.Restore()
	if guard.Active() {
		t.Fatalf("guard.Active() = true after Restore()")
	}
	restored, err := unix.IoctlGetTermios(int(tty.Fd()), ioctlReadTermios)
	if err != nil {
		t.Fatalf("IoctlGetTermios(restored) error = %v", err)
	}
	if restored.Iflag != baseline.Iflag || restored.Oflag != baseline.Oflag || restored.Lflag != baseline.Lflag {
		t.Errorf("restored termios mismatch: got (I=%x O=%x L=%x), want (I=%x O=%x L=%x)",
			restored.Iflag, restored.Oflag, restored.Lflag, baseline.Iflag, baseline.Oflag, baseline.Lflag)
	}

	// Enable again (e.g. on SIGCONT) must re-enter forwarding mode.
	if err := guard.Enable(); err != nil {
		t.Fatalf("second Enable() error = %v", err)
	}
	if !guard.Active() {
		t.Fatalf("guard.Active() = false after re-Enable()")
	}

	// Close permanently restores and blocks any further Enable calls.
	guard.Close()
	if guard.Active() {
		t.Fatalf("guard.Active() = true after Close()")
	}
	if err := guard.Enable(); err != nil {
		t.Fatalf("Enable() after Close() error = %v", err)
	}
	if guard.Active() {
		t.Fatalf("Enable() after Close() must remain a no-op")
	}

	finalState, err := unix.IoctlGetTermios(int(tty.Fd()), ioctlReadTermios)
	if err != nil {
		t.Fatalf("IoctlGetTermios(final) error = %v", err)
	}
	if finalState.Lflag&(unix.ECHO|unix.ICANON|unix.ISIG) != (unix.ECHO | unix.ICANON | unix.ISIG) {
		t.Errorf("final termios not restored after Close(): Lflag=0x%x", finalState.Lflag)
	}
}

func TestInputGuard_NonTTYIsNoOp(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe() error = %v", err)
	}
	defer func() {
		_ = r.Close()
		_ = w.Close()
	}()

	guard := NewInputGuard(r.Fd())
	if err := guard.Enable(); err != nil {
		t.Fatalf("Enable(pipe) error = %v, want nil", err)
	}
	if guard.Active() {
		t.Errorf("guard.Active() on pipe = true, want false")
	}
	guard.Restore()
	guard.Close()
}
