//go:build unix

package proc

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// psTime is how `ps -o lstart=` prints a process's start in the C locale.
const psTime = "Mon Jan _2 15:04:05 2006"

// startedAs reports whether the process pid started at start, a time as ps
// prints it in UTC, by asking ps as Claude Code does. Two seconds apart is
// the same: Linux's ps works a start out from the time the system has been
// up, and rounds.
func startedAs(pid int, start string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ps", "-o", "lstart=", "-p", strconv.Itoa(pid))
	cmd.Env = append(os.Environ(), "LC_ALL=C", "TZ=UTC")
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	now, errNow := time.Parse(psTime, strings.TrimSpace(string(out)))
	then, errThen := time.Parse(psTime, strings.TrimSpace(start))
	return errNow == nil && errThen == nil && now.Sub(then).Abs() <= 2*time.Second
}
