//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package runner

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/138nono/anim-runner/internal/state"
	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

func TestRunManaged_InteractiveStdinPrompt_Pipe(t *testing.T) {
	anims := loadTestAnims(t)
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe() error = %v", err)
	}
	defer func() {
		_ = inR.Close()
		_ = inW.Close()
	}()

	go func() {
		time.Sleep(50 * time.Millisecond)
		_, _ = io.WriteString(inW, "y\n")
	}()

	var out bytes.Buffer
	code := RunManaged(context.Background(), "sh", []string{"-c", `printf "Continue? [y/N] "; read ans; echo "GOT:$ans"; [ "$ans" = "y" ]`}, ManagedConfig{
		Stdin:  inR,
		Out:    &out,
		Width:  80,
		Height: 24,
		Timing: state.Timing{
			MinRunning:   10 * time.Millisecond,
			FinalDisplay: 10 * time.Millisecond,
		},
		Anims: anims,
	}, PassthroughIO{Stdin: inR, Stdout: &out, Stderr: &out})

	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (output=%q)", code, out.String())
	}
	got := out.String()
	if !strings.Contains(got, "Continue? [y/N]") || !strings.Contains(got, "GOT:y") {
		t.Errorf("interactive prompt output missing expected text: %q", got)
	}
}

func TestRunManaged_InteractiveStdinPrompt_RealPTYAndTermiosRestore(t *testing.T) {
	anims := loadTestAnims(t)
	outerMaster, outerSlave, err := pty.Open()
	if err != nil {
		t.Fatalf("pty.Open() error = %v", err)
	}
	defer func() {
		_ = outerMaster.Close()
		_ = outerSlave.Close()
	}()

	orig, err := getTermios(outerSlave.Fd())
	if err != nil {
		t.Fatalf("getTermios(orig) error = %v", err)
	}

	// Capture anything echoed back on the outer PTY master (should NOT contain secret).
	var outerEcho bytes.Buffer
	var echoMu sync.Mutex
	echoDone := make(chan struct{})
	go func() {
		defer close(echoDone)
		buf := make([]byte, 256)
		for {
			n, rerr := outerMaster.Read(buf)
			if n > 0 {
				echoMu.Lock()
				outerEcho.Write(buf[:n])
				echoMu.Unlock()
			}
			if rerr != nil {
				return
			}
		}
	}()

	// Simulate a password prompt (child turns off ECHO on its PTY slave) and verify
	// neither child output nor outer TTY echoes the secret.
	go func() {
		time.Sleep(80 * time.Millisecond)
		_, _ = io.WriteString(outerMaster, "hunter2\r")
	}()

	var out bytes.Buffer
	code := RunManaged(context.Background(), "sh", []string{"-c", `stty -echo; printf "Secret: "; IFS= read -r pw; stty echo; printf "\nLEN:%d\n" "${#pw}"`}, ManagedConfig{
		Stdin:  outerSlave,
		Out:    &out,
		Width:  80,
		Height: 24,
		Timing: state.Timing{
			MinRunning:   10 * time.Millisecond,
			FinalDisplay: 10 * time.Millisecond,
		},
		Anims: anims,
	}, PassthroughIO{Stdin: outerSlave, Stdout: &out, Stderr: &out})

	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (output=%q)", code, out.String())
	}
	got := out.String()
	if !strings.Contains(got, "LEN:7") {
		t.Errorf("child did not receive forwarded secret cleanly: %q", got)
	}
	if strings.Contains(got, "hunter2") {
		t.Errorf("secret leaked into managed output: %q", got)
	}

	after, err := getTermios(outerSlave.Fd())
	if err != nil {
		t.Fatalf("getTermios(after) error = %v", err)
	}
	if after.Iflag != orig.Iflag || after.Oflag != orig.Oflag || after.Lflag != orig.Lflag {
		t.Errorf("outer TTY termios not restored: got (I=%x O=%x L=%x), want (I=%x O=%x L=%x)",
			after.Iflag, after.Oflag, after.Lflag, orig.Iflag, orig.Oflag, orig.Lflag)
	}

	// Close slave first so the Linux PTY master reader observes EIO immediately.
	_ = outerSlave.Close()
	<-echoDone
	_ = outerMaster.Close()
	echoMu.Lock()
	echoed := outerEcho.String()
	echoMu.Unlock()
	if strings.Contains(echoed, "hunter2") {
		t.Errorf("secret was echoed on outer PTY: %q", echoed)
	}
}

func TestRunManaged_NonInteractiveCommandDoesNotHangWithOpenPTYStdin(t *testing.T) {
	anims := loadTestAnims(t)
	outerMaster, outerSlave, err := pty.Open()
	if err != nil {
		t.Fatalf("pty.Open() error = %v", err)
	}
	defer func() {
		_ = outerMaster.Close()
		_ = outerSlave.Close()
	}()

	orig, err := getTermios(outerSlave.Fd())
	if err != nil {
		t.Fatalf("getTermios(orig) error = %v", err)
	}

	done := make(chan int, 1)
	var out bytes.Buffer
	go func() {
		done <- RunManaged(context.Background(), "sh", []string{"-c", "echo fast-done"}, ManagedConfig{
			Stdin:  outerSlave,
			Out:    &out,
			Width:  80,
			Height: 24,
			Timing: state.Timing{
				MinRunning:   10 * time.Millisecond,
				FinalDisplay: 10 * time.Millisecond,
			},
			Anims: anims,
		}, PassthroughIO{Stdin: outerSlave, Stdout: &out, Stderr: &out})
	}()

	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("RunManaged hung waiting on idle stdin after non-interactive child exited")
	}

	after, err := getTermios(outerSlave.Fd())
	if err != nil {
		t.Fatalf("getTermios(after) error = %v", err)
	}
	if after.Lflag != orig.Lflag || after.Iflag != orig.Iflag {
		t.Errorf("termios not restored after non-interactive exit")
	}
}

