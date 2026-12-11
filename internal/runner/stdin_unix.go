//go:build unix

package runner

import (
	"errors"
	"io"
	"os"
	"runtime"
	"sync"

	"github.com/138nono/anim-runner/internal/terminal"
	"golang.org/x/sys/unix"
)

// stdinForwarder copies bytes from a readable *os.File (typically a TTY stdin)
// into a PTY master using unix.Poll paired with a cancellation pipe. This
// avoids setting O_NONBLOCK on shared FD 0 while guaranteeing leak-free pause
// (SIGTSTP), resume (SIGCONT), and stop on child exit.
type stdinForwarder struct {
	mu           sync.Mutex
	src          *os.File
	dst          io.Writer
	isTTY        bool
	running      bool
	stopped      bool
	closeCancelW func()
	done         chan struct{}
}

func newStdinForwarder(src *os.File, dst io.Writer) *stdinForwarder {
	if src == nil || dst == nil {
		return nil
	}
	return &stdinForwarder{
		src:   src,
		dst:   dst,
		isTTY: terminal.IsTerminal(src.Fd()),
	}
}

// Start begins (or resumes) forwarding input bytes to the PTY.
// It is a safe no-op if already running, permanently stopped, or attached to a
// backgrounded TTY (preventing SIGTTIN).
func (f *stdinForwarder) Start() {
	if f == nil {
		return
	}
	f.mu.Lock()
	if f.stopped || f.running {
		f.mu.Unlock()
		return
	}
	if f.isTTY && !terminal.IsForegroundTTY(f.src.Fd()) {
		f.mu.Unlock()
		return
	}

	cancelR, cancelW, err := os.Pipe()
	if err != nil {
		f.mu.Unlock()
		return
	}

	var closeOnce sync.Once
	closeCW := func() {
		closeOnce.Do(func() {
			_ = cancelW.Close()
		})
	}
	done := make(chan struct{})
	f.running = true
	f.closeCancelW = closeCW
	f.done = done

	srcFD := int(f.src.Fd())
	cancelFD := int(cancelR.Fd())
	f.mu.Unlock()

	go func() {
		defer func() {
			closeCW()
			_ = cancelR.Close()
			f.mu.Lock()
			if f.done == done {
				f.running = false
				f.closeCancelW = nil
				f.done = nil
			}
			f.mu.Unlock()
			close(done)
			runtime.KeepAlive(f.src)
		}()

		f.pump(srcFD, cancelFD)
	}()
}

// Pause halts the active poll loop and waits until no goroutine is reading
// from stdin (used before self-suspending on SIGTSTP). Start may be called
// again later on SIGCONT.
func (f *stdinForwarder) Pause() {
	if f == nil {
		return
	}
	f.mu.Lock()
	if !f.running {
		f.mu.Unlock()
		return
	}
	closeCW := f.closeCancelW
	done := f.done
	f.mu.Unlock()

	closeCW()
	<-done
}

// Stop permanently halts forwarding and waits for the poll goroutine to exit.
func (f *stdinForwarder) Stop() {
	if f == nil {
		return
	}
	f.mu.Lock()
	f.stopped = true
	if !f.running {
		f.mu.Unlock()
		return
	}
	closeCW := f.closeCancelW
	done := f.done
	f.mu.Unlock()

	closeCW()
	<-done
}

func (f *stdinForwarder) pump(srcFD, cancelFD int) {
	buf := make([]byte, 1024)
	fds := []unix.PollFd{
		{Fd: int32(srcFD), Events: unix.POLLIN},
		{Fd: int32(cancelFD), Events: unix.POLLIN},
	}

	for {
		fds[0].Revents = 0
		fds[1].Revents = 0
		_, err := unix.Poll(fds, -1)
		if err != nil {
			if errors.Is(err, unix.EINTR) {
				continue
			}
			return
		}
		if fds[1].Revents != 0 {
			return
		}
		if fds[0].Revents&unix.POLLNVAL != 0 {
			return
		}
		if fds[0].Revents&unix.POLLIN != 0 {
			n, rerr := unix.Read(srcFD, buf)
			if rerr != nil {
				if errors.Is(rerr, unix.EINTR) {
					continue
				}
				return
			}
			if n == 0 {
				return
			}
			if err := writeAll(f.dst, buf[:n]); err != nil {
				return
			}
			continue
		}
		if fds[0].Revents&(unix.POLLHUP|unix.POLLERR) != 0 {
			return
		}
	}
}

func writeAll(dst io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := dst.Write(data)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}
