//go:build windows

package runner

import (
	"io"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/138nono/anim-runner/internal/terminal"
	"golang.org/x/sys/windows"
)

const (
	windowsStdinCancelRetryInterval = 20 * time.Millisecond
	windowsStdinStopTimeout         = 500 * time.Millisecond
)

// stdinForwarder copies bytes from a Windows console or pipe *os.File into the
// ConPTY input pipe with leak-free cancellation via an event handle and CancelIoEx.
type stdinForwarder struct {
	mu          sync.Mutex
	src         *os.File
	writeFn     func([]byte) (int, error)
	isConsole   bool
	running     bool
	stopped     bool
	stopping    atomic.Bool
	cancelEvent windows.Handle
	done        chan struct{}
}

func newStdinForwarder(src *os.File, writeFn func([]byte) (int, error)) *stdinForwarder {
	if src == nil || writeFn == nil {
		return nil
	}
	return &stdinForwarder{
		src:       src,
		writeFn:   writeFn,
		isConsole: terminal.IsTerminal(src.Fd()),
	}
}

func (f *stdinForwarder) Start() {
	if f == nil {
		return
	}
	f.mu.Lock()
	if f.stopped || f.running {
		f.mu.Unlock()
		return
	}

	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		f.mu.Unlock()
		return
	}

	done := make(chan struct{})
	f.running = true
	f.stopping.Store(false)
	f.cancelEvent = ev
	f.done = done
	srcHandle := windows.Handle(f.src.Fd())
	isConsole := f.isConsole
	f.mu.Unlock()

	go func() {
		defer func() {
			f.mu.Lock()
			if f.done == done {
				f.running = false
				f.done = nil
			}
			f.mu.Unlock()
			close(done)
			runtime.KeepAlive(f.src)
		}()

		f.pump(srcHandle, ev, isConsole)
	}()
}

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
	ev := f.cancelEvent
	done := f.done
	srcHandle := windows.Handle(f.src.Fd())
	f.stopping.Store(true)
	f.mu.Unlock()

	if ev != 0 {
		_ = windows.SetEvent(ev)
	}
	_ = windows.CancelIoEx(srcHandle, nil)

	// Retry CancelIoEx briefly until the reader goroutine observes stopping,
	// eliminating any TOCTOU window between WaitForMultipleObjects and ReadFile.
	deadline := time.NewTimer(windowsStdinStopTimeout)
	defer deadline.Stop()
	retry := time.NewTicker(windowsStdinCancelRetryInterval)
	defer retry.Stop()

waitLoop:
	for {
		select {
		case <-done:
			break waitLoop
		case <-retry.C:
			_ = windows.CancelIoEx(srcHandle, nil)
		case <-deadline.C:
			break waitLoop
		}
	}

	f.mu.Lock()
	if f.cancelEvent == ev && ev != 0 {
		// Only close the event handle once the goroutine has exited.
		select {
		case <-done:
			_ = windows.CloseHandle(ev)
			f.cancelEvent = 0
		default:
		}
	}
	f.mu.Unlock()
}

func (f *stdinForwarder) pump(srcHandle, cancelEvent windows.Handle, isConsole bool) {
	buf := make([]byte, 1024)
	handles := []windows.Handle{srcHandle, cancelEvent}

	for {
		if f.stopping.Load() {
			return
		}
		if isConsole {
			waitRes, err := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
			if err != nil {
				return
			}
			if waitRes == windows.WAIT_OBJECT_0+1 || f.stopping.Load() {
				return
			}
		}
		if f.stopping.Load() {
			return
		}
		var n uint32
		err := windows.ReadFile(srcHandle, buf, &n, nil)
		if err != nil || n == 0 {
			return
		}
		if f.stopping.Load() {
			return
		}
		if err := writeAllFunc(f.writeFn, buf[:n]); err != nil {
			return
		}
	}
}

func writeAllFunc(writeFn func([]byte) (int, error), data []byte) error {
	for len(data) > 0 {
		n, err := writeFn(data)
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
