// Package missing finds, after the fact, the parts of a handover or a restore
// that Claude Code did not put in. A part whose process crashed or was killed
// printed nothing, and nothing in the session says so: the model's input is
// the transcript and nothing else. So each handover and restore leaves a note
// (Note), and at the next session's start the upkeep reads Claude Code's own
// record of each (Check): the parts that went in, by the hooks that printed
// them, against the transcript they were cut from. Any with parts missing, or
// out of order, it tells the person in one line (Line). `pipefall check`
// shows the same.
package missing

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/ordered"
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/sent"
)

// What a note's age decides: a handover or a restore whose parts are not in
// the log this long after it was made, though the session went on, had none
// go in; a note this old is dropped, whatever it says.
const (
	Settle = 10 * time.Minute
	Drop   = 7 * 24 * time.Hour
)

// Noted is a handover or a restore to be checked against Claude Code's record.
type Noted struct {
	Kind string `json:"kind"` // logs.HandoverKind or logs.RestoreKind
	// Name is the agent's id, or the session's; Key names the note, once
	// for each handover or restore.
	Name string `json:"name"`
	Key  string `json:"key"`
	// Log is the log that records the insertion, the conversation's own. An
	// agent's may not exist yet: Folder is the project's folder of sessions, that
	// it will be under. Up to 0.5 a handover's note had no Log.
	Log    string `json:"log,omitempty"`
	Folder string `json:"folder,omitempty"`
	// Offset is where in the log the insertion's records start, at the
	// earliest.
	Offset int64 `json:"offset"`
	// Transcript is the file the parts were cut from, for Claude Code to
	// join with Joiner: sent.Default where a note doesn't say.
	Transcript string    `json:"transcript"`
	Joiner     *string   `json:"joiner,omitempty"`
	Made       time.Time `json:"made"`
}

// Folder is where the notes are kept.
func Folder() string { return filepath.Join(own.State(), "missing") }

// Pending reports whether any note waits to be checked.
func Pending() bool {
	entries, _ := os.ReadDir(Folder())
	return len(entries) > 0
}

