package restore

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/proc"
)

// Event is one compaction's restore, as the run that renders it records it
// before it starts.
type Event struct {
	ID      string    `json:"id"`
	Session string    `json:"session"`
	Trigger string    `json:"trigger"`
	Log     string    `json:"log"`
	Size    int64     `json:"size"`  // the log's size then: the copy ends there
	Owner   string    `json:"owner"` // the rendering run: "pid start"
	Created time.Time `json:"created"`
}

// Rendered is what a finished rendering left.
type Rendered struct {
	Document string `json:"document"`
	Whole    string `json:"whole"`
	Tokens   int64  `json:"tokens"`          // the last reply's usage before it: what the session held
	Boundary int64  `json:"boundaryTokens"`  // the compaction before it: what the session held then
	Restores int    `json:"restoresStoodIn"` // earlier restores in the log: one line each

	Seconds float64 `json:"seconds"`
}

// Consumed is what a restore's last part records when it is done.
type Consumed struct {
	At     time.Time `json:"at"`
	Start  int64     `json:"start"` // when the parts started, in Unix nanoseconds
	Parts  int       `json:"parts"`
	Pieces int       `json:"pieces"`
	Tokens int64     `json:"tokens"`
	Source string    `json:"source"`
	Said   string    `json:"said,omitempty"` // "late" or "failed" when no part was inserted
	// Boundaries is how many compactions the session's log recorded after
	// the event, then: none, or this one's, if Claude Code wrote it before
	// its SessionStart hooks. A part that finds more is a later compaction's.
	Boundaries int `json:"boundaries,omitempty"`
}

// place is where one session's restores keep their files.
type place struct{ folder, session string }

// event is the session's latest event.
func (p place) event() string { return filepath.Join(p.folder, p.session+".event.json") }

// of is a file of one event's: rendered.json, failed.txt, consumed.json.
func (p place) of(id, kind string) string {
	return filepath.Join(p.folder, p.session+"-"+id+"."+kind)
}

// late marks that the first part gave up waiting: it holds when the parts
// started.
func (p place) late() string { return filepath.Join(p.folder, p.session+".late") }

// lock is held while a part starts a render.
func (p place) lock() string { return filepath.Join(p.folder, p.session+".lock") }

// output is the folder the transcript tool renders the session into.
func (p place) output() string { return filepath.Join(p.folder, p.session) }

// key names an event's part markers.
func (p place) key(id string) string { return p.session + "-" + id }

// writeFile writes data whole under another name and renames it into place,
// trying again for a while, as Windows refuses to replace a file someone is
// reading.
func writeFile(path string, data []byte) error {
	staging := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(staging, data, 0o644); err != nil {
		return err
	}
	var err error
	for range 40 {
		if err = os.Rename(staging, path); err == nil {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	os.Remove(staging)
	return err
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, append(data, '\n'))
}

// readJSON reads a file written by writeJSON, trying again for a moment while
// it is being replaced.
func readJSON(path string, v any) error {
	var err error
	for range 10 {
		var data []byte
		if data, err = os.ReadFile(path); err == nil {
			return json.Unmarshal(data, v)
		}
		if errors.Is(err, fs.ErrNotExist) {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
	return err
}

// state is where an event stands, for a part that has just started.
type state int

const (
	none     state = iota // no event to wait for: one must be started
	waiting               // its render is under way
	orphaned              // its render ended before it was done
	ready                 // it is rendered
	failed                // its render failed
	done                  // this compaction's restore is done already
)

// together reports whether a time recorded by a part, in Unix nanoseconds,
// is from parts started with this one.
func together(recorded int64, started time.Time) bool {
	d := time.Duration(recorded - started.UnixNano())
	return d < Together && d > -Together
}

// look reads the session's latest event and where it stands. An event already
// consumed by an earlier compaction's parts, or over Stale old with its owner
// gone, does not count.
//
// A consumed event is this compaction's, however late a part comes, while the
// session's log records no more compactions after it than when it was
// consumed. Claude Code writes a compaction's boundary once, after its
// SessionStart hooks have all returned (or, were it to change, before them:
// the count at consumption holds it), so a part of this compaction finds the
// count unchanged, and a part of the next one, which has no event of its own,
// finds the boundary this one left.
func (r *run) look() (*Event, state) {
	var ev Event
	if err := readJSON(r.place.event(), &ev); err != nil || !safeName(ev.ID) {
		// An event that is there but can't be read now (Windows refuses a
		// file a scanner holds, for as long as it holds it) is a render under
		// way, never none: none would start a second one.
		var opening *fs.PathError
		if errors.As(err, &opening) && !errors.Is(err, fs.ErrNotExist) {
			return nil, waiting
		}
		return nil, none
	}
	var c Consumed
	if readJSON(r.place.of(ev.ID, "consumed.json"), &c) == nil {
		if n, over := boundariesSince(r.sessionLog, ev.Size); !over && n == c.Boundaries {
			return &ev, done
		}
		return &ev, none
	}
	// The owner records the end of its render before it ends, so once it is
	// gone, the record is there or never will be.
	owner, known := proc.Parse(ev.Owner)
	alive := known && owner.Alive()
	switch {
	case !alive && time.Since(ev.Created) > Stale:
		return &ev, none
	case claude.Exists(r.place.of(ev.ID, "rendered.json")):
		return &ev, ready
	case claude.Exists(r.place.of(ev.ID, "failed.txt")):
		return &ev, failed
	case alive:
		return &ev, waiting
	}
	return &ev, orphaned
}

// consume records that the event's restore is done.
func (r *run) consume(ev *Event, c Consumed) {
	if ev == nil {
		return
	}
	c.At = time.Now().UTC()
	c.Start = r.started.UnixNano()
	c.Boundaries, _ = boundariesSince(r.sessionLog, ev.Size)
	if err := writeJSON(r.place.of(ev.ID, "consumed.json"), c); err != nil {
		r.note(err)
	}
}
