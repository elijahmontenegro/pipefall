package restore

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/missing"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/proc"
	"github.com/elijahmontenegro/pipefall/internal/sent"
)

// insertPart is the SessionStart hook after a compaction: it waits for the
// event's rendering and returns its part, in order after the part before it.
func (r *run) insertPart(args []string, stdin io.Reader) {
	part, count, err := flags(args)
	if err != nil {
		r.fail(err)
		return
	}
	r.part, r.parts = part, count
	in, err := readInput(stdin)
	if err != nil {
		r.fail(err)
		return
	}
	if in.Event != "SessionStart" || in.Source != "compact" || !r.begin(in, "SessionStart") {
		return
	}
	r.due = true
	ev, rendered, ok := r.await()
	if !ok {
		return
	}
	r.insert(ev, rendered, count)
}

// flags reads --part K --parts N.
func flags(args []string) (part, count int, err error) {
	set := flag.NewFlagSet("restore", flag.ContinueOnError)
	set.SetOutput(io.Discard)
	set.IntVar(&part, "part", 0, "")
	set.IntVar(&count, "parts", 0, "")
	if err := set.Parse(args); err != nil {
		return 0, 0, fmt.Errorf("restore %q: %w", args, err)
	}
	if set.NArg() > 0 || count < 1 || part < 1 || part > count {
		return 0, 0, fmt.Errorf("restore %q: needs prepare, or --part K --parts N with K from 1 to N", args)
	}
	return part, count, nil
}

// await waits for this compaction's rendering, and reports whether there is
// one to insert. With no event to wait for, it starts a render. The first
// part alone decides when the wait is over: past the deadline, it says in one
// line where the whole record will be, and the others, seeing that, insert
// nothing.
func (r *run) await() (Event, Rendered, bool) {
	deadline := r.started.Add(Deadline)
	for {
		ev, s := r.look()
		switch s {
		case ready:
			var rendered Rendered
			if err := readJSON(r.place.of(ev.ID, "rendered.json"), &rendered); err != nil {
				r.fail(err)
				return Event{}, Rendered{}, false
			}
			return *ev, rendered, true
		case done:
			return Event{}, Rendered{}, false
		case failed:
			if r.part == 1 {
				r.say(failedLine(r.errorsLog(), r.sessionLog))
				r.consume(ev, Consumed{Said: "failed"})
			}
			return Event{}, Rendered{}, false
		}
		if r.part == 1 && time.Now().After(deadline) {
			r.giveUp(ev, s)
			return Event{}, Rendered{}, false
		}
		if r.part > 1 && (r.lateMarked() || time.Now().After(deadline.Add(Together))) {
			return Event{}, Rendered{}, false
		}
		if s == none || s == orphaned {
			r.start(ev, s)
		}
		time.Sleep(Poll)
	}
}

// giveUp is the first part past the deadline: it marks the parts as late, and
// says where the whole record will be, or, when nothing is rendering, that the
// restore could not be made.
func (r *run) giveUp(ev *Event, s state) {
	if err := writeFile(r.place.late(), []byte(strconv.FormatInt(r.started.UnixNano(), 10))); err != nil {
		r.note(err)
	}
	if s != waiting {
		r.note(fmt.Errorf("nothing was rendering this session's record after %s", Deadline))
		r.say(failedLine(r.errorsLog(), r.sessionLog))
		r.consume(ev, Consumed{Said: "failed"})
		return
	}
	r.say(lateLine(r.place.output()))
	r.consume(ev, Consumed{Said: "late"})
}

// lateMarked reports whether the first part of these parts gave up waiting.
func (r *run) lateMarked() bool {
	data, err := os.ReadFile(r.place.late())
	if err != nil {
		return false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	return err == nil && together(n, r.started)
}

// start renders the session's record now, when no event can be waited for:
// PreCompact did not run, or its render died. Under the session's lock, one
// part runs prepare on its own, so that the render goes on past the deadline
// while the parts, which the session waits for, do not.
func (r *run) start(previous *Event, s state) {
	lock := r.place.lock()
	f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		if info, statErr := os.Stat(lock); statErr == nil && time.Since(info.ModTime()) > 3*spawnWait {
			os.Remove(lock)
		}
		return
	}
	f.Close()
	defer os.Remove(lock)
	if _, now := r.look(); now != none && now != orphaned {
		return
	}
	size, trigger := int64(0), "session-start"
	if s == orphaned && previous != nil {
		size, trigger = previous.Size, previous.Trigger
	} else {
		info, err := os.Stat(r.sessionLog)
		if err != nil {
			r.fail(err)
			return
		}
		size = info.Size()
	}
	id := newID()
	exe, words, err := self()
	if err != nil {
		r.fail(err)
		return
	}
	args := append(words, "prepare", "--session", r.session, "--log", r.sessionLog,
		"--size", strconv.FormatInt(size, 10), "--trigger", trigger, "--id", id)
	cmd := exec.Command(exe, args...)
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		r.fail(err)
		return
	}
	cmd.Process.Release()
	for deadline := time.Now().Add(spawnWait); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		var ev Event
		if readJSON(r.place.event(), &ev) == nil && ev.ID == id {
			return
		}
	}
	r.note(fmt.Errorf("the render started as %s did not record itself within %s", id, spawnWait))
}

// insert returns this part of the rendering, if it has one, after the part
// before it has ended.
func (r *run) insert(ev Event, rendered Rendered, count int) {
	text, err := charge.ReadPlaced(rendered.Document)
	if err != nil {
		r.fail(err)
		return
	}
	// Cut for the join Claude Code was last seen to use.
	joiner := sent.Joiner()
	pieces := parts.CutWith(text, joiner)
	if parts.JoinWith(pieces, joiner) != text || len(pieces) > count {
		r.fail(fmt.Errorf("%s can't go in exactly: its %d parts, for %d entries, make it again: %v",
			rendered.Document, len(pieces), count, parts.JoinWith(pieces, joiner) == text))
		return
	}
	// The next session's upkeep checks Claude Code's record of what went in.
	if err := missing.Note(missing.Noted{Kind: logs.RestoreKind, Name: r.session, Key: r.session + "-" + ev.ID,
		Log: r.sessionLog, Offset: ev.Size, Transcript: rendered.Document, Joiner: &joiner}); err != nil {
		r.note(err)
	}
	if r.part > len(pieces) {
		return
	}
	key := r.place.key(ev.ID)
	stopped, err := parts.AfterPreviousUnless(r.place.folder, key, r.part, r.lateMarked)
	if err != nil {
		r.fail(err)
		return
	}
	if stopped {
		return
	}
	if r.part == len(pieces) {
		parts.FinishLast(r.place.folder, key, r.part)
		r.consume(&ev, Consumed{Parts: len(pieces)})
	}
	parts.Said(r.place.folder, key, r.part)
	r.say(pieces[r.part-1])
}

// boundariesSince is how many compactions the log records after offset, and
// whether it holds more than one compaction's hooks could see written: over
// 64 MiB since, or a log shorter than offset.
func boundariesSince(log string, offset int64) (n int, over bool) {
	f, err := os.Open(log)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, false
	}
	if info.Size() < offset || info.Size()-offset > 64<<20 {
		return 0, true
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return 0, false
	}
	reader := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := reader.ReadBytes('\n')
		if bytes.Contains(line, boundaryMark) {
			n++
		}
		if err != nil {
			return n, false
		}
	}
}
