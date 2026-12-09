// Package parts cuts a handover into the parts its hook entries insert, labels
// them, and orders them: Claude Code inserts the parts in the order their
// hooks finish, so each part finishes only after the one before it.
package parts

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/proc"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

const (
	// Count is how many parts a handover has room for: one hook entry each,
	// as many as a restore's. That is room for a transcript of about 2,000
	// lines (the renderer's cap) to go in whole, its lines averaging up to
	// about 290 UTF-16 units; real handovers run about 90 to 130. Only a
	// charge's agent starts run them, so the room costs nothing elsewhere.
	Count = 64

	// Cap is how much of one hook's additionalContext Claude Code inserts
	// whole, in UTF-16 units, as JavaScript counts a string's length. Beyond
	// it, Claude Code saves the output to a file and inserts a preview.
	Cap = 10000

	// Size is the most a piece holds, in UTF-16 units: with its label, a part
	// stays under Cap.
	Size = 9000

	// Longest is the longest line a transcript may hold for its parts to
	// make it again exactly (CutExact): one shorter than Cap, so that even
	// after an empty line a part ends at a line end. The transcript tool
	// breaks a longer line in two.
	Longest = Cap - 1

	// AfterExit is the pause after the part before has ended, so that Claude
	// Code has taken in that part's end before this part's comes. Claude Code
	// learns of its hooks' ends in its event loop; when the loop is busy for
	// longer than the gap, two ends reach it at once, and it takes them in an
	// order that need not be theirs: libuv, for one, calls the exit callbacks
	// of children that ended together in the order it started them. On a busy
	// runner, an observer learning of ends after the processes (the tests'
	// own, Go) took parts 20 ms apart out of order, again and again; the
	// earlier hook's 250 ms ran for weeks with no part out of order. A
	// handover's or a restore's parts go in about one AfterExit apart once
	// their text is ready, so it sets their floor: (parts - 1) x AfterExit,
	// 3 s for 13 parts, about 16 s for 64. The hooks' timeouts allow for it
	// (internal/hooks).
	AfterExit = 250 * time.Millisecond

	// CharsPerToken is how many UTF-16 units a token is taken to be, when a
	// handover's or a restore's budget in tokens becomes room for parts.
	CharsPerToken = 4

	// Floor is the fewest tokens a handover's or a restore's budget takes its
	// share of: 200,000, the smallest context window of current Claude
	// models. What an agent held stands for its window only when it stopped at
	// its limit; one that finished early held little, though the agent after
	// it has room.
	Floor = 200000
)

// Joiner is what Claude Code puts between two hooks' added contexts when it
// puts them into the model's input as one block, measured on Claude Code
// 2.1.340: one line end, each text kept exactly as the hook printed it, an
// empty one left out.
const Joiner = "\n"

// Wait is how long a part waits for the parts before it to enter the order;
// for the restore's parts, also how long one waits for the part before it to
// end. Tests shorten it.
var Wait = 240 * time.Second

// ResumeLine is the line the transcript tool ends a rendering with, where the
// agent resumes.
const ResumeLine = "[Claude Resuming...]"

// Units is the length of s in UTF-16 units.
func Units(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// head is the longest start of s of at most limit UTF-16 units, never
// splitting a character.
func head(s string, limit int) string {
	n := 0
	for i, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if n+w > limit {
			return s[:i]
		}
		n += w
	}
	return s
}

// Cut is the text in pieces of at most Size UTF-16 units, cut between lines
// where it can be. A line longer than a piece is cut between characters.
func Cut(s string) []string {
	var pieces []string
	piece, units := "", 0
	flush := func() {
		if piece != "" {
			pieces = append(pieces, piece)
			piece, units = "", 0
		}
	}
	for _, line := range text.SplitLines(s, true) {
		size := Units(line)
		for size > Size {
			flush()
			first := head(line, Size)
			pieces = append(pieces, first)
			line = line[len(first):]
			size = Units(line)
		}
		if units+size > Size {
			flush()
		}
		piece += line
		units += size
	}
	flush()
	return pieces
}

// Label is the line a part starts with. The transcript tool takes it as a cut
// mark, whatever its words, when it follows a chain of agents.
func Label(part, total int) string {
	return fmt.Sprintf("[The transcript of the agent of your charge before you, part %d of %d]", part, total)
}

// Piece is the number of the piece hook entry carries, or 0 for none, when a
// handover of total pieces has room for count. When they all fit, entry k
// carries piece k. When they do not, the first piece goes in, as it holds the
// rendering's preamble (how to read what follows, and where the whole record
// is), then the newest, with the line the agent resumes at: the oldest after
// the first are left out, which is also what the transcript tool gives up
// first when it trims.
func Piece(entry, total, count int) int {
	switch {
	case entry < 1 || entry > min(total, count):
		return 0
	case total <= count || entry == 1:
		return entry
	default:
		return total - count + entry
	}
}

