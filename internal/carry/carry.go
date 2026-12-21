// Package carry makes what pipefall's hooks put into a context: the transcript
// of the work that context goes on from, rendered once however many of a
// hook's parts ask for it, and read by each of them exactly as written.
//
// For a new agent of a charge that work is the charge's lineage
// (charge.LineageOf), found once for the agent's start; for a session that
// compacted, it is the session's own log (package restore).
package carry

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/transcript"
)

// Wait is how long a part waits for what another is making: the lineage of
// its start, or the rendering.
const Wait = 240 * time.Second

// Transcript renders logs as `pipefall transcript` does, in this process, and
// gives the files it wrote. A test puts a stand-in in its place.
var Transcript = transcript.Render

// DataRoot is pipefall's state folder: the one given (a tool's --data), else
// the own copy's, which every registration shares whatever
// CLAUDE_PLUGIN_DATA says, so that they can agree on who claimed an event.
func DataRoot(given string) string {
	if given != "" {
		return filepath.Clean(given)
	}
	return own.State()
}

// Renderings is the folder of one project's renderings and part markers.
func Renderings(projectFolder, data string) (string, error) {
	folder := filepath.Join(data, filepath.Base(projectFolder))
	return folder, os.MkdirAll(folder, 0o755)
}

// Lineage is the lineage an agent of a charge starts from, found once for the
// start, by whichever of its parts comes first, and kept in folder for the
// rest: an agent of the charge can end while the parts are starting, and every
// part must cut the same transcript.
func Lineage(folder, agentID string, find func() charge.Lineage) (charge.Lineage, error) {
	var l charge.Lineage
	content, err := once(filepath.Join(folder, agentID+".lineage.json"), func(staging string) error {
		data, err := json.MarshalIndent(find(), "", " ")
		if err != nil {
			return err
		}
		return os.WriteFile(staging, append(data, '\n'), 0o644)
	})
	if err != nil {
		return l, err
	}
	return l, json.Unmarshal([]byte(content), &l)
}

// Stem names one rendering: by the newest log it renders, by every log of the
// lineage as far as it is taken, so that it is made again when any of them has
// changed, by the parts it is kept within, and by this program, known by its
// file's time.
func Stem(lineage []logs.Upto, count int) string {
	h := sha256.New()
	newest := ""
	for _, l := range lineage {
		fmt.Fprintf(h, "%s\n%d\n", l.Path, l.Size)
		newest = claude.Stem(l.Path)
	}
	return fmt.Sprintf("%s-%s-%d-parts%d", newest, hex.EncodeToString(h.Sum(nil)[:8]), built(), count)
}

// built is when this program's file was written, in Unix nanoseconds, or 0.
func built() int64 {
	exe, err := os.Executable()
	if err != nil {
		return 0
	}
	info, err := os.Stat(exe)
	if err != nil {
		return 0
	}
	return info.ModTime().UnixNano()
}

// Render is the lineage's transcript, within count parts, rendered once
// however many parts ask for it, and kept in folder by its Stem.
func Render(lineage []logs.Upto, count int, folder string) (string, error) {
	return once(filepath.Join(folder, Stem(lineage, count)+".md"), func(staging string) error {
		_, err := Transcript(lineage, "--parts", fmt.Sprint(count), "-o", staging)
		return err
	})
}

// beforeLock runs between a part's look for a file and its try for the file's
// lock: a test puts another part's finishing there.
var beforeLock = func() {}

// once is the content of the file at path, made by write the first time anyone
// asks for it: the first to take its lock makes it under another name and puts
// it in place whole, and the rest wait for it. A failure, or a panic, lets the
// lock go.
func once(path string, write func(staging string) error) (string, error) {
	lock := path + ".lock"
	deadline := time.Now().Add(Wait)
	for !claude.Exists(path) {
		beforeLock()
		f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			// On Windows a lock being deleted refuses access for a moment:
			// that is the lock being busy too.
			if !errors.Is(err, fs.ErrExist) && !errors.Is(err, fs.ErrPermission) {
				return "", err
			}
			info, err := os.Stat(lock)
			if err != nil {
				continue
			}
			if time.Since(info.ModTime()) > Wait {
				os.Remove(lock)
			} else if time.Now().After(deadline) {
				return "", fmt.Errorf("no %s after %s", filepath.Base(path), Wait)
			}
			time.Sleep(50 * time.Millisecond)
			continue
		}
		f.Close()
		if err := place(path, lock, write); err != nil {
			return "", err
		}
	}
	return ReadPlaced(path)
}

// place makes the file at path, its lock taken, and lets the lock go.
func place(path, lock string, write func(staging string) error) error {
	defer os.Remove(lock)
	// The part that held the lock before may have finished since this one
	// looked: it puts its file in place before it lets the lock go, so the
	// file is there now, and is not made again.
	if claude.Exists(path) {
		return nil
	}
	staging := path + ".making"
	if err := write(staging); err != nil {
		return err
	}
	return os.Rename(staging, path)
}

// ReadPlaced reads a file another process puts in place whole, by renaming
// it there, exactly as written: a transcript's parts must make it again byte
// for byte. Windows refuses to open such a file for a moment, while the rename
// finishes or a scanner looks at it ("being used by another process"), so it
// tries again for a while; only a file that isn't there fails at once. An
// event's parts all read the file the moment it appears.
func ReadPlaced(path string) (string, error) {
	deadline := time.Now().Add(10 * time.Second)
	for {
		data, err := os.ReadFile(path)
		var opening *fs.PathError
		if err == nil || !errors.As(err, &opening) || errors.Is(err, fs.ErrNotExist) || time.Now().After(deadline) {
			if err == nil && !utf8.Valid(data) {
				return "", fmt.Errorf("%s is not UTF-8", path)
			}
			return string(data), err
		}
		time.Sleep(20 * time.Millisecond)
	}
}
