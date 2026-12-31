package claude

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
)

// Where the logs of the agents that a session starts are: in a folder beside the
// session's own log, named for it, under subagents. An agent that a workflow
// started has its log in a folder of that run's, workflows/<run>, under the same.
// Each is agent-<id>.jsonl, with the agent's meta file beside it. Only this file
// knows these folders.
const (
	agentsFolder = "subagents"
	runsFolder   = "workflows"
	// journalFile is where a run records what became of each of its agents.
	journalFile = "journal.jsonl"
)

// startedBy is the folder of the session that started the agent whose log is at
// path; ok is false when path is no agent's log.
func startedBy(path string) (session string, ok bool) {
	folder := filepath.Dir(path)
	if runs := filepath.Dir(folder); filepath.Base(runs) == runsFolder {
		folder = filepath.Dir(runs)
	}
	return filepath.Dir(folder), filepath.Base(folder) == agentsFolder && MatchName(filepath.Base(path), "agent-", ".jsonl")
}

// IsAgent reports whether the log at path is an agent's.
func IsAgent(path string) bool {
	_, ok := startedBy(filepath.Clean(path))
	return ok
}

// SessionLog is the log of the session that a log is of: an agent's is of the
// session that started it, and a session's is itself.
func SessionLog(path string) string {
	path = filepath.Clean(path)
	if session, ok := startedBy(path); ok {
		return session + ".jsonl"
	}
	return path
}

// ProjectFolder is the folder of the project's sessions, from the log of one of
// them or of an agent.
func ProjectFolder(path string) string { return filepath.Dir(SessionLog(path)) }

// sessionFolders are the folders of a project's sessions, each beside its log.
func sessionFolders(projectFolder string) []string {
	var folders []string
	entries, _ := os.ReadDir(projectFolder)
	for _, entry := range entries {
		if !MatchName(entry.Name(), "", ".jsonl") {
			folders = append(folders, filepath.Join(projectFolder, entry.Name()))
		}
	}
	return folders
}

// logFolders are the folders that the agents of sessions, given by their folders,
// have their logs in: each session's own, where nearly every agent's is, and then
// its workflows' runs'.
func logFolders(sessions []string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for _, session := range sessions {
			if !yield(filepath.Join(session, agentsFolder)) {
				return
			}
		}
		for _, session := range sessions {
			runs := filepath.Join(session, agentsFolder, runsFolder)
			entries, _ := os.ReadDir(runs)
			for _, run := range entries {
				if !yield(filepath.Join(runs, run.Name())) {
					return
				}
			}
		}
	}
}

// logIn is the log of the agent id in one of the folders, or "".
func logIn(folders iter.Seq[string], id string) string {
	for folder := range folders {
		if log := filepath.Join(folder, "agent-"+id+".jsonl"); Exists(log) {
			return log
		}
	}
	return ""
}

// AgentLogs are the logs of the agents that a project's sessions started.
func AgentLogs(projectFolder string) []string { return logsIn(sessionFolders(projectFolder)) }

// AgentLogsOf are the logs of the agents that the session whose log is at sessionLog
// started.
func AgentLogsOf(sessionLog string) []string {
	return logsIn([]string{strings.TrimSuffix(SessionLog(sessionLog), ".jsonl")})
}

// logsIn are the logs of the agents of sessions, given by their folders.
func logsIn(sessions []string) []string {
	folders := slices.Collect(logFolders(sessions))
	found := make([][]string, len(folders))
	AtOnce(len(folders), func(i int) {
		entries, _ := os.ReadDir(folders[i])
		for _, entry := range entries {
			if MatchName(entry.Name(), "agent-", ".jsonl") {
				found[i] = append(found[i], filepath.Join(folders[i], entry.Name()))
			}
		}
	})
	return slices.Concat(found...)
}

// AgentLog is an agent's log, in whichever session of the project started it, or
// "" while there is none.
func AgentLog(projectFolder, id string) string {
	return logIn(logFolders(sessionFolders(projectFolder)), id)
}

// AgentLogOf is the log of an agent that the session whose log is at sessionLog
// started. While there is none, it is where one will be that the session starts
// itself.
func AgentLogOf(sessionLog, id string) string {
	session := strings.TrimSuffix(sessionLog, ".jsonl")
	if log := logIn(logFolders([]string{session}), id); log != "" {
		return log
	}
	return NewAgentLog(sessionLog, id)
}