// Left is the pieces left out, first to last, or 0, 0 when they all fit.
func Left(total, count int) (int, int) {
	if total <= count {
		return 0, 0
	}
	return 2, total - count + 1
}

// Note is what the first part's label adds when k parts of total pieces go in
// and the rest are left out, or "" when they all go in: which, how many, and
// where they are.
func Note(total, k int, where string) string {
	from, to := Left(total, k)
	if from == 0 {
		return ""
	}
	return fmt.Sprintf(" [Parts %d to %d, the oldest after this one, did not fit: %d of %d left out. They are in %s.]",
		from, to, to-from+1, total, where)
}

// Fit is how many parts of these pieces go in within budget UTF-16 units, their
// labels and the first part's note counted: the first piece, which holds the
// preamble and where the whole record is, then as many of the newest as fit, at
// most count. It is never fewer than the first piece and the newest, which ends
// where the agent resumes. label is the parts' label, and where is the file the
// note names.
func Fit(pieces []string, count, budget int, label func(part, total int) string, where string) int {
	total := len(pieces)
	most := min(total, count)
	units := make([]int, total)
	for i, piece := range pieces {
		units[i] = Units(piece)
	}
	for k := most; k > 2; k-- {
		if cost(units, k, label, where) <= budget {
			return k
		}
	}
	return min(2, most)
}

// cost is the UTF-16 units k parts of the pieces take, labels and note too.
func cost(units []int, k int, label func(part, total int) string, where string) int {
	total := len(units)
	n := Units(Note(total, k, where))
	for entry := 1; entry <= k; entry++ {
		number := Piece(entry, total, k)
		n += Units(label(number, total)) + 1 + units[number-1]
	}
	return n
}

// CutExact is s in the parts that, joined as Claude Code joins them (Join), are s
// again exactly. Each is s between two of its line ends, the line end between
// them left out for the join to put back; each holds at most Cap UTF-16 units,
// as many as fit, and none is empty, since Claude Code inserts nothing for an
// empty one and its line end would be lost. While no line is longer than
// Longest there is always such a cut. A longer line is cut between characters,
// and there the join adds a line end: the transcript tool never writes one
// for a hook.
func CutExact(s string) []string {
	var pieces []string
	for s != "" {
		if Units(s) <= Cap {
			return append(pieces, s)
		}
		window := head(s, Cap+1) // a cut at its last byte leaves Cap units
		at := -1
		for i := len(window) - 1; i > 0; i-- {
			// Never at the last line end: the part after it would be empty.
			if window[i] == '\n' && i < len(s)-1 {
				at = i
				break
			}
		}
		if at < 0 {
			first := head(s, Cap)
			pieces = append(pieces, first)
			s = s[len(first):]
			continue
		}
		pieces = append(pieces, s[:at])
		s = s[at+1:]
	}
	return pieces
}

// Join is the parts as Claude Code puts them into the model's input, joined
// by Joiner.
func Join(pieces []string) string {
	return strings.Join(pieces, Joiner)
}

// marker is the file that records a part's process while it runs.
func marker(folder, key string, part int) string {
	return filepath.Join(folder, fmt.Sprintf("%s.part%d.pid", key, part))
}

// The handover's order. A part enters it by making its marker, which holds
// its process, and then follows: it waits for the part before it to enter,
// and then until that part's process has ended. The markers are named for the
// agent starting (key), so a marker left by another start is never waited on.
// A marker holds the process's id and its start time, so a process that has
// ended is never mistaken for a new one given the same id.
//
// A marker is only ever made where none is, so the first to make it decides
// it. A part that can't put its piece in, or one the part after it has given
// up waiting for, has a shut-out mark in place of its marker: the part after
// it then knows it is missing at once, says so, and follows the part before
// it instead. A part can never go in after the part that followed it, and none
// is left out unsaid.

// shutOut is what the marker of a part that will not go in holds.
const shutOut = "shut out"

// ErrShutOut is Enter's answer when the part's place is taken: the part
// after it gave up waiting for it. It must then say nothing.
var ErrShutOut = errors.New("the part after this one gave up waiting for it")

// Enter puts a part in the order: its marker, holding this process.
func Enter(folder, key string, part int) error {
	return mark(marker(folder, key, part), proc.Self().String())
}

// ShutOut marks a part that will not go in, so the part after it follows
// the one before it at once. A part already shut out stays so.
func ShutOut(folder, key string, part int) error {
	if err := mark(marker(folder, key, part), shutOut); err != nil && !errors.Is(err, ErrShutOut) {
		return err
	}
	return nil
}

