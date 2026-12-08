// Package userpath lets a direct install of pipefall be run by name, and
// takes that back out: on Windows, pipefall's own folder in the user's Path
// (the registry's HKEY_CURRENT_USER\Environment), with the change announced
// to running programs; on Mac and Linux, a link in ~/.local/bin. It never
// edits a shell's startup files. The plugin never uses it.
package userpath

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/elijahmontenegro/pipefall/internal/own"
)

// The registry's string types.
const (
	String       = 1 // REG_SZ
	ExpandString = 2 // REG_EXPAND_SZ, what Windows itself gives the user's Path
)

// Store is the user's Path value: its text, its registry type, and whether
// it exists.
type Store interface {
	Get() (value string, kind uint32, ok bool, err error)
	Set(value string, kind uint32) error
	Delete() error
}

// Entry is what Add put in the user's Path.
type Entry struct {
	Folder  string `json:"folder"`
	Added   string `json:"added"`   // exactly what was appended, separator and all
	Created bool   `json:"created"` // the Path value didn't exist before
}

// Add puts folder at the end of the user's Path, unless it is on it
// already, and says what it added: nil when it added nothing.
func Add(s Store, folder string) (*Entry, error) {
	if s == nil {
		return nil, errors.New("there is no user Path here")
	}
	value, kind, ok, err := s.Get()
	if err != nil {
		return nil, err
	}
	if On(value, folder) {
		return nil, nil
	}
	sep := ""
	if value != "" && !strings.HasSuffix(value, ";") {
		sep = ";"
	}
	if !ok {
		kind = ExpandString
	}
	if err := s.Set(value+sep+folder, kind); err != nil {
		return nil, err
	}
	Broadcast()
	return &Entry{Folder: folder, Added: sep + folder, Created: !ok}, nil
}

// Remove takes out of the user's Path what Add put in: exactly the text it
// appended when that is still at the end, else every entry naming its
// folder. A Path value Add created goes when nothing else is left in it.
func Remove(s Store, e Entry) error {
	if s == nil {
		return errors.New("there is no user Path here")
	}
	value, kind, ok, err := s.Get()
	if err != nil || !ok {
		return err
	}
	next := value
	if rest, cut := strings.CutSuffix(value, e.Added); cut && e.Added != "" &&
		(strings.HasPrefix(e.Added, ";") || rest == "" || strings.HasSuffix(rest, ";")) {
		next = rest
	} else {
		var keep []string
		for _, seg := range strings.Split(value, ";") {
			if !same(seg, e.Folder) {
				keep = append(keep, seg)
			}
		}
		next = strings.Join(keep, ";")
	}
	if next == value {
		return nil
	}
	if next == "" && e.Created {
		err = s.Delete()
	} else {
		err = s.Set(next, kind)
	}
	if err == nil {
		Broadcast()
	}
	return err
}

// On reports whether a Path value names folder.
func On(value, folder string) bool {
	for _, seg := range strings.Split(value, ";") {
		if same(seg, folder) {
			return true
		}
	}
	return false
}

var variable = regexp.MustCompile(`%([^%;]+)%`)

// same reports whether a Path entry names folder: spaces and a trailing
// separator aside, %VARIABLES% expanded, in any case.
func same(seg, folder string) bool {
	norm := func(s string) string {
		s = variable.ReplaceAllStringFunc(strings.TrimSpace(s), func(v string) string {
			if x, ok := os.LookupEnv(v[1 : len(v)-1]); ok {
				return x
			}
			return v
		})
		return strings.ToLower(strings.TrimRight(strings.ReplaceAll(s, `\`, "/"), "/")) // a Windows Path, wherever it is read
	}
	return seg != "" && norm(seg) == norm(folder)
}

// Link makes link a symbolic link to target, making the folders above it
// that are missing, and returns those it made. A link to target already
// there is left as it is; anything else there is refused.
func Link(link, target string) (made []string, err error) {
	if dest, err := os.Readlink(link); err == nil {
		if own.Same(dest, target) {
			return nil, nil
		}
		return nil, fmt.Errorf("%s is there already, a link to %s", link, dest)
	}
	if _, err := os.Lstat(link); err == nil {
		return nil, fmt.Errorf("%s is there already", link)
	}
	if made, err = own.Mkdirs(filepath.Dir(link)); err != nil {
		return made, err
	}
	return made, os.Symlink(target, link)
}

// Unlink takes out link if it is still a link to target.
func Unlink(link, target string) error {
	dest, err := os.Readlink(link)
	if err != nil || !own.Same(dest, target) {
		return nil
	}
	return os.Remove(link)
}

// Searched reports whether the PATH this program runs with lists dir.
func Searched(dir string) bool {
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if p != "" && (filepath.Clean(p) == filepath.Clean(dir) || runtime.GOOS == "windows" && same(p, dir)) {
			return true
		}
	}
	return false
}

// LinkPath is where a direct install's link goes on Mac and Linux.
func LinkPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "bin", "pipefall"), nil
}
