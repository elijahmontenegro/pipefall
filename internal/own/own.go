// Package own says where pipefall's own copy lives: a folder under Claude's
// home (CLAUDE_CONFIG_DIR, else ~/.claude) that holds its versioned binaries,
// its record, and the state its registrations share: claims, and for each
// project what a start or a compaction leaves (Place).
//
//	<home>/pipefall/
//	  bin/<version>/pipefall[.exe]   what the settings hooks run
//	  pipefall[.exe]                 the current version, to run by hand
//	  state/                         shared by every registration: claims, charges, and
//	                                 state/<project>/ for each project's transcripts
//	  skills/pipefall/               the skills' text, whatever the skills folder allows
//	  skills/transcript/
//	  backups/                       settings.json as it was before each change
//	  install.json                   the record
package own

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/claude"
)

// Dir is pipefall's own folder.
func Dir() string { return filepath.Join(claude.Home(), "pipefall") }

// State is the folder every registration keeps its state in.
// PIPEFALL_STATE puts it elsewhere, for the tools that replay real events in
// a scratch folder; settings' env reaches every hook, so even set there it
// stays one folder for every registration.
func State() string {
	if v := os.Getenv("PIPEFALL_STATE"); v != "" {
		return filepath.Clean(v)
	}
	return filepath.Join(Dir(), "state")
}

