// Package parts cuts a handover into the parts its hook entries insert, labels
// them, and orders them: Claude Code inserts the parts in the order their
// hooks finish, so each part finishes only after the one before it.
package parts

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/proc"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

const (
	// Count is how many parts a handover has room for: one hook entry each.
	Count = 40

	// Cap is how much of one hook's additionalContext Claude Code inserts
	// whole, in UTF-16 units, as JavaScript counts a string's length. Beyond
	// it, Claude Code saves the output to a file and inserts a preview.
	Cap = 10000

	// Size is the most a piece holds, in UTF-16 units: with its label, a part
	// stays under Cap.
	Size = 9000

	// Wait is how long a part waits for the part before it to start, or to end.
	Wait = 240 * time.Second

	// AfterExit is the pause after the part before has ended, so that Claude
	// Code has taken in its output before this part's comes. In shell form it
	// was 250 ms, for the shell that ended just after each part; in exec form
	// the process Claude Code watches is the binary itself, and five real
	// handovers went in whole and in order with none. 20 ms is a margin.
	// A handover's or a restore's parts go in at most one AfterExit apart
	// once their text is ready, so it sets their floor: (parts - 1) x
	// AfterExit. The hooks' timeouts allow for it (internal/hooks).
	AfterExit = 20 * time.Millisecond
)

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

// marker is the file that records a part's process while it runs.
func marker(folder, key string, part int) string {
	return filepath.Join(folder, fmt.Sprintf("%s.part%d.pid", key, part))
}

// AfterPrevious records this part's process, and waits until the part before
// it has ended.
//
// The files are named for the agent starting (key), so a file left by another
// start is never waited on. Each is written whole under another name and then
// renamed into place, so the part after it never finds the name with nothing
// in it yet. A file holds the process's id and its start time, so a process
// that has ended is never mistaken for a new one given the same id.
func AfterPrevious(folder, key string, part int) error {
	_, err := AfterPreviousUnless(folder, key, part, nil)
	return err
}

// AfterPreviousUnless is AfterPrevious, giving up as soon as stop reports
// true while it waits: then it takes its own file away and reports true.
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
	os.Remove(previous)
	time.Sleep(AfterExit)
	return false, nil
}

// FinishLast takes the last part's own marker away, as nothing waits on it.
func FinishLast(folder, key string, part int) {
	os.Remove(marker(folder, key, part))
}
