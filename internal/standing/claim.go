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

// claimAs is Claim for the binary self.
func claimAs(key string, window time.Duration, self string) (bool, error) {
	if err := os.MkdirAll(claimsDir(), 0o755); err != nil {
		return false, err
	}
	path := filepath.Join(claimsDir(), unsafeChars.ReplaceAllString(key, "_"))
	unlock, err := Lock(path + ".lock")
	if err != nil {
		return false, err
	}
	defer unlock()
	var c claim
	if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &c) == nil &&
		c.Binary != "" && time.Since(c.Time) < window {
		return own.Same(c.Binary, self), nil
	}
	data, _ := json.Marshal(claim{Binary: self, Time: time.Now()})
	staging := path + ".writing"
	if err := os.WriteFile(staging, data, 0o644); err != nil {
		return false, err
	}
	return true, os.Rename(staging, path)
}

// Lock takes a lock file, waiting while another holds it; one older than
// staleLock was left by a process that died holding it.
func Lock(path string) (func(), error) {
	deadline := time.Now().Add(10 * time.Second)
	for {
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
			continue
		}
		if time.Now().After(deadline) {
			return nil, errors.New("pipefall: " + path + " stayed locked")
		}
		time.Sleep(2 * time.Millisecond)
	}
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
