// Package logs reads what the transcript renders: Claude Code's session logs,
// found under its projects folder, and claude.ai exports, found where they are
// downloaded. It finds them, picks the one a command line names, reads their
// records into one shape, and works out which records a rewind or a
// regenerated answer left behind.
package logs

import (
	"os"
	"path/filepath"
	"strings"
)

// ConfigRoot is Claude Code's own folder: CLAUDE_CONFIG_DIR when it is set,
// else ~/.claude.
func ConfigRoot() string {
	if env := os.Getenv("CLAUDE_CONFIG_DIR"); env != "" {
		return filepath.Clean(ExpandHome(env))
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude")
}

// ProjectsRoot is the folder of Claude Code's projects, one folder of
// session logs for each.
func ProjectsRoot() string { return filepath.Join(ConfigRoot(), "projects") }

// ExportsRoot is where claude.ai exports are looked for: CLAUDE_EXPORTS when
// it is set, else ~/Downloads. An export has no home the way a session does;
// it is downloaded, so where it is is configured, not found.
func ExportsRoot() string {
	if env := os.Getenv("CLAUDE_EXPORTS"); env != "" {
		return filepath.Clean(ExpandHome(env))
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Downloads")
}

// ExpandHome is path with a leading ~ made the home folder.
func ExpandHome(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, "~"+string(filepath.Separator)) {
		if home, err := os.UserHomeDir(); err == nil {
			return home + path[1:]
		}
	}
	return path
}
