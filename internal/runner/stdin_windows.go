//go:build windows

package runner

import (
	"errors"
	"io"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"

	"github.com/138nono/anim-runner/internal/terminal"
	"golang.org/x/sys/windows"
)

const (
	windowsStdinCancelRetryInterval = 20 * time.Millisecond
	windowsStdinStopTimeout         = 500 * time.Millisecond
)

// stdinForwarder copies input from a Windows console (via UTF-16 ReadConsoleW
// converted to UTF-8, independent of OEM/CP932 code pages) or pipe *os.File
// into the ConPTY input pipe with leak-free cancellation via an event handle
// and CancelIoEx.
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
			// Always close the event handle owned by this goroutine under f.mu so
			// Stop() can safely SetEvent under f.mu without ever leaking or
			// double-closing, even on natural exit or Stop() timeout.
			if f.cancelEvent == ev && ev != 0 {
				_ = windows.CloseHandle(ev)
				f.cancelEvent = 0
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
	f.stopping.Store(true)
	if f.cancelEvent != 0 {
		_ = windows.SetEvent(f.cancelEvent)
	}
	if !f.running {
		f.mu.Unlock()
		return
	}
	done := f.done
	srcHandle := windows.Handle(f.src.Fd())
	f.mu.Unlock()

	_ = windows.CancelIoEx(srcHandle, nil)

	// Retry CancelIoEx briefly until the reader goroutine observes stopping,
	// eliminating any TOCTOU window between WaitForMultipleObjects and ReadConsole/ReadFile.
	deadline := time.NewTimer(windowsStdinStopTimeout)
	defer deadline.Stop()
	retry := time.NewTicker(windowsStdinCancelRetryInterval)
	defer retry.Stop()

	for {
		select {
		case <-done:
			return
		case <-retry.C:
			_ = windows.CancelIoEx(srcHandle, nil)
		case <-deadline.C:
			return
		}
	}
}

func (f *stdinForwarder) pump(srcHandle, cancelEvent windows.Handle, isConsole bool) {
	if isConsole {
		f.pumpConsole(srcHandle, cancelEvent)
		return
	}
	f.pumpPipe(srcHandle)
}

func (f *stdinForwarder) pumpConsole(srcHandle, cancelEvent windows.Handle) {
	u16Buf := make([]uint16, 512)
	var pendingHigh uint16
	handles := []windows.Handle{srcHandle, cancelEvent}

	for {
		if f.stopping.Load() {
			return
		}
		waitRes, err := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
		if err != nil {
			return
		}
		if waitRes == windows.WAIT_OBJECT_0+1 || f.stopping.Load() {
			return
		}

		var n uint32
		err = windows.ReadConsole(srcHandle, &u16Buf[0], uint32(len(u16Buf)), &n, nil)
		if err != nil {
			// On Windows consoles with ENABLE_PROCESSED_INPUT, Ctrl+C interrupts
			// ReadConsole with ERROR_OPERATION_ABORTED while the child may still
			// prompt (e.g. "Terminate batch job (Y/N)?"). Keep forwarding until Stop().
			if !f.stopping.Load() && errors.Is(err, windows.ERROR_OPERATION_ABORTED) {
				continue
			}
			return
		}
		if n == 0 {
			// Ctrl+C can also complete ReadConsole with n == 0 on Windows consoles.
			if !f.stopping.Load() {
				continue
			}
			return
		}
		if f.stopping.Load() {
			return
		}

		units := u16Buf[:n]
		if pendingHigh != 0 {
			combined := make([]uint16, 0, len(units)+1)
			combined = append(combined, pendingHigh)
			combined = append(combined, units...)
			units = combined
			pendingHigh = 0
		}
		if last := units[len(units)-1]; last >= 0xD800 && last <= 0xDBFF {
			pendingHigh = last
			units = units[:len(units)-1]
			if len(units) == 0 {
				continue
			}
		}

		utf8Data := []byte(string(utf16.Decode(units)))
		if len(utf8Data) == 0 {
			continue
		}
		if err := writeAllFunc(f.writeFn, utf8Data); err != nil {
			return
		}
	}
}

func (f *stdinForwarder) pumpPipe(srcHandle windows.Handle) {
	buf := make([]byte, 1024)
	for {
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
