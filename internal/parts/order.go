package parts

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/proc"
)

// The order of an event's parts. Claude Code takes the hooks' texts in the
// order the hooks finish, so each part finishes only after the one before it:
//
//   - It takes its place as soon as it knows its event, by making its marker,
//     which holds its process (Enter).
//   - Once the parts know what goes in, it waits for the nearest part before it
//     that says its piece, until that part's process has ended (Follow). That
//     part followed those before it in the same way, so all of them are in.
//   - It says its piece, and says so in its marker first (Said).
//
// A part that dies, or fails, costs its own piece and nothing else. One that had
// taken its place is passed over as soon as its process has ended without its
// piece. One that never came is waited for until Wait has passed, and then shut
// out: a mark in its place, so that, starting late, it says nothing.
//
// A marker is only ever made where none is, so the first to make one decides
// it: a part goes in once, whatever runs it, and never after the part that
// followed it. It holds the process's id and its start time, so a process that
// has ended is never mistaken for a new one given the same id. The markers stay
// until the last part has followed all the others. It marks the event done, and
// takes them away (Finish).

const (
	// shutOut is what the marker of a part that will not go in holds.
	shutOut = "shut out"
	// said is the marker's second line, once the part says its piece.
	said = "said"
)

// Enter's answers when a part must say nothing: the part after it gave up
// waiting for it, or it has gone in before.
var (
	ErrShutOut = errors.New("the part after this one gave up waiting for it")
	ErrWentIn  = errors.New("this part has gone in already")
)

// marker is the file that takes a part's place in the order.
func marker(folder, key string, part int) string {
	return filepath.Join(folder, fmt.Sprintf("%s.part%d.pid", key, part))
}

// done is the file that marks an event whose parts have all gone in.
func done(folder, key string) string { return filepath.Join(folder, key+".done") }

// Enter puts a part in the order: its marker, holding this process.
func Enter(folder, key string, part int) error {
	path := marker(folder, key, part)
	if err := Mark(path, proc.Self().String()); errors.Is(err, fs.ErrExist) {
		if lines, _ := Marked(path); slices.Contains(lines, shutOut) {
			return ErrShutOut
		}
		return ErrWentIn
	} else if err != nil {
		return err
	}
	// The last part marks the event done before it takes the markers away: one
	// that finds its place free after that finds the mark.
	if _, err := os.Stat(done(folder, key)); err == nil {
		Leave(folder, key, part)
		return ErrWentIn
	}
	return nil
}

// Leave takes the place of a part that turns out to have no piece away again:
// no part waits for it.
func Leave(folder, key string, part int) { Unmark(marker(folder, key, part)) }

// Follow waits until the parts before this one have gone in, and gives the
// numbers of those that are missing, last first. It returns only so: a marker
// it can't yet read or make is tried again, and Claude Code's timeout for the
// hook bounds the whole.
func Follow(folder, key string, part int) (missing []int) {
	deadline := time.Now().Add(Wait)
	for before := part - 1; before >= 1; before-- {
		path := marker(folder, key, before)
		if p, out := entered(path, deadline); !out {
			for p.Alive() {
				p.Wait(Wait)
			}
			if lines, _ := Marked(path); slices.Contains(lines, said) {
				orderNote(folder, OrderNote{Key: key, Part: part, Did: "followed", Before: before, BeforePID: p.PID})
				time.Sleep(AfterExit)
				return missing
			}
		}
		orderNote(folder, OrderNote{Key: key, Part: part, Did: "missing", Before: before})
		missing = append(missing, before)
	}
	return missing
}

