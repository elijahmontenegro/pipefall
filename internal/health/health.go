// Package health keeps the record a new version of pipefall is judged by
// while it is on trial, after an update, before the version it replaced is
// let go.
//
// Each hook run of the version on trial notes, in the state folder, that it
// started; when it ends it turns that note into one that it ended well, or
// one that says how it failed: a panic, recovered. A run that never ends
// leaves its start note behind with a process that is gone: it crashed, or
// was stopped. The version before, still installed, runs the session-start
// upkeep during the trial, and reads these notes there (Judge). A run that comes
// with every message notes itself only where it failed (WatchFaults).
package health

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/proc"
	"github.com/elijahmontenegro/pipefall/internal/release"
)

var (
	mu    sync.Mutex
	fault error
)

// Fault notes that this run failed: the hooks call it when they recover
// from a panic, which they never let reach Claude Code.
func Fault(err error) {
	mu.Lock()
	defer mu.Unlock()
	if fault == nil {
		fault = err
	}
}

// Faulted is the first fault this run noted, or nil.
func Faulted() error {
	mu.Lock()
	defer mu.Unlock()
	return fault
}

// Dir is where a version's runs are noted.
func Dir(version string) string { return filepath.Join(own.State(), "trial", version) }

// note is what a run notes of itself.
type note struct {
	Command string    `json:"command"`
	Started time.Time `json:"started"`
	Ended   time.Time `json:"ended,omitempty"`
	Error   string    `json:"error,omitempty"`
}

// Render is what a run that renders notes itself as. A session that ends can stop
// such a run, which is no fault of its version, so Judge passes it over; and so
// does the version before, which judges this one by the same name.
const Render = "restore prepare"

// Watch notes that a hook run of this binary started, if it is pipefall's
// own copy and its version is on trial, and returns what notes how it ended.
// Elsewhere it does nothing.
func Watch(command string) func() {
	base, ok := onTrial()
	n := note{Command: command, Started: time.Now().UTC()}
	if !ok || n.write(base+".run") != nil {
		return func() {}
	}
	return func() {
		if n.end(base) == nil {
			os.Remove(base + ".run")
		}
	}
}

// WatchFaults is Watch for a run that is no proof of its version: one that comes with every
// message, has nothing to do, and can be stopped by the person's next key. Were these
// noted as others are, ten messages would prove a version that never handed anything on,
// and one that was stopped would fail it. So one that ends well leaves nothing; only
// one that failed is noted.
func WatchFaults(command string) func() {
	n := note{Command: command, Started: time.Now().UTC()}
	return func() {
		if Faulted() == nil {
			return
		}
		if base, ok := onTrial(); ok {
			n.end(base)
		}
	}
}

// onTrial is what the notes of this run are named, before their extension, where this
// binary is pipefall's own copy and its version is on trial.
func onTrial() (base string, ok bool) {
	if !own.IsOwn() {
		return "", false
	}
	rec, there := own.Read()
	dir := Dir(release.Version)
	if !there || rec.OnTrial == nil || rec.Version != release.Version || os.MkdirAll(dir, 0o755) != nil {
		return "", false
	}
	self := proc.Self()
	return filepath.Join(dir, fmt.Sprintf("%d-%d", self.PID, self.Start)), true
}

func (n note) write(path string) error {
	data, _ := json.Marshal(n)
	return os.WriteFile(path, data, 0o644)
}

// end notes that the run ended, and how.
func (n note) end(base string) error {
	n.Ended = time.Now().UTC()
	if err := Faulted(); err != nil {
		n.Error = err.Error()
		return n.write(base + ".fail")
	}
	return n.write(base + ".ok")
}

// Verdict is how a version on trial stands.
type Verdict int

const (
	Undecided Verdict = iota
	Proven
	Failed
)

// The bar a version on trial must clear: Runs runs that ended well over a
// day, or at least one over a week, and none that failed.
const (
	Runs     = 10
	Day      = 24 * time.Hour
	Week     = 7 * Day
	starting = 30 * time.Second // a run's note older than this, with its process gone, is a run that never ended
)

// Judge reads the notes of the version on trial and says how it stands, and
// why, as one line.
func Judge(version string, since, now time.Time) (Verdict, string) {
	entries, _ := os.ReadDir(Dir(version))
	ok := 0
	for _, e := range entries {
		name := e.Name()
		path := filepath.Join(Dir(version), name)
		var n note
		data, err := os.ReadFile(path)
		if err == nil {
			json.Unmarshal(data, &n)
		}
		switch filepath.Ext(name) {
		case ".ok":
			ok++
		case ".fail":
			return Failed, fmt.Sprintf("a run of %s (%s) failed: %s", version, n.Command, firstLine(n.Error))
		case ".run":
			if n.Command == Render {
				continue
			}
			p, parsed := proc.Parse(strings.ReplaceAll(strings.TrimSuffix(name, ".run"), "-", " "))
			if parsed && !p.Alive() && now.Sub(n.Started) > starting {
				return Failed, fmt.Sprintf("a run of %s (%s) never ended: it crashed or was stopped", version, n.Command)
			}
		}
	}
	age := now.Sub(since)
	if ok >= Runs && age >= Day || ok >= 1 && age >= Week {
		return Proven, strconv.Itoa(ok) + " runs ended well over " + age.Round(time.Hour).String()
	}
	return Undecided, fmt.Sprintf("%d runs ended well so far, over %s", ok, age.Round(time.Minute))
}

// Clear forgets a version's notes.
func Clear(version string) { os.RemoveAll(Dir(version)) }

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}