// mark makes the marker at path, holding content and a line end, unless one
// is there. It is written whole under a name of its own and linked into
// place, which fails where a marker is: so a marker is never seen half
// written, and only the first made at a path counts. Where the file system
// has no hard links it is made in place, and a reader takes it only once its
// line has ended (whole).
func mark(path, content string) error {
	content += "\n"
	staging := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(staging, []byte(content), 0o644); err != nil {
		return err
	}
	defer os.Remove(staging)
	err := os.Link(staging, path)
	if err == nil {
		return nil
	}
	if errors.Is(err, fs.ErrExist) {
		return ErrShutOut
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return ErrShutOut
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString(content)
	return errors.Join(err, f.Close())
}

// whole is a marker's content once its line has ended, else "".
func whole(data []byte) string {
	s := string(data)
	if !strings.HasSuffix(s, "\n") || strings.Count(s, "\n") != 1 {
		return ""
	}
	return strings.TrimSuffix(s, "\n")
}

// Follow waits until the parts before this one have gone in, and gives the
// numbers of those that are missing, last first. It waits for the part
// before to enter, until Wait has passed since it began, and then for as long
// as that part's process runs: a part that has entered is never overtaken. A
// part that hasn't entered by then is shut out, so it can never go in late;
// a part shut out is missing, and Follow follows the one before it instead.
// It returns only so: a marker it can't yet read or make is tried again, and
// Claude Code's timeout for the hook bounds the whole.
func Follow(folder, key string, part int) []int {
	deadline := time.Now().Add(Wait)
	var missing []int
	for before := part - 1; before >= 1; before-- {
		path := marker(folder, key, before)
		p, out := entered(path, deadline)
		if out {
			orderNote(folder, OrderNote{Key: key, Part: part, Did: "missing", Before: before})
			missing = append(missing, before)
			continue
		}
		for p.Alive() {
			p.Wait(Wait)
		}
		orderNote(folder, OrderNote{Key: key, Part: part, Did: "followed", Before: before, BeforePID: p.PID})
		os.Remove(path)
		time.Sleep(AfterExit)
		return missing
	}
	return missing
}

// entered is the process of the part whose marker is at path, once it is
// there, or out when the part is shut out: by itself, or here, once the
// deadline has passed.
func entered(path string, deadline time.Time) (proc.Process, bool) {
	for {
		if data, err := os.ReadFile(path); err == nil {
			content := whole(data)
			if content == shutOut {
				return proc.Process{}, true
			}
			if p, ok := proc.Parse(content); ok {
				return p, false
			}
		}
		// Past the deadline, shut it out; if it entered just now, its marker
		// is read once it is written.
		if time.Now().After(deadline) && mark(path, shutOut) == nil {
			return proc.Process{}, true
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// AfterPreviousUnless records this part's process, and waits until the part
// before it has ended, at most Wait, giving up as soon as stop reports true
// while it waits: then it takes its own file away and reports true. The
// restore's parts use it.
//
// Each file is written whole under another name and then renamed into
// place, so the part after it never finds the name with nothing in it yet.
func AfterPreviousUnless(folder, key string, part int, stop func() bool) (bool, error) {
	mine := marker(folder, key, part)
	staging := mine + ".tmp"
	if err := os.WriteFile(staging, []byte(proc.Self().String()), 0o644); err != nil {
		return false, err
	}
	if err := os.Rename(staging, mine); err != nil {
		return false, err
	}
	if part == 1 {
		return false, nil
	}
	stopped := func() bool {
		if stop != nil && stop() {
			os.Remove(mine)
			return true
		}
		return false
	}
	previous := marker(folder, key, part-1)
	deadline := time.Now().Add(Wait)
	var before proc.Process
	for {
		if stopped() {
			return true, nil
		}
		data, err := os.ReadFile(previous)
		if err == nil {
			if p, ok := proc.Parse(string(data)); ok {
				before = p
				break
			}
		}
		if time.Now().After(deadline) {
			return false, fmt.Errorf("part %d never started", part-1)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if stop == nil {
		before.Wait(Wait)
	} else {
		for before.Alive() && time.Now().Before(deadline) {
			if stopped() {
				return true, nil
			}
			before.Wait(200 * time.Millisecond)
		}
	}
	did := "followed"
	if before.Alive() {
		did = "waited out"
	}
	orderNote(folder, OrderNote{Key: key, Part: part, Did: did, Before: part - 1, BeforePID: before.PID})
	os.Remove(previous)
	time.Sleep(AfterExit)
	return false, nil
}

// FinishLast takes the last part's own marker away, as nothing waits on it.
func FinishLast(folder, key string, part int) {
	os.Remove(marker(folder, key, part))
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
	Did       string    `json:"did"`              // "says", "followed", "missing", or "waited out"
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

// Said notes, for a test's order log, that a part says its piece now.
func Said(folder, key string, part int) {
	orderNote(folder, OrderNote{Key: key, Part: part, Did: "says"})
}
