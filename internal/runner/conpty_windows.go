//go:build windows

package runner

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	conptyCloseFastRetryWindow = 250 * time.Millisecond
	conptyCloseSlowRetryStep   = 10 * time.Millisecond
)

var (
	errConPTYUnsupported = errors.New("windows ConPTY API is unavailable on this OS version")

	modKernel32                   = windows.NewLazySystemDLL("kernel32.dll")
	procCreatePseudoConsoleCheck  = modKernel32.NewProc("CreatePseudoConsole")
	procResizePseudoConsoleCheck  = modKernel32.NewProc("ResizePseudoConsole")
	procClosePseudoConsoleCheck   = modKernel32.NewProc("ClosePseudoConsole")
	procUpdateProcThreadAttribute = modKernel32.NewProc("UpdateProcThreadAttribute")
)

func conptySupported() bool {
	return procCreatePseudoConsoleCheck.Find() == nil &&
		procResizePseudoConsoleCheck.Find() == nil &&
		procClosePseudoConsoleCheck.Find() == nil &&
		procUpdateProcThreadAttribute.Find() == nil
}

// updatePseudoConsoleAttribute sets PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE using a
// direct syscall so the raw HPCON handle value is passed as uintptr without
// ever converting a kernel handle into a Go unsafe.Pointer.
func updatePseudoConsoleAttribute(list *windows.ProcThreadAttributeList, hpc windows.Handle) error {
	r1, _, e1 := procUpdateProcThreadAttribute.Call(
		uintptr(unsafe.Pointer(list)),
		0,
		uintptr(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE),
		uintptr(hpc),
		unsafe.Sizeof(hpc),
		0,
		0,
	)
	if r1 == 0 {
		if e1 != nil && !errors.Is(e1, syscall.Errno(0)) {
			return e1
		}
		return errors.New("UpdateProcThreadAttribute failed")
	}
	return nil
}

type conptyProcess struct {
	mu         sync.Mutex
	hpc        windows.Handle
	hpcClosed  bool
	procHandle windows.Handle
	jobHandle  windows.Handle
	terminated atomic.Bool

	inMu      sync.RWMutex
	inWrite   windows.Handle
	inClosing atomic.Bool

	outMu      sync.RWMutex
	outRead    windows.Handle
	outClosing atomic.Bool

	closeOnce sync.Once
	hpcOnce   sync.Once
	hpcDone   chan struct{}
}