// NewAgentLog is where the log of an agent will be that a session starts itself.
func NewAgentLog(sessionLog, id string) string {
	return filepath.Join(strings.TrimSuffix(sessionLog, ".jsonl"), agentsFolder, "agent-"+id+".jsonl")
}

// AtOnce calls fn with each number below n, several at a time. A project can hold a
// thousand agents and more, and an agent's start waits while each is looked at: the
// time that takes is the system's, to open files, and it opens many at once as fast
// as one.
//
// A panic in one is AtOnce's own, once the rest are done. No one else could recover
// from it: Go ends a program for a panic in any goroutine, with the exit status 2,
// which Claude Code takes from a hook for "block".
func AtOnce(n int, fn func(i int)) {
	next := make(chan int)
	var wg sync.WaitGroup
	var first sync.Once
	var failed error
	call := func(i int) {
		defer func() {
			if v := recover(); v != nil {
				first.Do(func() { failed = fmt.Errorf("%v\n%s", v, debug.Stack()) })
			}
		}()
		fn(i)
	}
	for range min(16, n) {
		wg.Go(func() {
			for i := range next {
				call(i)
			}
		})
	}
	for i := range n {
		next <- i
	}
	close(next)
	wg.Wait()
	if failed != nil {
		panic(failed)
	}
}

// EndedInItsRun reports whether a workflow's run recorded the end of the agent
// whose log this is: what it returned, or that it failed. The session records the
// end of the run alone.
func EndedInItsRun(log string) bool {
	run := filepath.Dir(log)
	if filepath.Base(filepath.Dir(run)) != runsFolder {
		return false
	}
	journal, _ := os.ReadFile(filepath.Join(run, journalFile))
	id := strings.TrimPrefix(Stem(log), "agent-")
	for line := range bytes.Lines(journal) {
		var r struct {
			Type  string `json:"type"`
			Agent string `json:"agentId"`
		}
		if bytes.Contains(line, []byte(id)) && json.Unmarshal(line, &r) == nil && r.Agent == id && r.Type != "started" {
			return true
		}
	}
	return false
}

// AgentType is the type of the agent whose log this is: as its meta file says,
// or, where that can't be read, as the SubagentStart hook that the log records near
// its start says, or "". A restart once left an agent's meta file as nothing but
// null bytes, and the agent was passed over for an older one.
func AgentType(log string) string {
	fields := meta(log)
	if fields == nil {
		return hookType(log)
	}
	agentType, _ := fields["agentType"].(string)
	return agentType
}

// AgentName is the name that Claude gave the agent whose log this is, by which it can
// message it, or "". Few have one.
func AgentName(log string) string {
	name, _ := meta(log)["name"].(string)
	return name
}

// meta is what the meta file of an agent's log says, or nil where it can't be read.
func meta(log string) map[string]any {
	data, err := os.ReadFile(MetaFile(log))
	var fields map[string]any
	if err != nil || !utf8.Valid(data) || json.Unmarshal(data, &fields) != nil {
		return nil
	}
	return fields
}

// MetaFile is the meta file Claude Code writes beside an agent's log.
func MetaFile(log string) string {
	return filepath.Join(filepath.Dir(log), Stem(log)+".meta.json")
}

// hookType is the agent type that the first SubagentStart hook recorded in the
// first 50 lines of an agent's log names, or "".
func hookType(log string) string {
	f, err := os.Open(log)
	if err != nil {
		return ""
	}
	defer f.Close()
	mark := []byte(`"hookName":"SubagentStart:`)
	reader := bufio.NewReaderSize(f, 1<<16)
	for range 50 {
		line, err := reader.ReadBytes('\n')
		if _, after, ok := bytes.Cut(line, mark); ok {
			if name, _, ok := bytes.Cut(after, []byte(`"`)); ok {
				return string(name)
			}
		}
		if err != nil {
			return ""
		}
	}
	return ""
}

// HasReplied reports whether a log holds a reply. It reads the log a mebibyte at
// a time and looks for the mark in each. A log that isn't there holds none.
func HasReplied(log string) (bool, error) {
	f, err := os.Open(log)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	mark := []byte(`"type":"assistant"`)
	chunk := make([]byte, 1<<20)
	for {
		n, err := io.ReadFull(f, chunk)
		if bytes.Contains(chunk[:n], mark) {
			return true, nil
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
}