// entered is the process of the part whose marker is at path, once it is there,
// or out when the part is shut out: by itself, or here, once the deadline has
// passed.
func entered(path string, deadline time.Time) (p proc.Process, out bool) {
	for {
		if lines, _ := Marked(path); len(lines) > 0 {
			if lines[0] == shutOut {
				return proc.Process{}, true
			}
			if p, ok := proc.Parse(lines[0]); ok {
				return p, false
			}
		}
		// Past the deadline, shut it out; if it entered just now, its marker
		// is read once it is written.
		if time.Now().After(deadline) && Mark(path, shutOut) == nil {
			return proc.Process{}, true
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Said marks that a part says its piece now. Were the mark to fail, the part
// after it would name this one missing and follow the one before it, which has
// ended too: the order holds.
func Said(folder, key string, part int) {
	for range 10 {
		f, err := os.OpenFile(marker(folder, key, part), os.O_APPEND|os.O_WRONLY, 0)
		if err == nil {
			f.WriteString(said + "\n")
			f.Close()
		}
		if err == nil || errors.Is(err, fs.ErrNotExist) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	orderNote(folder, OrderNote{Key: key, Part: part, Did: "says"})
}

// Finish is for the last part, once it has followed all the others: it marks
// the event done, so that none of its parts goes in again, and takes their
// markers away.
func Finish(folder, key string, last int) {
	if err := Mark(done(folder, key), time.Now().UTC().Format(time.RFC3339)); err != nil && !errors.Is(err, fs.ErrExist) {
		return // the markers stay, and keep every part out themselves
	}
	for part := 1; part <= last; part++ {
		Leave(folder, key, part)
	}
}

// marks counts the marks this process has made, to name each apart while it is
// written: one linked into place already is still the same file.
var marks atomic.Int64

// Mark makes the file at path, holding content and a line end, unless one is
// there: then the error is fs.ErrExist, and what is there stands. It is written
// whole under a name of its own and linked into place, which fails where a file
// is: so it is never seen half written, and the first to make it decides it for
// all. Where the file system has no hard links it is made in place, and a reader
// takes a line only once it has ended (Marked).
func Mark(path, content string) error {
	content += "\n"
	staging := fmt.Sprintf("%s.%d-%d.tmp", path, os.Getpid(), marks.Add(1))
	if err := os.WriteFile(staging, []byte(content), 0o644); err != nil {
		return err
	}
	defer Unmark(staging)
	if err := os.Link(staging, path); err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if errors.Is(err, fs.ErrPermission) {
		return fs.ErrExist // on Windows, a file there that is being taken away
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString(content)
	return errors.Join(err, f.Close())
}

// Marked is the lines of a file Mark made, those that have ended; none when it
// isn't there. Windows refuses to open a file for a moment while a scanner looks
// at it, so one that can't be read is tried again for a while.
func Marked(path string) ([]string, error) {
	var err error
	for range 10 {
		var data []byte
		if data, err = os.ReadFile(path); err == nil {
			lines := strings.Split(string(data), "\n")
			return lines[:len(lines)-1], nil
		}
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	return nil, err
}

// Unmark takes a file Mark made away, trying again for a while where Windows
// refuses because someone is reading it.
func Unmark(path string) {
	for range 10 {
		if err := os.Remove(path); err == nil || errors.Is(err, fs.ErrNotExist) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// OrderLog is the file, in a folder of markers, that holds a test's order
// notes, written only while PIPEFALL_TEST_ORDERLOG is set.
const OrderLog = "order.log"

// OrderNote is one line of a test's order log: what a part did to keep the
// order, and when. Tests take the order from these notes: a test's own clock
// of when each process ended can't be trusted on a busy machine, where the
// test learns of the ends out of order.
type OrderNote struct {
	Time      time.Time `json:"time"`
	PID       int       `json:"pid"`
	Key       string    `json:"key"`
	Part      int       `json:"part"`
	Did       string    `json:"did"`              // "says", "followed" or "missing"
	Before    int       `json:"before,omitempty"` // the part followed, or found missing
	BeforePID int       `json:"beforePid,omitempty"`
}

// orderNote appends a note to the folder's order log, when a test asks.
func orderNote(folder string, n OrderNote) {
	if os.Getenv("PIPEFALL_TEST_ORDERLOG") == "" {
		return
	}
	n.Time, n.PID = time.Now(), os.Getpid()
	line, _ := json.Marshal(n)
	f, err := os.OpenFile(filepath.Join(folder, OrderLog), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	f.Write(append(line, '\n'))
	f.Close()
}