func startConPTY(command string, args []string, coord windows.Coord) (*conptyProcess, error) {
	if !conptySupported() {
		return nil, errConPTYUnsupported
	}

	resolvedPath, err := exec.LookPath(command)
	if err != nil {
		return nil, err
	}

	// Validate and construct the launch spec before allocating any ConPTY handles.
	appName, cmdLine, err := buildWindowsLaunchSpec(resolvedPath, args, os.Getenv("ComSpec"))
	if err != nil {
		return nil, err
	}

	var ptyInRead, ptyInWrite windows.Handle
	if err := windows.CreatePipe(&ptyInRead, &ptyInWrite, nil, 0); err != nil {
		return nil, fmt.Errorf("create ConPTY input pipe: %w", err)
	}
	var ptyOutRead, ptyOutWrite windows.Handle
	if err := windows.CreatePipe(&ptyOutRead, &ptyOutWrite, nil, 0); err != nil {
		_ = windows.CloseHandle(ptyInRead)
		_ = windows.CloseHandle(ptyInWrite)
		return nil, fmt.Errorf("create ConPTY output pipe: %w", err)
	}

	var hpc windows.Handle
	if err := windows.CreatePseudoConsole(coord, ptyInRead, ptyOutWrite, 0, &hpc); err != nil {
		_ = windows.CloseHandle(ptyInRead)
		_ = windows.CloseHandle(ptyInWrite)
		_ = windows.CloseHandle(ptyOutRead)
		_ = windows.CloseHandle(ptyOutWrite)
		return nil, fmt.Errorf("CreatePseudoConsole: %w", err)
	}

	// Close the ConPTY-side pipe ends in the parent immediately so ClosePseudoConsole
	// reliably delivers EOF to ptyOutRead without deadlocking.
	_ = windows.CloseHandle(ptyInRead)
	_ = windows.CloseHandle(ptyOutWrite)

	// Close both parent pipe ends BEFORE ClosePseudoConsole on startup failure so
	// conhost cannot block trying to flush initial VT output into an unread pipe.
	cleanupPTY := func() {
		_ = windows.CloseHandle(ptyInWrite)
		_ = windows.CloseHandle(ptyOutRead)
		windows.ClosePseudoConsole(hpc)
	}

	attrList, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		cleanupPTY()
		return nil, fmt.Errorf("NewProcThreadAttributeList: %w", err)
	}
	defer attrList.Delete()

	if err := updatePseudoConsoleAttribute(attrList.List(), hpc); err != nil {
		cleanupPTY()
		return nil, fmt.Errorf("attach ConPTY attribute: %w", err)
	}

	var appNamePtr *uint16
	if appName != "" {
		if resolvedApp, lookErr := exec.LookPath(appName); lookErr == nil {
			appName = resolvedApp
		}
		if ptr, perr := windows.UTF16PtrFromString(appName); perr == nil {
			appNamePtr = ptr
		}
	}
	cmdLinePtr, err := windows.UTF16PtrFromString(cmdLine)
	if err != nil {
		cleanupPTY()
		return nil, fmt.Errorf("encode command line: %w", err)
	}

	envBlock := buildWindowsEnvBlock(os.Environ())

	var si windows.StartupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	si.ProcThreadAttributeList = attrList.List()

	var pi windows.ProcessInformation
	creationFlags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_SUSPENDED)
	err = windows.CreateProcess(
		appNamePtr,
		cmdLinePtr,
		nil,
		nil,
		false,
		creationFlags,
		&envBlock[0],
		nil,
		&si.StartupInfo,
		&pi,
	)
	runtime.KeepAlive(attrList)
	runtime.KeepAlive(envBlock)
	if err != nil {
		cleanupPTY()
		return nil, fmt.Errorf("CreateProcess: %w", err)
	}

	jobHandle := createKillOnCloseJob(pi.Process)
	if _, err := windows.ResumeThread(pi.Thread); err != nil {
		_ = windows.TerminateProcess(pi.Process, 1)
		_ = windows.CloseHandle(pi.Thread)
		_ = windows.CloseHandle(pi.Process)
		if jobHandle != 0 {
			_ = windows.CloseHandle(jobHandle)
		}
		cleanupPTY()
		return nil, fmt.Errorf("ResumeThread: %w", err)
	}
	_ = windows.CloseHandle(pi.Thread)

	return &conptyProcess{
		hpc:        hpc,
		inWrite:    ptyInWrite,
		outRead:    ptyOutRead,
		procHandle: pi.Process,
		jobHandle:  jobHandle,
		hpcDone:    make(chan struct{}),
	}, nil
}

func createKillOnCloseJob(proc windows.Handle) windows.Handle {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
		},
	}
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	return job
}

// releaseJobLimit clears JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE so background
// daemons spawned by a normally-exiting command (e.g. Gradle, MSBuild, git
// fsmonitor) are not killed when anim-runner closes the job handle.
func releaseJobLimit(job windows.Handle) {
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	_, _ = windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	)
}

func (c *conptyProcess) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	c.outMu.RLock()
	defer c.outMu.RUnlock()
	if c.outClosing.Load() || c.outRead == 0 {
		return 0, os.ErrClosed
	}
	var n uint32
	err := windows.ReadFile(c.outRead, p, &n, nil)
	return int(n), err
}

// CloseOutput cancels any blocked ReadFile on outRead (retrying CancelIoEx to
// eliminate TOCTOU races) and closes the output pipe handle safely.
func (c *conptyProcess) CloseOutput() {
	if c.outClosing.Swap(true) {
		return
	}
	closePipeWithCancel(&c.outMu, &c.outRead)
}

func (c *conptyProcess) WriteInput(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	c.inMu.RLock()
	defer c.inMu.RUnlock()
	if c.inClosing.Load() || c.inWrite == 0 {
		return 0, os.ErrClosed
	}
	var n uint32
	err := windows.WriteFile(c.inWrite, p, &n, nil)
	return int(n), err
}

