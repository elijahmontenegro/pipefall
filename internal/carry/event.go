package carry

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/proc"
)

// Event is one filling of a conversation's context, recorded before its
// transcript is rendered: by the PreCompact hook, or, where that gave no notice,
// by the first of its parts. A conversation's file holds its newest.
type Event struct {
	ID string `json:"id"`
	Conversation
	// Hook is the hook whose parts put the transcript in, and Parts how many
	// entries it has.
	Hook  string `json:"hook"`
	Parts int    `json:"parts"`
	// Size is how far the conversation's own log had been written then: its
	// transcript ends there.
	Size    int64     `json:"size"`
	Created time.Time `json:"created"`
	// Maker is the part that recorded it, where one did, and Owner the run that
	// renders it, each as "pid start".
	Maker string `json:"maker,omitempty"`
	Owner string `json:"owner"`
	// Lineage is the work the conversation goes on from, and Transcript the file
	// that will hold it, once the run that renders it has found them.
	Lineage    *charge.Lineage `json:"lineage,omitempty"`
	Transcript string          `json:"transcript,omitempty"`
}

// key names the event's own files.
func (ev Event) key() string { return ev.Name + "-" + ev.ID }

// Rendered is how the render of an event ended.
type Rendered struct {
	// Transcript is the file to put in, in so many Parts, cut for Joiner; ""
	// when the conversation goes on from nothing.
	Transcript string `json:"transcript,omitempty"`
	Parts      int    `json:"parts"`
	Joiner     string `json:"joiner"`
	// Failed says why there is none.
	Failed  string  `json:"failed,omitempty"`
	Seconds float64 `json:"seconds"`
}

// What a verdict can be.
const (
	Ready  = "ready"
	Late   = "late"
	Failed = "failed"
)

// Verdict is what the parts of an event do. The first of them to know writes it,
// and every part, that one too, does what is written.
type Verdict struct {
	Is string `json:"is"`
	// Transcript and Joiner are Rendered's, when it is ready.
	Transcript string `json:"transcript,omitempty"`
	Joiner     string `json:"joiner"`
	// Instead is the one line the first part says when it is not.
	Instead string `json:"instead,omitempty"`
	// Compactions is how many the conversation's log had recorded since the
	// event, for the parts that wrote it.
	Compactions int       `json:"compactions"`
	Part        int       `json:"part"`
	At          time.Time `json:"at"`
}

// pieces are what the parts say, one each: the transcript's, or the line in its
// place, or nothing.
func (v Verdict) pieces() ([]string, error) {
	switch {
	case v.Is != Ready:
		return []string{v.Instead}, nil
	case v.Transcript == "":
		return nil, nil
	}
	content, err := readPiece(v.Transcript)
	return parts.CutWith(content, v.Joiner), err
}

// The files of a conversation's newest event, and the lock held to record one;
// and those of one event.
func (r *run) recorded() string { return filepath.Join(r.place, r.Name+".event.json") }
func (r *run) lock() string     { return filepath.Join(r.place, r.Name+".lock") }
func (r *run) rendered(ev Event) string {
	return filepath.Join(r.place, ev.key()+".rendered.json")
}
func (r *run) ruled(ev Event) string { return filepath.Join(r.place, ev.key()+".verdict.json") }

// create is an event of this run's conversation, as things stand now. An agent's
// log is looked for where its session's agents have theirs, once for an event: one
// that starts has none yet, or none that matters.
func (r *run) create(count int) (Event, error) {
	if session := claude.SessionLog(r.Log); session != r.Log && r.hook != "SubagentStart" {
		r.Log = claude.AgentLogOf(session, r.Name)
	}
	var b [4]byte
	rand.Read(b[:])
	now := time.Now().UTC()
	ev := Event{ID: now.Format("20060102T150405Z") + "-" + hex.EncodeToString(b[:]), Conversation: r.Conversation,
		Hook: r.hook, Parts: count, Created: now, Owner: proc.Self().String()}
	info, err := os.Stat(r.Log)
	if err == nil {
		ev.Size = info.Size()
	} else if errors.Is(err, fs.ErrNotExist) {
		err = nil // an agent's log, before its first record
	}
	return ev, err
}

