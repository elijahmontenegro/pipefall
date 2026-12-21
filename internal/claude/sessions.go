package claude

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/elijahmontenegro/pipefall/internal/proc"
)

// SessionsList is the folder where Claude Code lists the sessions running
// now: a file for each process, <pid>.json, which goes when the process ends
// as it should. The .key files beside them are secrets, and never read.
func SessionsList() string { return filepath.Join(Home(), "sessions") }

// Live reports whether a session is running now: whether Claude Code lists it
// with a process that is running, and that is the one listed, by when it
// started. A process that was killed leaves its file behind. A session whose
// file is missing, or can't be read, is not live.
func Live(session string) bool {
	if session == "" {
		return false
	}
	entries, _ := os.ReadDir(SessionsList())
	for _, entry := range entries {
		if entry.IsDir() || !MatchName(entry.Name(), "", ".json") {
			continue
		}
		pid, err := strconv.Atoi(Stem(entry.Name()))
		if err != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join(SessionsList(), entry.Name()))
		if err != nil {
			continue
		}
		var listed struct {
			Session string `json:"sessionId"`
			Start   string `json:"procStart"`
		}
		if json.Unmarshal(data, &listed) == nil && listed.Session == session && proc.Recorded(pid, listed.Start) {
			return true
		}
	}
	return false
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