// CloseInput cancels any blocked WriteFile on inWrite (retrying CancelIoEx to
// eliminate TOCTOU races) and closes the input pipe handle safely.
func (c *conptyProcess) CloseInput() {
	if c.inClosing.Swap(true) {
		return
	}
	closePipeWithCancel(&c.inMu, &c.inWrite)
}

// closePipeWithCancel repeatedly invokes CancelIoEx while attempting TryLock on
// mu so concurrent in-flight ReadFile/WriteFile calls exit promptly without
// deadlocking against exclusive handle closure (even under extreme preemption).
func closePipeWithCancel(mu *sync.RWMutex, handlePtr *windows.Handle) {
	mu.RLock()
	h := *handlePtr
	mu.RUnlock()

	fastDeadline := time.Now().Add(conptyCloseFastRetryWindow)
	for !mu.TryLock() {
		if h != 0 {
			_ = windows.CancelIoEx(h, nil)
		}
		if time.Now().Before(fastDeadline) {
			time.Sleep(time.Millisecond)
		} else {
			time.Sleep(conptyCloseSlowRetryStep)
		}
	}
	h = *handlePtr
	*handlePtr = 0
	mu.Unlock()
	if h != 0 {
		_ = windows.CloseHandle(h)
	}
}

func (c *conptyProcess) Resize(coord windows.Coord) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.hpcClosed || c.hpc == 0 {
		return os.ErrClosed
	}
	return windows.ResizePseudoConsole(c.hpc, coord)
}

func (c *conptyProcess) SendCtrlC() error {
	_, err := c.WriteInput([]byte{0x03})
	return err
}

func (c *conptyProcess) Terminate(exitCode uint32) {
	c.terminated.Store(true)
	c.mu.Lock()
	job := c.jobHandle
	proc := c.procHandle
	c.mu.Unlock()

	if job != 0 {
		if err := windows.TerminateJobObject(job, exitCode); err == nil {
			return
		}
	}
	if proc != 0 {
		_ = windows.TerminateProcess(proc, exitCode)
	}
}

func (c *conptyProcess) Wait() (int, error) {
	if _, err := windows.WaitForSingleObject(c.procHandle, windows.INFINITE); err != nil {
		return 1, err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(c.procHandle, &code); err != nil {
		return 1, err
	}
	return int(code), nil
}

// ClosePseudoConsoleAsync closes the ConPTY handle on a background goroutine.
// Call this while the output reader goroutine is still draining outRead so
// ConPTY can flush remaining buffered output and close the pipe cleanly.
func (c *conptyProcess) ClosePseudoConsoleAsync() <-chan struct{} {
	c.hpcOnce.Do(func() {
		c.mu.Lock()
		c.hpcClosed = true
		hpc := c.hpc
		c.hpc = 0
		c.mu.Unlock()

		go func() {
			defer close(c.hpcDone)
			if hpc != 0 {
				windows.ClosePseudoConsole(hpc)
			}
		}()
	})
	return c.hpcDone
}

func (c *conptyProcess) Close() {
	c.closeOnce.Do(func() {
		c.CloseInput()
		c.CloseOutput()
		c.ClosePseudoConsoleAsync()

		c.mu.Lock()
		procHandle := c.procHandle
		c.procHandle = 0
		jobHandle := c.jobHandle
		c.jobHandle = 0
		c.mu.Unlock()

		if procHandle != 0 {
			_ = windows.CloseHandle(procHandle)
		}
		if jobHandle != 0 {
			if !c.terminated.Load() {
				releaseJobLimit(jobHandle)
			}
			_ = windows.CloseHandle(jobHandle)
		}
	})
}

func computeConPTYCoord(termW, termH, footerRows int) windows.Coord {
	cols, rows := computeManagedDimensions(termW, termH, footerRows)
	return windows.Coord{
		X: clampInt16(cols),
		Y: clampInt16(rows),
	}
}

func clampInt16(v int) int16 {
	if v < 1 {
		return 1
	}
	if v > 32767 {
		return 32767
	}
	return int16(v)
}
