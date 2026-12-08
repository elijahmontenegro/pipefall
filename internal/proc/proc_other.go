//go:build unix && !linux

package proc

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// Self is this process. Its start time is unknown here: macOS and the BSDs
// hand out ids in turn, so one is not reused within the moments a handover
// takes.
func Self() Process {
	return Process{PID: os.Getpid()}
}

// Wait returns once the process has ended, or after timeout.
func (p Process) Wait(timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if syscall.Kill(p.PID, 0) != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Alive reports whether a process has the id: one that is not this user's
// still answers, refusing the signal.
func (p Process) Alive() bool {
	err := syscall.Kill(p.PID, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// Detach makes cmd start in a session of its own, so that it goes on after the
// hook that starts it has ended.
func Detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
