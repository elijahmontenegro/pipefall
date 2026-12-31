// Package claude knows where Claude Code keeps things: its own folder, a
// project's folder of session logs, and the logs and meta files of the agents
// each session starts.
package claude

import (
	"encoding/json"
	"errors"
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

// Decode reads something Claude Code wrote as JSON into v, a record of a log or what it
// tells a hook, whatever kind of it that is: a field of another shape than v has is left
// out. ok is false when it is not JSON, as a line still being written is not.
func Decode(data []byte, v any) (ok bool) {
	err := json.Unmarshal(data, v)
	var shape *json.UnmarshalTypeError
	return err == nil || errors.As(err, &shape)
}

// HookProject is the project a hook runs for: as Claude Code says to every hook, or, where
// it doesn't, the folder that the hook's event says the session is in.
func HookProject(cwd string) string {
	if project := os.Getenv("CLAUDE_PROJECT_DIR"); project != "" {
		return project
	}
	return cwd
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

// Stem is a file name without its last suffix: the part before its last dot,
// unless that dot is the name's first or last character.
func Stem(name string) string {
	name = filepath.Base(name)
	if i := strings.LastIndexByte(name, '.'); i > 0 && i < len(name)-1 {
		return name[:i]
	}
	return name
}

// Exists reports whether path names something, following links.
func Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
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
