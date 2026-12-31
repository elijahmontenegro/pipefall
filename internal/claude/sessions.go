package claude

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/proc"
)

// SessionsList is the folder where Claude Code lists the sessions running
// now: a file for each process, <pid>.json, which goes when the process ends
// as it should. The .key files beside them are secrets, and never read.
func SessionsList() string { return filepath.Join(Home(), "sessions") }

// Interactive is the kind of a session that lives in the process it was opened in, and
// ends with it: in a terminal, by `claude -p`, in the desktop app, through the Agent SDK.
// A background session is of another kind. It goes from one process to the next, and the
// terminal that shows it can be listed beside it.
const Interactive = "interactive"

// Process is a process that runs a session, as Claude Code lists it.
type Process struct {
	PID  int
	Kind string
	// Began is when it started, or zero where the list doesn't say. It is the process's
	// own: it stays when the process moves on to another session (/clear, /resume).
	Began time.Time
	// Name is what the session is called, by which another session can message it.
	Name string
	// Status is what the session is doing, "idle" for nothing, and Since since when.
	Status string
	Since  time.Time
}

// Running are the processes that run a session now, in the order they began: those that
// Claude Code lists it with that are running, and are the ones listed, by when they
// started. A process that was killed leaves its file behind, and its id may be another's
// by now. What isn't listed, or can't be read, isn't running.
func Running(session string) []Process {
	if session == "" {
		return nil
	}
	var list []Process
	entries, _ := os.ReadDir(SessionsList())
	for _, entry := range entries {
		pid, err := strconv.Atoi(Stem(entry.Name()))
		if err != nil || !MatchName(entry.Name(), "", ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(SessionsList(), entry.Name()))
		if err != nil {
			continue
		}
		var listed struct {
			Session string `json:"sessionId"`
			Start   string `json:"procStart"`
			Kind    string `json:"kind"`
			Name    string `json:"name"`
			Status  string `json:"status"`
			Began   int64  `json:"startedAt"` // in milliseconds, as the next
			Since   int64  `json:"statusUpdatedAt"`
		}
		if Decode(data, &listed) && listed.Session == session && proc.Recorded(pid, listed.Start) {
			list = append(list, Process{pid, listed.Kind, moment(listed.Began), listed.Name, listed.Status, moment(listed.Since)})
		}
	}
	slices.SortStableFunc(list, func(a, b Process) int { return a.Began.Compare(b.Began) })
	return list
}

// moment is a time the list gives in milliseconds, or zero for none.
func moment(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

// Copies are the processes of a session that is running more than once, in each of which
// it goes on as if it were the only one; and nil for any other. That is never meant. A
// session that was opened in a terminal can be opened again in a second one, or stay behind
// in a process whose terminal is gone. But several processes can share a background
// session, as they should, so where one of them is of any other kind than Interactive,
// nothing is wrong.
func Copies(session string) []Process {
	list := Running(session)
	if len(list) < 2 || slices.ContainsFunc(list, func(p Process) bool { return p.Kind != Interactive }) {
		return nil
	}
	return list
}

// SessionName is what a session running now is called, or "".
func SessionName(session string) string {
	for _, p := range Running(session) {
		if p.Name != "" {
			return p.Name
		}
	}
	return ""
}

// ProjectOf is the folder of the project whose sessions are in a folder of
// theirs, or "" when it can't be told: the folder's name is the project's
// path with every other character than a letter or a digit made a hyphen,
// which can't be turned back. The log of a session or an agent in it names
// the folder it ran in, and Claude Code keeps a list of the projects it has
// run in: the one whose key the folder's name is, is the project.
func ProjectOf(sessions, log string) string {
	key := filepath.Base(sessions)
	is := func(dir string) bool {
		got := ProjectKey(dir)
		return got == key || runtime.GOOS == "windows" && strings.EqualFold(got, key)
	}
	if f, err := os.Open(log); err == nil {
		defer f.Close()
		reader := bufio.NewReaderSize(f, 1<<16)
		for range 200 {
			line, err := reader.ReadBytes('\n')
			var record struct {
				Cwd string `json:"cwd"`
			}
			if bytes.Contains(line, []byte(`"cwd"`)) && json.Unmarshal(line, &record) == nil && record.Cwd != "" && is(record.Cwd) {
				return record.Cwd
			}
			if err != nil {
				break
			}
		}
	}
	for _, dir := range Projects() {
		if is(dir) || is(RealPath(dir)) {
			return dir
		}
	}
	return ""
}