// event finds the event this part is of: the conversation's newest, where it is
// the parts' own, else one that they record. One that is there is always found,
// though parts.Deadline passed as it was recorded: what a late part says is the
// verdict's to settle.
func (r *run) event() error {
	for wait := new(poll); ; wait.sleep() {
		ev, compactions, ours, err := r.latest()
		switch {
		case ours:
			r.ev, r.compactions, r.Conversation = ev, compactions, ev.Conversation
			return nil
		case time.Since(r.started) > parts.Deadline:
			return fmt.Errorf("no event of %s could be read or recorded in %s: %v", r.Name, parts.Deadline, err)
		case err == nil:
			if err := r.record(); err != nil {
				return err
			}
		}
	}
}

// latest is the conversation's newest event, and whether it is the one this part
// is of. It is while the conversation has not gone on since (logs.Since), and,
// once there is a verdict, while the log holds as many compactions since as it
// did for the parts that wrote it. Claude Code writes a compaction's boundary once
// every SessionStart hook has returned, so all the parts of one compaction find
// the same count, however late one starts, and those of the next find one more.
// err is set when there is an event that can't be read now.
func (r *run) latest() (ev Event, compactions int, ours bool, err error) {
	if err := readJSON(r.recorded(), &ev); err != nil || ev.ID == "" {
		var opening *fs.PathError
		if errors.As(err, &opening) && !errors.Is(err, fs.ErrNotExist) {
			return ev, 0, false, err
		}
		return ev, 0, false, nil
	}
	if ev.Hook != r.hook {
		return ev, 0, false, nil // an agent's start, and this is its compaction
	}
	compactions, wentOn := logs.Since(ev.Log, ev.Size)
	if v, ok := r.verdictOf(ev); ok && v.Compactions != compactions {
		return ev, 0, false, nil
	}
	return ev, compactions, !wentOn, nil
}

// record records an event that nothing gave notice of, and starts the run that
// renders it. One part does, under the conversation's lock; the rest find it.
func (r *run) record() error {
	release, err := hold(r.lock())
	if release == nil {
		return err
	}
	defer release()
	if _, _, ours, err := r.latest(); ours || err != nil {
		return nil // recorded since this part looked
	}
	ev, err := r.create(r.parts)
	if err != nil {
		return err
	}
	ev.Maker = ev.Owner
	return r.begin(ev)
}

// self is how this program runs itself: its binary, and the words before
// `prepare`. A test has its own.
var self = func() (string, []string, error) {
	exe, err := os.Executable()
	return exe, []string{"restore"}, err
}

// begin starts the run that renders an event, on its own, so that it goes on when
// the parts that wait for it have given up. Until that run has taken the event
// over, it is this part's.
func (r *run) begin(ev Event) error {
	ev.Owner = proc.Self().String()
	if err := r.put(ev); err != nil {
		return err
	}
	exe, words, err := self()
	cmd := exec.Command(exe, append(words, "prepare", "--event", r.recorded())...)
	proc.Detach(cmd)
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		r.note(err)
		return r.finish(ev, Rendered{Failed: fmt.Sprintf("the run that renders it could not be started: %v", err)})
	}
	go func() {
		// It leaves how the render ended before it ends itself. One that didn't
		// was stopped, or crashed, and would again.
		if err := cmd.Wait(); !claude.Exists(r.rendered(ev)) {
			r.finish(ev, Rendered{Failed: fmt.Sprintf("the run that rendered it ended before it was done: %v", err)})
		}
	}()
	return nil
}

// finish leaves how the render of an event ended, once, for its parts to find.
func (r *run) finish(ev Event, done Rendered) error { return once(r.rendered(ev), done) }

// once puts v in the file at path as one line of JSON, unless one is there: what is
// there stands (parts.Mark).
func once(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := parts.Mark(path, string(data)); !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}

// verdictOf is an event's verdict, once it is written.
func (r *run) verdictOf(ev Event) (Verdict, bool) {
	var v Verdict
	lines, _ := parts.Marked(r.ruled(ev))
	if len(lines) == 0 || json.Unmarshal([]byte(lines[0]), &v) != nil {
		return Verdict{}, false
	}
	return v, true
}

