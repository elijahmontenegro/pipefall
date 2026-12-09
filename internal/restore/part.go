package restore

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/proc"
)

// insertPart is the SessionStart hook after a compaction: it waits for the
// event's rendering and returns its part, in order after the part before it.
func (r *run) insertPart(args []string, stdin io.Reader) {
	part, count, err := flags(args)
	if err != nil {
		r.fail(err)
		return
	}
	r.part = part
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
	pieces := parts.Cut(text)
	tokens, source := r.budget(ev, rendered)
	k := Fit(pieces, count, Room(tokens), rendered.Document)
	number := parts.Piece(r.part, len(pieces), k)
	if number == 0 {
		return
	}
	context := Label(number, len(pieces))
	if r.part == 1 {
		context += Note(len(pieces), k, rendered.Document)
	}
	context += "\n" + pieces[number-1]
	key := r.place.key(ev.ID)
	stopped, err := parts.AfterPreviousUnless(r.place.folder, key, r.part, r.lateMarked)
	if err != nil {
		r.fail(err)
		return
	}
	if stopped {
		return
	}
	if r.part == k {
		parts.FinishLast(r.place.folder, key, r.part)
		r.consume(&ev, Consumed{Parts: k, Pieces: len(pieces), Tokens: tokens, Source: source})
	}
	parts.Said(r.place.folder, key, r.part)
	r.say(context)
}

// Room is how many UTF-16 units a restore may take when the session held
// tokens before it compacted: 1/Share of them, or of parts.Floor if it held
// less, as a session compacted by hand early on has room for more.
func Room(tokens int64) int { return int(max(tokens, parts.Floor) * CharsPerToken / Share) }

// Note is what the first part adds to its label when parts are left out.
func Note(total, k int, document string) string { return parts.Note(total, k, document) }

// Fit is how many parts a restore of these pieces takes: the first piece and
// as many of the newest as fit in budget UTF-16 units with their labels, at
// most count, and never fewer than the first and the newest (parts.Fit).
func Fit(pieces []string, count, budget int, document string) int {
	return parts.Fit(pieces, count, budget, Label, document)
}

// budget is how many tokens the session held before it compacted, and where
// the figure comes from: this compaction's own record when the log holds it
// (Claude Code writes it after the SessionStart hooks have run), else the
// usage of the last reply before it, else the compaction before it.
func (r *run) budget(ev Event, rendered Rendered) (int64, string) {
	if tokens := boundaryAfter(r.sessionLog, ev.Size); tokens > 0 {
		return tokens, "this compaction's record"
	}
	if rendered.Tokens > 0 {
		return rendered.Tokens, "the last reply before it"
	}
	if rendered.Boundary > 0 {
		return rendered.Boundary, "the compaction before it"
	}
	return DefaultTokens, "the default"
}

// boundaryAfter is the figure of the newest compaction recorded in the log
// after offset, or 0. A part reads no more than 64 MiB for it.
func boundaryAfter(log string, offset int64) int64 {
	f, err := os.Open(log)
	if err != nil {
		return 0
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size()-offset > 64<<20 || info.Size() <= offset {
		return 0
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return 0
	}
	var tokens int64
	reader := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := reader.ReadBytes('\n')
		if bytes.Contains(line, boundaryMark) {
			var st Stats
			st.track(line)
			if st.Boundary > 0 {
				tokens = st.Boundary
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return 0
			}
			return tokens
		}
	}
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

// Parts are a restore's parts among an added context's texts, as Claude Code
// records them: those that open with a restore's label, or with the line said
// instead of the record, as the transcript tool reads them.
func Parts(content json.RawMessage) []string {
	var found []string
	for _, item := range Items(content) {
		if _, ok := parts.ReadRestore(item); ok {
			found = append(found, item)
		}
	}
	return found
}