// Note leaves a note of a handover or a restore, once however many of its
// parts make it: the first to write it does.
func Note(n Noted) error {
	if n.Made.IsZero() {
		n.Made = time.Now().UTC()
	}
	if err := os.MkdirAll(Folder(), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(n)
	if err != nil {
		return err
	}
	path := filepath.Join(Folder(), n.Kind+"-"+n.Key+".json")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

// Found is what a note's handover or restore was, as Claude Code recorded it.
type Found struct {
	Noted
	// Missing are the parts that did not go in, by number, of Total; all of
	// them when none did. InOrder is false when the parts went in out of
	// order. Differs is the first byte at which what the model was sent,
	// after Claude Code's heading, is not the transcript, or -1.
	Missing []int
	Total   int
	InOrder bool
	Differs int
}

// Check reads each note's log for what went in, and gives those that did not
// go in whole and in order, or not as the transcript is in what the model was
// sent. A note whose insertion is whole, or told, or too old, is taken away;
// one whose log does not record it yet stays. Where a request record shows
// Claude Code joining texts otherwise than the parts were cut for, it keeps
// the join seen, for the parts to come (sent.Learn), and gives the line that
// says so.
func Check(now time.Time) ([]Found, string) {
	entries, _ := os.ReadDir(Folder())
	var found []Found
	changed := ""
	for _, entry := range entries {
		path := filepath.Join(Folder(), entry.Name())
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		var n Noted
		data, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(data, &n) != nil || now.Sub(n.Made) > Drop {
			os.Remove(path)
			continue
		}
		f, done, joiner := n.check(now)
		if done {
			os.Remove(path)
		}
		if f != nil {
			found = append(found, *f)
		}
		if joiner == none {
			continue
		}
		before := sent.Joiner()
		if learned, err := sent.Learn(joiner, n.Log); err == nil && learned {
			changed = sent.Changed(before, joiner)
		}
	}
	return found, changed
}

// check is what went in for one note, whether the note is done with, and the
// join a request record showed, or a NUL where none did.
func (n Noted) check(now time.Time) (*Found, bool, string) {
	log := n.Log
	if n.Kind == logs.HandoverKind && !claude.Exists(log) {
		log = claude.AgentLog(n.Folder, n.Name)
	}
	data, err := os.ReadFile(n.Transcript)
	if err != nil {
		return nil, true, none // nothing left to check against
	}
	transcript := string(data)
	joiner := sent.Default
	if n.Joiner != nil {
		joiner = *n.Joiner
	}
	pieces := parts.CutWith(transcript, joiner)
	in, ok, went := inserted(log, n.Offset, n.Kind)
	switch {
	case ok && (in.Late || in.Failed):
		return nil, true, none // one line said instead, which the session sees
	case ok:
		seen := none
		differs := -1
		if block, found := sent.Find(log, in); found {
			if j, ok := sent.Observed(block.After, in.All); ok {
				seen = j
			}
			if same, at, _ := sent.Compare(block.Own, transcript); !same {
				differs = at
			}
		}
		missing, placed := Gaps(in, pieces)
		inOrder := InOrder(in)
		if placed && len(missing) == 0 && inOrder && differs < 0 {
			return nil, true, seen
		}
		if !placed {
			missing = nil
		}
		return &Found{Noted: n, Missing: missing, Total: len(pieces), InOrder: inOrder, Differs: differs}, true, seen
	case went && now.Sub(n.Made) > Settle:
		all := make([]int, len(pieces))
		for i := range all {
			all[i] = i + 1
		}
		return &Found{Noted: n, Missing: all, Total: len(pieces), InOrder: true, Differs: -1}, true, none
	}
	return nil, false, none
}

// none stands for no join seen: a byte no join holds.
const none = "\x00"

// inserted reads a log from offset for pipefall's first insertion of this
// kind, and says whether the session went on past where it would be: a reply
// recorded after the offset.
func inserted(log string, offset int64, kind string) (logs.Insertion, bool, bool) {
	f, err := os.Open(log)
	if err != nil {
		return logs.Insertion{}, false, false
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return logs.Insertion{}, false, false
	}
	var hooks logs.Hooks
	went := false
	reader := bufio.NewReaderSize(f, 1<<20)
	for read := int64(0); read < 256<<20; {
		line, err := reader.ReadBytes('\n')
		at := offset + read
		read += int64(len(line))
		switch {
		case bytes.Contains(line, []byte(`"hook_success"`)) || bytes.Contains(line, []byte(`"hook_additional_context"`)):
			if d, derr := ordered.Decode(bytes.TrimSpace(line)); derr == nil {
				if in, ok := hooks.Read(d); ok && in.Kind == kind {
					in.At = at
					return in, true, true
				}
			}
		case bytes.Contains(line, []byte(`"type":"assistant"`)):
			went = true
		}
		if err != nil {
			break
		}
	}
	return logs.Insertion{}, false, went
}

// InOrder reports whether the parts went in in order, by the numbers their
// hooks' commands give them.
func InOrder(in logs.Insertion) bool {
	for i, part := range in.Parts {
		if part < 1 || (i > 0 && part <= in.Parts[i-1]) {
			return false
		}
	}
	return true
}

// Gaps finds the items among a transcript's parts, at the places their hooks'
// commands name, and gives the parts missing between and around them; placed
// is false when the items are not the transcript's parts.
func Gaps(in logs.Insertion, pieces []string) (missing []int, placed bool) {
	if len(in.Items) == 0 || len(in.Items) > len(pieces) {
		return nil, false
	}
	at := map[int]bool{}
	for i, item := range in.Items {
		part := in.Parts[i]
		if part < 1 || part > len(pieces) || pieces[part-1] != item {
			return nil, false
		}
		at[part] = true
	}
	for part := 1; part <= len(pieces); part++ {
		if !at[part] {
			missing = append(missing, part)
		}
	}
	return missing, true
}

// Line is what the person is told of what Check found, in one line, or "".
func Line(found []Found) string {
	if len(found) == 0 {
		return ""
	}
	var said []string
	for _, f := range found {
		what := "the handover to agent " + f.Name
		if f.Kind == logs.RestoreKind {
			what = "the restore of session " + f.Name
			if claude.IsAgent(f.Log) {
				what = "the restore of agent " + f.Name
			}
		}
		switch {
		case len(f.Missing) > 0 && len(f.Missing) == f.Total:
			what += fmt.Sprintf(" went in with none of its %d parts", f.Total)
		case len(f.Missing) > 0:
			what += " went in with " + numbers(f.Missing) + " missing"
		case !f.InOrder:
			what += " went in out of order"
		default:
			what += " went in, but not as its transcript is"
		}
		said = append(said, what+" (`pipefall check "+f.Name+"`)")
	}
	return "pipefall: " + strings.Join(said, "; ") + "."
}

// numbers names parts: "part 3", "parts 3 and 7", "parts 3, 7 and 9".
func numbers(list []int) string {
	var names []string
	for _, n := range list {
		names = append(names, fmt.Sprint(n))
	}
	switch len(names) {
	case 1:
		return "part " + names[0]
	case 2:
		return "parts " + names[0] + " and " + names[1]
	}
	return "parts " + strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}
