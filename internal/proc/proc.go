// Package proc names a running process by its id and its start time, and
// waits for one to end. The start time tells a process that has ended from a
// new one given the same id: Windows reuses ids within moments.
package proc

import (
	"fmt"
	"strconv"
	"strings"
)

// Process is a process's id and its start time, in the system's own units.
// A start time of 0 is unknown: then the id alone names the process.
type Process struct {
	PID   int
	Start uint64
}

// String is the form a part's marker file holds: "pid start".
func (p Process) String() string {
	return fmt.Sprintf("%d %d", p.PID, p.Start)
}

// Recorded reports whether the process pid is running and is the one that
// started at start, as Claude Code records it (procStart in its list of
// sessions): in digits, the system's own units, as Process.Start holds them;
// or in words, as `ps -o lstart=` prints it in UTC. A start it can't compare
// is no match.
func Recorded(pid int, start string) bool {
	if pid <= 0 || start == "" {
		return false
	}
	if n, err := strconv.ParseUint(start, 10, 64); err == nil {
		return n > 0 && Process{PID: pid, Start: n}.Alive()
	}
	return Process{PID: pid}.Alive() && startedAs(pid, start)
}

// Parse reads a marker's "pid start", or a bare "pid".
func Parse(s string) (Process, bool) {
	fields := strings.Fields(s)
	if len(fields) == 0 || len(fields) > 2 {
		return Process{}, false
	}
	pid, err := strconv.Atoi(fields[0])
	if err != nil || pid <= 0 {
		return Process{}, false
	}
	p := Process{PID: pid}
	if len(fields) == 2 {
		if p.Start, err = strconv.ParseUint(fields[1], 10, 64); err != nil {
			return Process{}, false
		}
	}
	return p, true
}
