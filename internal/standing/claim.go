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
		if c, ok := inForce(path, window); ok {
			return own.Same(c.Binary, self), nil
		}
		unlock, err := tryLock(lock)
		if err != nil {
			return false, err
		}
		if unlock != nil {
			defer unlock()
			if c, ok := inForce(path, window); ok {
				return own.Same(c.Binary, self), nil
			}
			data, _ := json.Marshal(claim{Binary: self, Time: time.Now()})
			staging := path + ".writing"
			if err := os.WriteFile(staging, data, 0o644); err != nil {
				return false, err
			}
			return true, replace(staging, path)
		}
		if time.Now().After(deadline) {
			return false, errors.New("pipefall: " + lock + " stayed locked, and no claim came")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// inForce is the claim at path, if there is one within its window.
func inForce(path string, window time.Duration) (claim, bool) {
	var c claim
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &c) != nil || c.Binary == "" || time.Since(c.Time) >= window {
		return claim{}, false
	}
	return c, true
}

// replace renames staging to path. On Windows a claim being read can't be
// replaced for that moment, so it tries again for a while.
func replace(staging, path string) error {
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
// pipefall's own copy stands down wherever the plugin is off (Records.Off),
// and then the first registration to claim the event does it.
func Works(project, key string, window time.Duration) (bool, error) {
	if own.IsOwn() {
		if Read(project).Off() != "" {
			return false, nil
		}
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
