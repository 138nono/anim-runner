//go:build windows

package terminal

import (
	"os"
	"os/signal"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const winKeyEventType uint16 = 0x0001

// winInputRecord matches the Win32 INPUT_RECORD layout for KEY_EVENT_RECORD
// (20 bytes on both amd64 and arm64 Windows).
type winInputRecord struct {
	EventType       uint16
	_               uint16
	KeyDown         int32
	RepeatCount     uint16
	VirtualKeyCode  uint16
	VirtualScanCode uint16
	UnicodeChar     uint16
	ControlKeyState uint32
}

// Compile-time check that winInputRecord matches the 20-byte Win32 INPUT_RECORD ABI.
var _ [20]byte = [unsafe.Sizeof(winInputRecord{})]byte{}

var (
	kernel32DLL                 = windows.NewLazySystemDLL("kernel32.dll")
	procGetNumberOfConsoleInput = kernel32DLL.NewProc("GetNumberOfConsoleInputEvents")
	procPeekConsoleInputW       = kernel32DLL.NewProc("PeekConsoleInputW")
	procReadConsoleInputW       = kernel32DLL.NewProc("ReadConsoleInputW")
)

// ProbeSixel queries the attached Windows console with DA1 (`\x1b[c`) and
// reports whether the terminal advertises Sixel graphics support (attribute `4`).
//
// Legacy consoles that do not support both ENABLE_VIRTUAL_TERMINAL_PROCESSING
// and ENABLE_VIRTUAL_TERMINAL_INPUT return (false, nil) without emitting any
// escape sequences. Pre-existing queued key events (typeahead) also abort the
// probe without consuming input. If os.Interrupt or SIGTERM arrives during the
// probe, console modes are restored and (false, sig) is returned so callers can
// abort cleanly without starting child processes.
func ProbeSixel(inFD, outFD uintptr, timeout time.Duration) (bool, os.Signal) {
	if timeout <= 0 {
		timeout = DefaultDA1Timeout
	}
	if !IsTerminal(inFD) || !IsTerminal(outFD) {
		return false, nil
	}

	inHandle := windows.Handle(inFD)
	outHandle := windows.Handle(outFD)

	cancelEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return false, nil
	}
	defer func() {
		_ = windows.CloseHandle(cancelEvent)
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	stopWatch := make(chan struct{})
	watchDone := make(chan struct{})
	var caughtSig os.Signal
	go func() {
		defer close(watchDone)
		select {
		case sig := <-sigCh:
			caughtSig = sig
			_ = windows.SetEvent(cancelEvent)
		case <-stopWatch:
		}
	}()

	result := probeSixelWindows(inFD, outFD, inHandle, outHandle, cancelEvent, timeout)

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
		return false, caughtSig
	}
	return result, nil
}

func probeSixelWindows(inFD, outFD uintptr, inHandle, outHandle, cancelEvent windows.Handle, timeout time.Duration) bool {
	outGuard := NewOutputGuard(outFD)
	if err := outGuard.Enable(); err != nil {
		return false
	}
	defer outGuard.Restore()

	inGuard := NewInputGuard(inFD)
	if err := inGuard.Enable(); err != nil || !inGuard.Active() {
		return false
	}
	defer inGuard.Close()

	// Verify ENABLE_VIRTUAL_TERMINAL_INPUT is actually active; older console hosts
	// fall back without it in InputGuard.Enable and would not deliver VT responses.
	var inMode uint32
	if err := windows.GetConsoleMode(inHandle, &inMode); err != nil {
		return false
	}
	if inMode&windows.ENABLE_VIRTUAL_TERMINAL_INPUT == 0 {
		return false
	}

	// Abort before writing DA1 if user key events are already queued (typeahead).
	if hasPendingWinKeyInput(inHandle) {
		return false
	}

	queryUTF16, err := windows.UTF16FromString(DA1Query)
	if err != nil || len(queryUTF16) <= 1 {
		return false
	}
	if !writeDA1Windows(outHandle, queryUTF16[:len(queryUTF16)-1]) {
		return false
	}

	deadline := time.Now().Add(timeout)
	buf := make([]byte, 0, 64)
	records := make([]winInputRecord, 32)
	handles := []windows.Handle{inHandle, cancelEvent}

	for len(buf) < maxDA1ResponseBytes {
		rem := time.Until(deadline)
		if rem <= 0 {
			return false
		}
		ms := uint32(rem.Milliseconds())
		if ms == 0 {
			ms = 1
		}

		waitRes, werr := windows.WaitForMultipleObjects(handles, false, ms)
		if werr != nil || waitRes != windows.WAIT_OBJECT_0 {
			return false
		}

		avail, ok := winConsoleInputCount(inHandle)
		if !ok {
			return false
		}
		if avail == 0 {
			continue
		}
		toRead := int(avail)
		if toRead > len(records) {
			toRead = len(records)
		}

		nRead, rok := readWinConsoleInput(inHandle, records[:toRead])
		if !rok || nRead == 0 {
			return false
		}
		for i := 0; i < nRead && len(buf) < maxDA1ResponseBytes; i++ {
			rec := records[i]
			if rec.EventType != winKeyEventType || rec.KeyDown == 0 {
				continue
			}
			ch := rec.UnicodeChar
			if ch == 0 || ch >= 0x80 {
				continue
			}
			repeat := int(rec.RepeatCount)
			if repeat <= 0 {
				repeat = 1
			}
			for r := 0; r < repeat && len(buf) < maxDA1ResponseBytes; r++ {
				buf = append(buf, byte(ch))
			}
		}

		if found, hasSixel := ParseDA1Sixel(buf); found {
			return hasSixel
		}
	}

	return false
}

func writeDA1Windows(h windows.Handle, data []uint16) bool {
	for len(data) > 0 {
		var written uint32
		if err := windows.WriteConsole(h, &data[0], uint32(len(data)), &written, nil); err != nil {
			return false
		}
		if written == 0 || int(written) > len(data) {
			return false
		}
		data = data[written:]
	}
	return true
}

func winConsoleInputCount(h windows.Handle) (uint32, bool) {
	var count uint32
	r1, _, _ := procGetNumberOfConsoleInput.Call(uintptr(h), uintptr(unsafe.Pointer(&count)))
	return count, r1 != 0
}

func hasPendingWinKeyInput(h windows.Handle) bool {
	count, ok := winConsoleInputCount(h)
	if !ok {
		return true
	}
	if count == 0 {
		return false
	}
	if count > 64 {
		return true
	}
	recs := make([]winInputRecord, count)
	var readCount uint32
	r1, _, _ := procPeekConsoleInputW.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&recs[0])),
		uintptr(len(recs)),
		uintptr(unsafe.Pointer(&readCount)),
	)
	if r1 == 0 {
		return true
	}
	for i := uint32(0); i < readCount; i++ {
		if recs[i].EventType == winKeyEventType && recs[i].KeyDown != 0 && recs[i].UnicodeChar != 0 {
			return true
		}
	}
	return false
}

func readWinConsoleInput(h windows.Handle, dst []winInputRecord) (int, bool) {
	if len(dst) == 0 {
		return 0, true
	}
	var readCount uint32
	r1, _, _ := procReadConsoleInputW.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&dst[0])),
		uintptr(len(dst)),
		uintptr(unsafe.Pointer(&readCount)),
	)
	return int(readCount), r1 != 0
}
