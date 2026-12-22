package standing

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/own"
)

// claim is who took an event, and when.
type claim struct {
	Binary string    `json:"binary"`
	Time   time.Time `json:"time"`
}

var unsafeChars = regexp.MustCompile(`[^A-Za-z0-9._-]`)

func claimsDir() string { return filepath.Join(own.State(), "claims") }

// Claim reports whether this binary does the work of an event: it does when
// it is the first to claim the event's key, or when the binary that claimed
// it is this one. A claim older than window is over, so that a key can stand
// for "this session's compaction" and come round again.
func Claim(key string, window time.Duration) (bool, error) {
	return claimAs(key, window, own.Self())
}

// claimWait is how long a part waits to learn who claimed its event: past
// staleLock, so that a lock left by a process that died holding it is taken
// away rather than waited out.
const claimWait = staleLock + 10*time.Second

// claimAs is Claim for the binary self.
//
// An event's parts all start at once, up to 64 of each registration. A claim
// in force is read without the lock: it is only ever put in place whole. Only
// a part that finds none takes the lock, and while it waits for the lock it
// keeps looking for the claim another has put there. So the first part
// writes the claim and the rest read it, however many there are and however
// busy the machine is; they never queue for the lock one after another.
func claimAs(key string, window time.Duration, self string) (bool, error) {
	if err := os.MkdirAll(claimsDir(), 0o755); err != nil {
		return false, err
	}
	path := filepath.Join(claimsDir(), unsafeChars.ReplaceAllString(key, "_"))
	lock := path + ".lock"
	deadline := time.Now().Add(claimWait)
	for {
		c, ok, known := inForce(path, window)
		if ok {
			return own.Same(c.Binary, self), nil
		}
		if known {
			unlock, err := tryLock(lock)
			if err != nil {
				return false, err
			}
			if unlock != nil {
				won, done, err := claimLocked(path, window, self)
				unlock()
				if done {
					return won, err
				}
			}
		}
		if time.Now().After(deadline) {
			return false, errors.New("pipefall: no claim of " + key + " could be read or made in " + claimWait.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// claimLocked decides the claim, the lock held: the claim in force, else
// self's, put in place. It isn't done while the claim there can't be read.
func claimLocked(path string, window time.Duration, self string) (won, done bool, err error) {
	c, ok, known := inForce(path, window)
	switch {
	case ok:
		return own.Same(c.Binary, self), true, nil
	case !known:
		return false, false, nil
	}
	data, _ := json.Marshal(claim{Binary: self, Time: time.Now()})
	staging := path + ".writing"
	if err := os.WriteFile(staging, data, 0o644); err != nil {
		return false, true, err
	}
	return true, true, replace(staging, path)
}

// inForce is the claim at path, if there is one within its window. known is
// false when the file is there but can't be read now (Windows refuses one
// being replaced, or scanned, for a moment): that is never taken for no claim,
// or a second binary could claim the event.
func inForce(path string, window time.Duration) (c claim, ok, known bool) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return claim{}, false, true
	}
	if err != nil {
		return claim{}, false, false
	}
	if json.Unmarshal(data, &c) != nil || c.Binary == "" || time.Since(c.Time) >= window {
		return claim{}, false, true
	}
	return c, true, true
}

// replace puts staging at path, the lock held: linked there, once a claim that is
// over is gone, as Windows takes a tenth of a second to rename a file just written,
// and every part waits for the claim. Where it can't be linked it is renamed. On
// Windows a claim being read can't be replaced for that moment, so it tries again
// for a while.
func replace(staging, path string) error {
	os.Remove(path)
	if os.Link(staging, path) == nil {
		os.Remove(staging)
		return nil
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := os.Rename(staging, path)
		if err == nil || time.Now().After(deadline) {
			return err
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Lock takes a lock file, waiting while another holds it; one older than
// staleLock was left by a process that died holding it.
func Lock(path string) (func(), error) {
	deadline := time.Now().Add(10 * time.Second)
	for {
		unlock, err := tryLock(path)
		if err != nil || unlock != nil {
			return unlock, err
		}
		if time.Now().After(deadline) {
			return nil, errors.New("pipefall: " + path + " stayed locked")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// tryLock takes a lock file if no one holds it, and gives a nil unlock if
// someone does. A lock older than staleLock is taken away first.
func tryLock(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err == nil {
		f.Close()
		return func() { os.Remove(path) }, nil
	}
	if !errors.Is(err, fs.ErrExist) && !errors.Is(err, fs.ErrPermission) {
		return nil, err
	}
	if info, statErr := os.Stat(path); statErr == nil && time.Since(info.ModTime()) > staleLock {
		os.Remove(path)
	}
	return nil, nil
}

// staleLock is how long a lock may be held: what it guards takes moments.
const staleLock = 30 * time.Second

// Works reports whether this binary does the work of an event in a project:
// it stands down wherever pipefall is off (Records.Off), and then the first
// registration to claim the event does it. Every registration that does an
// event's work is pipefall's installed program or an organisation's, which
// Claude Code runs whether or not the plugin is on, so each looks: the plugin's
// own file holds only the upkeep.
func Works(project, key string, window time.Duration) (bool, error) {
	if Read(project).Off() != "" {
		return false, nil
	}
	return Claim(key, window)
}

// PruneClaims takes away claims older than a day.
func PruneClaims() {
	entries, _ := os.ReadDir(claimsDir())
	for _, e := range entries {
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > 24*time.Hour {
			os.Remove(filepath.Join(claimsDir(), e.Name()))
		}
	}
}
