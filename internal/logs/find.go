package logs

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/ordered"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// Log is a session log or an export, as found.
type Log struct {
	Path string
	// Export is set for a claude.ai export.
	Export bool
	// mtime is the time the file was last written, in seconds.
	mtime float64
}

// Stem is the log's name without its suffix: a session's id, an export's
// name.
func (l Log) Stem() string { return claude.Stem(l.Path) }

// Project is the name of the folder the log is in: the project's key for a
// session, the exports folder's name for an export.
func (l Log) Project() string { return filepath.Base(filepath.Dir(l.Path)) }

// EncodeProject is the key of the project whose folder is dir, as Claude Code
// names the folder of its sessions: dir taken as claude.RealPath takes it,
// with its links followed.
func EncodeProject(dir string) string {
	return claude.ProjectKey(claude.RealPath(ExpandHome(dir)))
}

// IsExport reports whether the file at path is a claude.ai export: its first
// record has a sender and no type.
func IsExport(path string) bool {
	f, err := open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 64<<10)
	for {
		line, err := r.ReadBytes('\n')
		if t := bytes.TrimFunc(line, text.IsSpace); len(t) > 0 {
			v, err := ordered.Decode(t)
			return err == nil && v.Kind == ordered.Object && v.Has("sender") && !v.Has("type")
		}
		if err != nil {
			return false
		}
	}
}

// FindExports are the claude.ai exports in the exports folder, in the
// folder's own order.
func FindExports() []Log {
	var out []Log
	for _, l := range listLogs(ExportsRoot()) {
		if IsExport(l.Path) {
			l.Export = true
			out = append(out, l)
		}
	}
	return out
}

// FindSessions are the session logs of the projects asked for, and every
// export, newest first. With all set, or no project named, every project's
// logs; else the project whose folder is the path given, or failing that
// every project whose key holds the name given, in any case. An export is
// filed under no project, so it belongs to every search.
func FindSessions(project string, all bool) []Log {
	if !isDir(ProjectsRoot()) {
		return nil
	}
	var found []Log
	for _, dir := range projectDirs(project, all) {
		for _, l := range listLogs(dir) {
			// Claude Code parks an abandoned fork beside the session as
			// <session-id>.orphaned-<time>-<hash>.jsonl, which a prefix of the
			// session's id would otherwise find.
			if !strings.Contains(filepath.Base(l.Path), ".orphaned-") {
				found = append(found, l)
			}
		}
	}
	found = append(found, FindExports()...)
	slices.SortStableFunc(found, func(a, b Log) int {
		switch {
		case a.mtime > b.mtime:
			return -1
		case a.mtime < b.mtime:
			return 1
		}
		return 0
	})
	return found
}

// projectDirs are the folders of the projects asked for, as FindSessions
// asks.
func projectDirs(project string, all bool) []string {
	root := ProjectsRoot()
	if !isDir(root) {
		return nil
	}
	var dirs []string
	if all || project == "" {
		for _, name := range listDir(root) {
			if p := filepath.Join(root, name); isDir(p) {
				dirs = append(dirs, p)
			}
		}
	} else if exact := filepath.Join(root, EncodeProject(project)); isDir(exact) {
		dirs = []string{exact}
	} else {
		// Not a folder: a part of a project's key, made as the key is made.
		frag := claude.Sanitize(strings.ToLower(project))
		for _, name := range listDir(root) {
			if p := filepath.Join(root, name); isDir(p) && strings.Contains(strings.ToLower(name), frag) {
				dirs = append(dirs, p)
			}
		}
	}
	return dirs
}

// Resolve picks the log a command line names. A session that holds a path
// separator or ends in .jsonl is a path, taken as it is. Else it is a
// session's id or an export's name, whole or the start of one, in any case,
// looked for in every project and among the exports, the newest first; or,
// named "agent-...", an agent's, among the agents every project's sessions
// started. With no session named, it is the newest session of the project,
// or of every project with all set: an export or an agent is never the
// newest session, only ever named.
func Resolve(session, project string, all bool) (string, bool) {
	if session != "" && (strings.ContainsRune(session, filepath.Separator) || strings.HasSuffix(strings.ToLower(session), ".jsonl")) {
		path := ExpandHome(session)
		st, err := os.Stat(path)
		return path, err == nil && st.Mode().IsRegular()
	}
	candidates := FindSessions(project, all || session != "")
	if session == "" {
		for _, l := range candidates {
			if !l.Export {
				return l.Path, true
			}
		}
		return "", false
	}
	key := strings.ToLower(text.TrimSpace(session))
	for _, l := range candidates {
		if strings.ToLower(l.Stem()) == key {
			return l.Path, true
		}
	}
	for _, l := range candidates {
		if strings.HasPrefix(strings.ToLower(l.Stem()), key) {
			return l.Path, true
		}
	}
	if strings.HasPrefix(key, "agent-") {
		return agentLog(projectDirs(project, true), key)
	}
	return "", false
}

// NotFound is a session a command line names that is not there.
type NotFound struct {
	Session string
	Where   string
}

func (e *NotFound) Error() string {
	want := e.Session
	if want == "" {
		want = "(most recent)"
	}
	return fmt.Sprintf("transcript: no session matching %s in %s\n  try --list, or -a to search every project", want, e.Where)
}

// Locate resolves each session a command line names, or the newest when it
// names none, in the order named, each log once. project is the project's
// folder: the one given, else the current one.
func Locate(sessions []string, project string, all bool) ([]string, error) {
	if len(sessions) == 0 {
		sessions = []string{""}
	}
	var paths []string
	for _, want := range sessions {
		path, ok := Resolve(want, project, all)
		if !ok {
			where := "any project"
			if !all {
				where = "project " + EncodeProject(project)
			}
			return nil, &NotFound{Session: want, Where: where}
		}
		if !slices.ContainsFunc(paths, func(p string) bool { return SamePath(p, path) }) {
			paths = append(paths, path)
		}
	}
	return paths, nil
}

// SamePath reports whether two paths name one file: without regard to case
// on Windows.
func SamePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// listDir is the names in a folder, in the folder's own order.
func listDir(dir string) []string {
	f, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer f.Close()
	names, _ := f.Readdirnames(-1)
	return names
}

// listLogs are the files in dir whose names end in .jsonl, in any case on
// Windows, in the folder's own order, with the time each was last written.
func listLogs(dir string) []Log {
	var out []Log
	for _, name := range listDir(dir) {
		if !claude.MatchName(name, "", ".jsonl") {
			continue
		}
		path := filepath.Join(dir, name)
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			out = append(out, Log{Path: path, mtime: seconds(st)})
		}
	}
	return out
}

func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

// seconds is a file's modification time in seconds, as a float: whole
// seconds plus nanoseconds times 1e-9.
func seconds(st os.FileInfo) float64 {
	t := st.ModTime()
	return float64(t.Unix()) + float64(t.Nanosecond())*1e-9
}