// Note appends a failure that is no one conversation's to the state folder's errors.log.
func Note(what string, err error) {
	os.MkdirAll(State(), 0o755)
	f, openErr := os.OpenFile(filepath.Join(State(), "errors.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if openErr != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s, then\n%v\n\n", time.Now().UTC().Format(time.RFC3339), what, err)
}

// Place is where pipefall keeps what it makes for a project, all of it in one
// folder: transcripts and whole records, the records of the starts and the
// compactions they were made for, and errors.log. sessions is Claude Code's
// folder of the project's sessions, after which it is named, and state the state
// folder a tool was given, or "" for pipefall's.
func Place(state, sessions string) string {
	if state == "" {
		state = State()
	}
	return filepath.Join(filepath.Clean(state), filepath.Base(sessions))
}

// Backups is where settings.json is kept as it was before each change.
func Backups() string { return filepath.Join(Dir(), "backups") }

// exe is a binary's extension here.
func exe() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

// Binary is where a version's binary is installed.
func Binary(version string) string {
	return filepath.Join(Dir(), "bin", version, "pipefall"+exe())
}

// Stable is the current version's copy, at a path that doesn't change.
func Stable() string { return filepath.Join(Dir(), "pipefall"+exe()) }

// SkillText is pipefall's own copy of its skill, readable wherever the
// skills folder is locked.
func SkillText() string { return filepath.Join(Dir(), "skills", "pipefall") }

// Skills is the folder the skill is installed into.
func Skills() string { return filepath.Join(claude.Home(), "skills", "pipefall") }

// TranscriptSkillText is pipefall's own copy of its transcript skill.
func TranscriptSkillText() string { return filepath.Join(Dir(), "skills", "transcript") }

// TranscriptSkills is the folder the transcript skill is installed into,
// while that folder is absent or pipefall's: a skill of the same name may be
// the person's own.
func TranscriptSkills() string { return filepath.Join(claude.Home(), "skills", "transcript") }

// Marker is the file that marks a skill's folder as pipefall's, where the
// folder's name could be someone else's.
const Marker = ".pipefall"

// MarkerText is what the marker says to a person who finds it.
const MarkerText = "This folder is pipefall's: it installs, updates and removes what is in it.\n" +
	"Delete this file to make the folder yours: pipefall then leaves it alone.\n"

// Settings is the user's settings file.
func Settings() string { return filepath.Join(claude.Home(), "settings.json") }

// Self is this program's binary, as a hook entry names it. Tests replace it.
var Self = func() string {
	path, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	return path
}

// norm is a path as written, for comparing: forward slashes, and on Windows
// lower case.
func norm(path string) string {
	path = filepath.ToSlash(filepath.Clean(path))
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	return path
}

// Same reports whether two paths name one file: they are written the same,
// or both are absolute and the system finds one file at both, its links,
// junctions and short names followed. Two spellings of one file, such as
// Claude's home reached through a link or by an 8.3 name, are one. Of paths
// that don't exist, the names are compared and the folders they would be in.
func Same(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if norm(a) == norm(b) {
		return true
	}
	return filepath.IsAbs(a) && filepath.IsAbs(b) && sameFile(filepath.Clean(a), filepath.Clean(b))
}

func sameFile(a, b string) bool {
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	if errA == nil || errB == nil {
		return errA == nil && errB == nil && os.SameFile(infoA, infoB)
	}
	parentA, parentB := filepath.Dir(a), filepath.Dir(b)
	if parentA == a || parentB == b || norm(filepath.Base(a)) != norm(filepath.Base(b)) {
		return false
	}
	return norm(parentA) == norm(parentB) || sameFile(parentA, parentB)
}

// Within reports whether path lies inside the folder dir: as written, or,
// when both are absolute, because a folder above path is dir's own file.
func Within(path, dir string) bool {
	if path == "" || dir == "" {
		return false
	}
	if strings.HasPrefix(norm(path), norm(dir)+"/") {
		return true
	}
	if !filepath.IsAbs(path) || !filepath.IsAbs(dir) {
		return false
	}
	folder, err := os.Stat(dir)
	if err != nil {
		return false
	}
	for p := filepath.Clean(path); ; {
		up := filepath.Dir(p)
		if up == p {
			return false
		}
		if info, err := os.Stat(up); err == nil && os.SameFile(info, folder) {
			return true
		}
		p = up
	}
}

// Mine reports whether a hook's command runs one of pipefall's own
// binaries: this is how its settings entries are found.
func Mine(command string) bool { return Within(command, filepath.Join(Dir(), "bin")) }

// IsOwn reports whether this program is pipefall's own copy, run by the
// settings hooks, rather than the plugin's.
func IsOwn() bool { return Mine(Self()) }

// Command is how a hook entry names a binary: forward slashes, which every
// platform's spawn takes.
func Command(binary string) string { return filepath.ToSlash(binary) }

// Record is what pipefall knows of its own copy.
type Record struct {
	Version   string    `json:"version"`
	Binary    string    `json:"binary"`
	Plugin    bool      `json:"plugin"` // the plugin's first run installed it
	Direct    bool      `json:"direct"` // `pipefall install` installed it
	Inline    bool      `json:"inline"` // a plugin loaded from a folder (--plugin-dir) installed it
	Installed time.Time `json:"installed"`
	Made      Made      `json:"made"`

	// Previous is the version this one replaced, kept until this one has
	// proven itself and until the next update.
	Previous string `json:"previous,omitempty"`
	// OnTrial is when an update made this version current: until it has
	// proven itself, the upkeep entry runs Previous, which judges it.
	OnTrial *time.Time `json:"onTrial,omitempty"`
}

// Made is what pipefall created outside its own folder. Uninstalling takes
// out exactly these, a list or a folder only when it is left empty; what the
// person had stays, even when empty.
type Made struct {
	Settings SettingsMade `json:"settings"`
	Folders  []string     `json:"folders,omitempty"` // folders it made, such as skills/
	Link     string       `json:"link,omitempty"`    // ~/.local/bin/pipefall, on Mac and Linux
	Path     *PathEntry   `json:"path,omitempty"`    // its entry in the user's Path, on Windows
}

// SettingsMade is what pipefall created in settings.json: the file, its
// "hooks" object, event lists in it. It converts to settings.Made.
type SettingsMade struct {
	File   bool     `json:"file,omitempty"`
	Hooks  bool     `json:"hooks,omitempty"`
	Events []string `json:"events,omitempty"`
}

// PathEntry is what a direct install added to the user's Path on Windows.
// It converts to userpath.Entry.
type PathEntry struct {
	Folder  string `json:"folder"`
	Added   string `json:"added"`   // exactly what was appended, separator and all
	Created bool   `json:"created"` // the Path value didn't exist before
}

// Mkdirs makes a folder and any above it that are missing, and returns the
// ones it made, outermost first.
func Mkdirs(dir string) ([]string, error) {
	var missing []string
	for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
		if _, err := os.Stat(d); err == nil {
			break
		}
		missing = append([]string{d}, missing...)
		if filepath.Dir(d) == d {
			break
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return missing, nil
}

// AddFolders notes folders pipefall made, once each.
func (m *Made) AddFolders(dirs ...string) {
	for _, d := range dirs {
		known := false
		for _, f := range m.Folders {
			if Same(f, d) {
				known = true
				break
			}
		}
		if !known {
			m.Folders = append(m.Folders, d)
		}
	}
}

func recordPath() string { return filepath.Join(Dir(), "install.json") }

// Patience is how long a record that is there and can't be read is tried again.
// Tests shorten it.
var Patience = 2 * time.Second

// Read is the record, and whether there is one. Windows refuses to open it for a
// moment while another session's start puts a new one in its place, so a record that
// is there and can't be read is tried again for a while, and never taken for none at
// once.
func Read() (Record, bool) {
	for deadline := time.Now().Add(Patience); ; time.Sleep(20 * time.Millisecond) {
		var r Record
		data, err := os.ReadFile(recordPath())
		if err == nil && json.Unmarshal(data, &r) == nil && r.Version != "" {
			return r, true
		}
		if errors.Is(err, fs.ErrNotExist) || time.Now().After(deadline) {
			return Record{}, false
		}
	}
}

// Write saves the record whole.
func Write(r Record) error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(Dir(), 0o755); err != nil {
		return err
	}
	staging := recordPath() + ".writing"
	if err := os.WriteFile(staging, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(staging, recordPath())
}
