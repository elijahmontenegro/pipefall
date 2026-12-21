package logs

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Named is the log of the session id names, as a transcript names one on a
// "- session:" line, looked for from the log at from: beside it, then in its
// project, among the sessions and the agents each of them started, then in
// every project (Resolve). Agents of one charge are often started by
// different sessions, a `claude -p` each or a session started again, and
// each session keeps its agents' logs in its own subagents folder, so the
// log beside from is not enough. An id holding a path separator is a path.
func Named(from, id string) (string, bool) {
	if id == "" || id == "." {
		return "", false
	}
	if !strings.ContainsAny(id, `/\`) {
		if p := filepath.Join(filepath.Dir(from), id+".jsonl"); isFile(p) {
			return p, true
		}
		if p, ok := inProject(ProjectOf(from), id); ok {
			return p, true
		}
	}
	return Resolve(id, "", true)
}

// ProjectOf is the project folder a log is in: a session's log is in it, an
// agent's in <project>/<session>/subagents.
func ProjectOf(path string) string {
	dir := filepath.Dir(path)
	if filepath.Base(dir) == "subagents" {
		return filepath.Dir(filepath.Dir(dir))
	}
	return dir
}

// inProject is the log named id in the project folder dir: a session's at
// its top, or an agent's in a session's subagents folder.
func inProject(dir, id string) (string, bool) {
	if p := filepath.Join(dir, id+".jsonl"); isFile(p) {
		return p, true
	}
	for _, name := range listDir(dir) {
		if strings.HasSuffix(strings.ToLower(name), ".jsonl") {
			continue
		}
		if p := filepath.Join(dir, name, "subagents", id+".jsonl"); isFile(p) {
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
		for _, name := range listDir(dir) {
			if sub := filepath.Join(dir, name, "subagents"); !strings.HasSuffix(strings.ToLower(name), ".jsonl") && isDir(sub) {
				found = append(found, listLogs(sub)...)
			}
		}
	}
	slices.SortStableFunc(found, func(a, b Log) int {
		switch {
		case a.mtime > b.mtime:
			return -1
		case a.mtime < b.mtime:
			return 1
		}
		return 0
	})
	for _, want := range []func(string) bool{
		func(stem string) bool { return stem == key },
		func(stem string) bool { return strings.HasPrefix(stem, key) },
	} {
		for _, l := range found {
			if want(strings.ToLower(l.Stem())) {
				return l.Path, true
			}
		}
	}
	return "", false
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
