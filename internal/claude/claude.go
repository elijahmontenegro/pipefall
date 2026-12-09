// Package claude knows where Claude Code keeps things: its own folder, a
// project's folder of session logs, and the logs and meta files of the agents
// each session starts.
package claude

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Home is Claude Code's own folder: ~/.claude, or wherever CLAUDE_CONFIG_DIR
// puts it.
func Home() string {
	if configured := os.Getenv("CLAUDE_CONFIG_DIR"); configured != "" {
		return filepath.Clean(configured)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude")
}

// Config is Claude Code's own record of the person's settings and projects:
// .claude.json in CLAUDE_CONFIG_DIR when that is set, else beside ~/.claude.
func Config() string {
	if configured := os.Getenv("CLAUDE_CONFIG_DIR"); configured != "" {
		return filepath.Join(filepath.Clean(configured), ".claude.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude.json")
}

// Projects is the folders Claude Code has run in, as its record lists them,
// each once.
func Projects() []string {
	data, err := os.ReadFile(Config())
	if err != nil {
		return nil
	}
	var config struct {
		Projects map[string]json.RawMessage `json:"projects"`
	}
	if json.Unmarshal(data, &config) != nil {
		return nil
	}
	var folders []string
	for key := range config.Projects {
		if key != "" {
			folders = append(folders, filepath.Clean(filepath.FromSlash(key)))
		}
	}
	SortPaths(folders)
	return slices.Compact(folders)
}

// ProjectKey is the name Claude Code gives a project's folder of sessions, as
// its own code makes it: the path with every UTF-16 unit that is not an ASCII
// letter or digit made a hyphen, so a character beyond the Basic
// Multilingual Plane gives two. A key longer than 200 is cut to 200 and
// followed by a hyphen and a hash of the whole path, in base 36.
func ProjectKey(directory string) string {
	const most = 200
	key := Sanitize(directory)
	if len(key) <= most {
		return key
	}
	return key[:most] + "-" + strconv.FormatInt(abs64(int64(pathHash(directory))), 36)
}

// Sanitize is s with every UTF-16 unit that is not an ASCII letter or digit
// made a hyphen, as Claude Code makes a project's key before cutting it. The
// result is ASCII, one byte for each unit.
func Sanitize(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r < utf8.RuneSelf && (r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			b.WriteRune(r)
			continue
		}
		n := utf16.RuneLen(r)
		if n < 1 {
			n = 1
		}
		for range n {
			b.WriteByte('-')
		}
	}
	return b.String()
}

// pathHash is the hash Claude Code gives a long path: h = 31h + u over its
// UTF-16 units, kept to a signed 32-bit number.
func pathHash(s string) int32 {
	var h int32
	for _, u := range utf16.Encode([]rune(s)) {
		h = h*31 + int32(u)
	}
	return h
}

func abs64(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

// SessionsFolder is where Claude Code keeps the logs of a project's sessions.
func SessionsFolder(directory string) string {
	return filepath.Join(Home(), "projects", ProjectKey(directory))
}

// SessionLog is the main session's log, from a hook's transcript_path, which
// is the session's own log or, for an agent, the agent's log under it.
func SessionLog(transcriptPath string) string {
	path := filepath.Clean(transcriptPath)
	if parent := filepath.Dir(path); filepath.Base(parent) == "subagents" {
		return WithSuffix(filepath.Dir(parent), ".jsonl")
	}
	return path
}

// ProjectFolder is the folder of the project's sessions, from a hook's
// transcript_path.
func ProjectFolder(transcriptPath string) string {
	return filepath.Dir(SessionLog(transcriptPath))
}

// Stem is a file name without its last suffix: the part before its last dot,
// unless that dot is the name's first or last character.
func Stem(name string) string {
	name = filepath.Base(name)
	if i := strings.LastIndexByte(name, '.'); i > 0 && i < len(name)-1 {
		return name[:i]
	}
	return name
}

// WithSuffix is path with its last suffix, as Stem takes it off, replaced by
// suffix.
func WithSuffix(path, suffix string) string {
	return filepath.Join(filepath.Dir(path), Stem(path)+suffix)
}

// Exists reports whether path names something, following links.
func Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// HasReplied reports whether an agent's log holds a reply of its own. It reads
// the log a mebibyte at a time and looks for the mark in each.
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

// AgentLogs are the logs named agent-<id>.jsonl in the project's sessions,
// in SortPaths' order.
func AgentLogs(projectFolder, agentID string) []string {
	var found []string
	sessions, _ := os.ReadDir(projectFolder)
	for _, session := range sessions {
		log := filepath.Join(projectFolder, session.Name(), "subagents", "agent-"+agentID+".jsonl")
		if Exists(log) {
			found = append(found, log)
		}
	}
	SortPaths(found)
	return found
}

// Resumed reports whether the agent starting has replied before: a message to
// a live agent resumes it with its whole history, and it needs no handover.
func Resumed(projectFolder, agentID string) (bool, error) {
	for _, log := range AgentLogs(projectFolder, agentID) {
		replied, err := HasReplied(log)
		if err != nil || replied {
			return replied, err
		}
	}
	return false, nil
}

// AgentLog is an agent's own log, in whichever session of the project started
// it, or "".
func AgentLog(projectFolder, agentID string) string {
	if found := AgentLogs(projectFolder, agentID); len(found) > 0 {
		return found[0]
	}
	return ""
}

// MetaFile is the meta file Claude Code writes beside an agent's log.
func MetaFile(log string) string {
	return filepath.Join(filepath.Dir(log), Stem(log)+".meta.json")
}

// AgentType is the agent type a meta file records, and whether it could be
// read as an object at all.
func AgentType(meta string) (agentType string, readable bool) {
	data, err := os.ReadFile(meta)
	if err != nil || !utf8.Valid(data) {
		return "", false
	}
	var fields map[string]any
	if json.Unmarshal(data, &fields) != nil || fields == nil {
		return "", false
	}
	agentType, _ = fields["agentType"].(string)
	return agentType, true
}

// HookMark reports whether the first 50 lines of an agent's log record a
// SubagentStart hook for the agent type: how an agent's type is known when its
// meta file cannot be read.
func HookMark(log, agentType string) bool {
	f, err := os.Open(log)
	if err != nil {
		return false
	}
	defer f.Close()
	mark := []byte(`"hookName":"SubagentStart:` + agentType + `"`)
	reader := bufio.NewReaderSize(f, 1<<16)
	for range 50 {
		line, err := reader.ReadBytes('\n')
		if bytes.Contains(line, mark) {
			return true
		}
		if err != nil {
			return false
		}
	}
	return false
}

// HookType is the agent type the first SubagentStart hook recorded in the
// first 50 lines of an agent's log names, or "": HookMark's mark, for an agent
// whose type isn't known beforehand.
func HookType(log string) string {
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

// Entrypoint is how the session whose log this is was started, as the newest
// record near the log's end that says so records it: "cli" for an interactive
// session, "sdk-cli" for `claude -p`. It is "" when none says, or when the log
// cannot be read.
func Entrypoint(log string) string {
	f, err := os.Open(log)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	mark := []byte(`"entrypoint":"`)
	for _, window := range []int64{1 << 20, 16 << 20} {
		from := max(0, info.Size()-window)
		tail := make([]byte, info.Size()-from)
		if _, err := f.ReadAt(tail, from); err != nil && err != io.EOF {
			return ""
		}
		lines := bytes.Split(tail, []byte("\n"))
		if from > 0 {
			lines = lines[1:] // the first is likely the end of a line
		}
		for i := len(lines) - 1; i >= 0; i-- {
			if !bytes.Contains(lines[i], mark) {
				continue
			}
			var record struct {
				Entrypoint string `json:"entrypoint"`
			}
			if json.Unmarshal(lines[i], &record) == nil && record.Entrypoint != "" {
				return record.Entrypoint
			}
		}
		if from == 0 {
			break
		}
	}
	return ""
}

// SortPaths sorts paths by their text, and on Windows without regard to
// case.
func SortPaths(paths []string) {
	if runtime.GOOS != "windows" {
		sort.Strings(paths)
		return
	}
	sort.SliceStable(paths, func(i, j int) bool {
		return strings.ToLower(paths[i]) < strings.ToLower(paths[j])
	})
}

// MatchName reports whether a file name matches a glob of the form
// prefix*suffix: it starts with prefix and ends with suffix, the two not
// overlapping, on Windows without regard to case.
func MatchName(name, prefix, suffix string) bool {
	if runtime.GOOS == "windows" {
		name, prefix, suffix = strings.ToLower(name), strings.ToLower(prefix), strings.ToLower(suffix)
	}
	return len(name) >= len(prefix)+len(suffix) && strings.HasPrefix(name, prefix) && strings.HasSuffix(name, suffix)
}

// ProjectDir is the project a tool runs for: as given, else Claude Code's
// project folder, else the folder the tool runs in or the top of its git work
// tree, whichever Claude Code keeps sessions for. Each is taken as RealPath
// takes it, as Claude Code does.
func ProjectDir(given string) string {
	if given != "" {
		return RealPath(given)
	}
	if env := os.Getenv("CLAUDE_PROJECT_DIR"); env != "" {
		return RealPath(env)
	}
	here, _ := os.Getwd()
	here = RealPath(here)
	candidates := []string{here}
	if top, err := exec.Command("git", "rev-parse", "--show-toplevel").Output(); err == nil {
		candidates = append(candidates, RealPath(strings.TrimSpace(string(top))))
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(SessionsFolder(candidate)); err == nil && info.IsDir() {
			return candidate
		}
	}
	return here
}
