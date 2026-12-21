package proc

import (
	"os"
	"os/exec"
	"syscall"
	"time"
)

// processQueryLimitedInformation is PROCESS_QUERY_LIMITED_INFORMATION, which
// the syscall package does not name.
const processQueryLimitedInformation = 0x1000

// startOf is a process's creation time, in 100-nanosecond intervals.
func startOf(handle syscall.Handle) (uint64, error) {
	var creation, exit, kernel, user syscall.Filetime
	if err := syscall.GetProcessTimes(handle, &creation, &exit, &kernel, &user); err != nil {
		return 0, err
	}
	return uint64(creation.HighDateTime)<<32 | uint64(creation.LowDateTime), nil
}

// Self is this process.
func Self() Process {
	p := Process{PID: os.Getpid()}
	if handle, err := syscall.GetCurrentProcess(); err == nil {
		p.Start, _ = startOf(handle)
	}
	return p
}

// Wait returns once the process has ended, or after timeout. A process that
// cannot be opened, or that started at another time than p's, has ended.
func (p Process) Wait(timeout time.Duration) {
	handle, err := syscall.OpenProcess(syscall.SYNCHRONIZE|processQueryLimitedInformation, false, uint32(p.PID))
	if err != nil {
		return
	}
	defer syscall.CloseHandle(handle)
	if p.Start != 0 {
		if start, err := startOf(handle); err != nil || start != p.Start {
			return
		}
	}
	syscall.WaitForSingleObject(handle, uint32(timeout/time.Millisecond))
}

// Alive reports whether the process is running. One that cannot be opened,
// or that started at another time than p's, is not.
func (p Process) Alive() bool {
	handle, err := syscall.OpenProcess(syscall.SYNCHRONIZE|processQueryLimitedInformation, false, uint32(p.PID))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(handle)
	if p.Start != 0 {
		if start, err := startOf(handle); err != nil || start != p.Start {
			return false
		}
	}
	event, err := syscall.WaitForSingleObject(handle, 0)
	return err == nil && event == syscall.WAIT_TIMEOUT
}

// startedAs is for a start in words, which only systems with ps have: on
// Windows a process's start is recorded in digits, its creation time.
func startedAs(int, string) bool { return false }

// createNoWindow is CREATE_NO_WINDOW, which the syscall package does not name:
// the process gets a console no one sees, which the programs it runs share.
const createNoWindow = 0x08000000

// Detach makes cmd start in a process group of its own, with no window, so
// that it goes on after the hook that starts it has ended.
func Detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | createNoWindow, HideWindow: true}
}
