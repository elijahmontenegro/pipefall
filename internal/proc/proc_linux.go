package proc

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// stat is a process's state and its start time, in clock ticks since boot,
// from fields 3 and 22 of /proc/<pid>/stat. A process that has ended and not
// yet been reaped still has one, in state Z, as it still answers a signal 0.
func stat(pid int) (state byte, start uint64, ok bool) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, 0, false
	}
	s := string(data)
	// The command's name, in parentheses, may hold spaces and parentheses.
	fields := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
	if len(fields) < 20 || len(fields[0]) != 1 {
		return 0, 0, false
	}
	start, err = strconv.ParseUint(fields[19], 10, 64)
	return fields[0][0], start, err == nil
}

// startOf is a process's start time, in clock ticks since boot.
func startOf(pid int) (uint64, bool) {
	_, start, ok := stat(pid)
	return start, ok
}

// Self is this process.
func Self() Process {
	p := Process{PID: os.Getpid()}
	p.Start, _ = startOf(p.PID)
	return p
}

// Wait returns once the process has ended, or after timeout. A process that
// started at another time than p's has ended.
func (p Process) Wait(timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		start, alive := startOf(p.PID)
		if !alive || (p.Start != 0 && start != p.Start) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Alive reports whether the process is running: not ended, even if not yet
// reaped, and started when p did.
func (p Process) Alive() bool {
	state, start, ok := stat(p.PID)
	return ok && state != 'Z' && (p.Start == 0 || start == p.Start)
}

// Detach makes cmd start in a session of its own, so that it goes on after the
// hook that starts it has ended.
func Detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