// verdict waits for the event's verdict, which the first part that can writes:
// ready or failed, once the render has ended, or late, once parts.Deadline has
// passed since that part started. It is written once, whole, as a part's marker
// is (parts.Mark), so when two parts would say different things, one says it for
// all. A render whose run ended before it was done is begun again.
func (r *run) verdict() (Verdict, error) {
	for wait := new(poll); ; wait.sleep() {
		if v, ok := r.verdictOf(r.ev); ok {
			return v, nil
		}
		var done Rendered
		lines, _ := parts.Marked(r.rendered(r.ev))
		ended := len(lines) > 0 && json.Unmarshal([]byte(lines[0]), &done) == nil
		ev, running := r.running()
		var err error
		switch {
		case ended && done.Parts > r.parts:
			err = r.rule(Verdict{Is: Failed, Instead: r.failed(ev)},
				fmt.Errorf("%s has %d parts, and the hook %d entries", done.Transcript, done.Parts, r.parts))
		case ended && done.Failed != "":
			err = r.rule(Verdict{Is: Failed, Instead: r.failed(ev)}, nil) // the render has said why
		case ended:
			err = r.rule(Verdict{Is: Ready, Transcript: done.Transcript, Joiner: done.Joiner}, nil)
		case time.Since(r.started) > parts.Deadline && running:
			err = r.rule(Verdict{Is: Late, Instead: r.late(ev)}, nil)
		case time.Since(r.started) > parts.Deadline:
			err = r.rule(Verdict{Is: Failed, Instead: r.failed(ev)}, fmt.Errorf("nothing was rendering it after %s", parts.Deadline))
		case !running:
			err = r.again()
		}
		if err != nil {
			return Verdict{}, err
		}
	}
}

// rule writes the event's verdict, unless there is one, and then why, where that is
// for errors.log.
func (r *run) rule(v Verdict, why error) error {
	v.Compactions, v.Part, v.At = r.compactions, r.part, time.Now().UTC()
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	err = parts.Mark(r.ruled(r.ev), string(data))
	if err == nil && why != nil {
		r.note(why)
	}
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	return err
}

// running reports whether a run renders the event now, and gives the event as it
// stands, with what that run has found. While the record can't be read, one does.
func (r *run) running() (Event, bool) {
	var ev Event
	if err := readJSON(r.recorded(), &ev); err != nil || ev.ID != r.ev.ID {
		return r.ev, true
	}
	owner, ok := proc.Parse(ev.Owner)
	return ev, ok && owner.Alive()
}

// again begins the event's render again, where the run that rendered it ended
// before it was done.
func (r *run) again() error {
	release, err := hold(r.lock())
	if release == nil {
		return err
	}
	defer release()
	if ev, running := r.running(); !running && !claude.Exists(r.rendered(ev)) {
		return r.begin(ev)
	}
	return nil
}

// poll is the wait between two looks at a file: 10 ms, then longer each time, up
// to 200.
type poll time.Duration

func (p *poll) sleep() {
	*p = min(max(*p*3/2, poll(10*time.Millisecond)), poll(200*time.Millisecond))
	time.Sleep(time.Duration(*p))
}

// lockFor is the longest a lock is held: longer than any render.
const lockFor = 20 * time.Minute

// hold takes the lock at path for this process, and gives what lets it go; nil
// while a process that is running holds it. A lock spares work that would be done
// twice: what counts is always written once or whole.
func hold(path string) (release func(), err error) {
	switch err = parts.Mark(path, proc.Self().String()); {
	case err == nil:
		return func() { parts.Unmark(path) }, nil
	case !errors.Is(err, fs.ErrExist):
		return nil, err
	}
	gone := false
	if lines, _ := parts.Marked(path); len(lines) > 0 {
		holder, ok := proc.Parse(lines[0])
		gone = ok && !holder.Alive()
	}
	if info, err := os.Stat(path); gone || err == nil && time.Since(info.ModTime()) > lockFor {
		parts.Unmark(path)
	}
	return nil, nil
}

// put writes the event's record, for the run that holds the conversation's lock. It
// is written in place: a reader that finds it half written can't decode it, and
// looks again under that lock before it takes the event for none (record). Putting
// it there whole, by a rename, takes Windows a tenth of a second, while its scanner
// looks at a file just written, and a start would wait for that twice.
func (r *run) put(ev Event) error {
	data, err := json.MarshalIndent(ev, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(r.recorded(), append(data, '\n'), 0o644)
}

// readJSON reads a file, trying again for a moment while it can't be opened or is
// being written.
func readJSON(path string, v any) error {
	var err error
	for range 10 {
		var data []byte
		if data, err = os.ReadFile(path); err == nil {
			err = json.Unmarshal(data, v)
		}
		if err == nil || errors.Is(err, fs.ErrNotExist) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	return err
}