func TestRunManaged_CanceledContextRestoresOuterTermios(t *testing.T) {
	anims := loadTestAnims(t)
	outerMaster, outerSlave, err := pty.Open()
	if err != nil {
		t.Fatalf("pty.Open() error = %v", err)
	}
	defer func() {
		_ = outerMaster.Close()
		_ = outerSlave.Close()
	}()

	orig, err := getTermios(outerSlave.Fd())
	if err != nil {
		t.Fatalf("getTermios(orig) error = %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()

	var out bytes.Buffer
	_ = RunManaged(ctx, "sh", []string{"-c", "sleep 5"}, ManagedConfig{
		Stdin:  outerSlave,
		Out:    &out,
		Width:  80,
		Height: 24,
		Timing: state.Timing{
			MinRunning:   10 * time.Millisecond,
			FinalDisplay: 10 * time.Millisecond,
		},
		Anims: anims,
	}, PassthroughIO{Stdin: outerSlave, Stdout: &out, Stderr: &out})

	after, err := getTermios(outerSlave.Fd())
	if err != nil {
		t.Fatalf("getTermios(after) error = %v", err)
	}
	if after.Iflag != orig.Iflag || after.Oflag != orig.Oflag || after.Lflag != orig.Lflag {
		t.Errorf("termios not restored after context cancel: got (I=%x O=%x L=%x), want (I=%x O=%x L=%x)",
			after.Iflag, after.Oflag, after.Lflag, orig.Iflag, orig.Oflag, orig.Lflag)
	}
}

func TestStdinForwarder_PauseResumeStop(t *testing.T) {
	srcR, srcW, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe() error = %v", err)
	}
	defer func() {
		_ = srcR.Close()
		_ = srcW.Close()
	}()

	dstR, dstW, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe(dst) error = %v", err)
	}
	defer func() {
		_ = dstR.Close()
		_ = dstW.Close()
	}()

	fwd := newStdinForwarder(srcR, dstW)
	fwd.Start()

	if _, err := io.WriteString(srcW, "one"); err != nil {
		t.Fatalf("write one: %v", err)
	}
	buf := make([]byte, 16)
	n, err := dstR.Read(buf)
	if err != nil || string(buf[:n]) != "one" {
		t.Fatalf("first read = %q, err=%v; want %q", string(buf[:n]), err, "one")
	}

	// Pause must cleanly stop the poll goroutine; Start must resume forwarding.
	fwd.Pause()
	fwd.Start()

	if _, err := io.WriteString(srcW, "two"); err != nil {
		t.Fatalf("write two: %v", err)
	}
	n, err = dstR.Read(buf)
	if err != nil || string(buf[:n]) != "two" {
		t.Fatalf("second read = %q, err=%v; want %q", string(buf[:n]), err, "two")
	}

	// Stop permanently halts forwarding; subsequent Start must remain a no-op.
	fwd.Stop()
	fwd.Start()
}

func TestStdinForwarder_PauseAndStopDoNotBlockWhenWriteFull(t *testing.T) {
	srcR, srcW, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe(src) error = %v", err)
	}
	defer func() {
		_ = srcR.Close()
		_ = srcW.Close()
	}()

	dstR, dstW, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe(dst) error = %v", err)
	}
	defer func() {
		_ = dstR.Close()
		_ = dstW.Close()
	}()

	// Completely fill dstW's kernel pipe buffer so POLLOUT is cleared and any
	// blocking write to dstW would stall indefinitely.
	dstFD := int(dstW.Fd())
	if err := unix.SetNonblock(dstFD, true); err != nil {
		t.Fatalf("SetNonblock(true) error = %v", err)
	}
	fill := bytes.Repeat([]byte("A"), 4096)
	for {
		_, werr := unix.Write(dstFD, fill)
		if werr != nil {
			if errors.Is(werr, unix.EAGAIN) || errors.Is(werr, unix.EWOULDBLOCK) {
				break
			}
			t.Fatalf("fill dst pipe error = %v", werr)
		}
	}
	if err := unix.SetNonblock(dstFD, false); err != nil {
		t.Fatalf("SetNonblock(false) error = %v", err)
	}

	fwd := newStdinForwarder(srcR, dstW)
	fwd.Start()

	if _, err := io.WriteString(srcW, "blocked-payload"); err != nil {
		t.Fatalf("write srcW: %v", err)
	}
	// Give pump time to read from srcR and block in writePoll waiting for POLLOUT.
	time.Sleep(40 * time.Millisecond)

	paused := make(chan struct{})
	go func() {
		fwd.Pause()
		close(paused)
	}()
	select {
	case <-paused:
	case <-time.After(2 * time.Second):
		t.Fatal("Pause() blocked indefinitely while destination pipe was full")
	}

	// Resume and repeat with Stop() while destination is still full.
	fwd.Start()
	if _, err := io.WriteString(srcW, "second-blocked-payload"); err != nil {
		t.Fatalf("write srcW second: %v", err)
	}
	time.Sleep(40 * time.Millisecond)

	stopped := make(chan struct{})
	go func() {
		fwd.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop() blocked indefinitely while destination pipe was full")
	}
}
