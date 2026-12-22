package logs

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/elijahmontenegro/pipefall/internal/claude"
)

// Named is the log of the session id names, as a transcript names one on a
// "- session:" line, looked for from the log at from: beside it, then in its
// project, among the sessions and the agents each of them started, then in
// every project (Resolve). Agents of one charge are often started by
// different sessions, a `claude -p` each or a session started again, and
// each session keeps its agents' logs in a folder of its own, so the log
// beside from is not enough. An id holding a path separator is a path.
func Named(from, id string) (string, bool) {
	if id == "" || id == "." {
		return "", false
	}
	if !strings.ContainsAny(id, `/\`) {
		if p := filepath.Join(filepath.Dir(from), id+".jsonl"); isFile(p) {
			return p, true
		}
		if p, ok := inProject(claude.ProjectFolder(from), id); ok {
			return p, true
		}
	}
	return Resolve(id, "", true)
}

// inProject is the log named id in the project folder dir: a session's, or that
// of an agent any of its sessions started.
func inProject(dir, id string) (string, bool) {
	if p := filepath.Join(dir, id+".jsonl"); isFile(p) {
		return p, true
	}
	if agent, ok := strings.CutPrefix(id, "agent-"); ok {
		if p := claude.AgentLog(dir, agent); p != "" {
			return p, true
		}
	}
	return "", false
}

// agentLog is the log of the agent whose id key is, whole or the start of
// one, in any case, among the agents the sessions of the project folders
// dirs started: the whole id first, then the newest whose id starts so.
func agentLog(dirs []string, key string) (string, bool) {
	for _, dir := range dirs {
		if p, ok := inProject(dir, key); ok {
			return p, true
		}
	}
	var found []Log
	for _, dir := range dirs {
		for _, path := range claude.AgentLogs(dir) {
			stem := strings.ToLower(claude.Stem(path))
			if stem == key {
				return path, true // on a system that tells cases apart
			}
			if strings.HasPrefix(stem, key) {
				if st, err := os.Stat(path); err == nil {
					found = append(found, Log{Path: path, mtime: seconds(st)})
				}
			}
		}
	}
	if len(found) == 0 {
		return "", false
	}
	return slices.MaxFunc(found, func(a, b Log) int { return cmp.Compare(a.mtime, b.mtime) }).Path, true
}

func isFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// SessionIDs are the ids of the sessions a transcript holds, as its
// "- session: `ID`" lines name them, each once, in order. A line counts at its
// start only: what a session said of another is indented.
func SessionIDs(doc string) []string {
	const lead = "- session: `"
	var ids []string
	end := 0
	for at := 0; at < len(doc); {
		if at >= end && strings.HasPrefix(doc[at:], lead) {
			rest := doc[at+len(lead):]
			if i := strings.IndexByte(rest, '`'); i > 0 {
				if id := rest[:i]; !slices.Contains(ids, id) {
					ids = append(ids, id)
				}
				end = at + len(lead) + i + 1
			}
		}
		i := strings.IndexByte(doc[at:], '\n')
		if i < 0 {
			break
		}
		at += i + 1
	}
	return ids
}
