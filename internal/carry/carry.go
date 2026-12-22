// Package carry is pipefall's one pipeline: when a context is being filled, it
// puts in the work that context goes on from, as a transcript.
//
//	event -> conversation -> lineage -> transcript -> parts -> deliver -> check
//
// A context is filled at two moments: when an agent of a charge starts, and when
// a session or an agent, of any kind, has compacted. Only the first arrow knows
// which it is (read): it takes a hook's event and names the conversation, an agent
// or a session, whose context is being filled. From there both go one way:
//
//   - The lineage is the work the conversation goes on from: what its charge's
//     other agents have finished, if it carries a charge, and then its own
//     (Event.lineage).
//   - The event is recorded once, and a run of its own renders the lineage's
//     transcript (prepare), so that a slow render outlives the hooks that wait
//     for it. A compaction gives notice, through the PreCompact hook, and the
//     render begins with it. Where nothing gave notice, as when an agent starts,
//     the first of the event's parts records it and starts that run.
//   - The parts, one hook entry each, wait for it. The first to know how it went
//     writes the event's verdict, ready, late or failed, once, and every part
//     does what is written (verdict).
//   - The parts are the transcript and nothing else, and go in in order (package
//     parts): joined as Claude Code joins them, they are the transcript file byte
//     for byte. With no transcript to put in, the first part says so in one line,
//     so that no one relies on a context that isn't there.
//
// A later transcript knows what went in by the hook that put it in (logs.Hooks),
// and has one line for it, so transcripts never nest. The next session's upkeep
// reads Claude Code's record of what went in, and tells the person of any part
// missing (package missing); `pipefall check` says the same. Nothing about it
// goes to the agent or the session.
//
// Nothing here fails as a program: whatever goes wrong goes to errors.log, and
// the hook exits 0. A hook with nothing to do prints nothing.
package carry

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/health"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/missing"
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/printed"
	"github.com/elijahmontenegro/pipefall/internal/standing"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// The steps a test replaces: the search for a charge's agents, the wait for the
// parts before, and a part's own reading of the transcript.
var (
	lineageOf = charge.LineageOf
	follow    = parts.Follow
	readPiece = ReadPlaced
)

// Conversation is one log that a context is filled for: an agent's, or a
// session's.
type Conversation struct {
	// Name is the agent's id, as Claude Code gives it to its hooks, or the
	// session's.
	Name string `json:"conversation"`
	// Log is its own log, and Folder the project's folder of sessions.
	Log    string `json:"log"`
	Folder string `json:"folder"`
	// Charge is the charge it carries, for an agent of one.
	Charge string `json:"charge,omitempty"`
}

// run is one run of a hook: a part of an event, or the run that renders it.
type run struct {
	stdout  io.Writer
	started time.Time
	part    int // the part this run puts in, or 0 for the run that renders
	parts   int // the hook's entries
	Conversation
	hook        string // the hook whose parts put the transcript in
	place       string // where the project's files are kept (own.Place), once this run acts on the event
	ev          Event
	compactions int  // how many the conversation's log recorded since the event
	due         bool // something is due: the first part says so when it fails
}

// Main runs one part of a hook, `pipefall handover --part K --parts N` or
// `pipefall restore --part K --parts N`, or renders an event's transcript,
// `pipefall restore prepare`, or says what is asked of a compaction's summary,
// `pipefall restore ask`, with the hook's event on stdin. It returns the exit status:
// always 0.
func Main(args []string, stdin io.Reader, stdout io.Writer) int {
	r := &run{stdout: stdout, started: time.Now()}
	defer func() {
		if v := recover(); v != nil {
			err := fmt.Errorf("panic: %v\n%s", v, debug.Stack())
			health.Fault(err)
			r.fail(err)
		}
	}()
	switch {
	case len(args) > 0 && args[0] == "prepare":
		r.prepare(args[1:], stdin)
	case len(args) == 1 && args[0] == "ask":
		r.ask(stdin)
	default:
		r.insert(args, stdin)
	}
	return 0
}

// insert is one part of the hook: it finds the event it is of, takes its place
// among the event's parts, does what the verdict says, and puts its piece in
// after the part before it.
func (r *run) insert(args []string, stdin io.Reader) {
	if err := r.flags(args); err != nil {
		r.fail(err)
		return
	}
	if !r.read(stdin) {
		return
	}
	if err := r.event(); err != nil {
		r.fail(err)
		return
	}
	key := r.ev.key()
	switch err := parts.Enter(r.place, key, r.part); {
	case errors.Is(err, parts.ErrWentIn):
		return
	case errors.Is(err, parts.ErrShutOut):
		r.note(err) // the part after this one has said that it is missing
		return
	case err != nil:
		r.fail(err)
		return
	}
	v, err := r.verdict()
	if err != nil {
		r.fail(err)
		return
	}
	if v.Is == Ready && v.Transcript != "" {
		// The next session's upkeep checks Claude Code's record of what went in.
		if err := missing.Note(missing.Noted{Kind: r.kind(), Name: r.Name, Key: key, Log: r.Log, Folder: r.Folder,
			Offset: r.ev.Size, Transcript: v.Transcript, Joiner: &v.Joiner}); err != nil {
			r.note(err)
		}
	}
	pieces, err := v.pieces()
	if err != nil {
		r.fail(err)
		return
	}
	if r.part > len(pieces) {
		parts.Leave(r.place, key, r.part)
		return
	}
	if gone := follow(r.place, key, r.part); len(gone) > 0 {
		r.note(fmt.Errorf("parts before this one are missing: %v", gone))
	}
	if r.part == len(pieces) {
		parts.Finish(r.place, key, r.part)
	}
	parts.Said(r.place, key, r.part)
	r.say(pieces[r.part-1])
}

// flags reads --part K --parts N.
func (r *run) flags(args []string) error {
	set := flag.NewFlagSet("part", flag.ContinueOnError)
	set.SetOutput(io.Discard)
	set.IntVar(&r.part, "part", 0, "")
	set.IntVar(&r.parts, "parts", 0, "")
	if err := set.Parse(args); err != nil {
		return fmt.Errorf("%q: %w", args, err)
	}
	if set.NArg() > 0 || r.parts < 1 || r.part < 1 || r.part > r.parts {
		return fmt.Errorf("%q: needs prepare, ask, or --part K --parts N with K from 1 to N", args)
	}
	return nil
}

// input is what a hook's event says that pipefall uses.
type input struct {
	Hook       string `json:"hook_event_name"`
	Source     string `json:"source"`
	Session    string `json:"session_id"`
	Agent      string `json:"agent_id"`
	AgentType  string `json:"agent_type"`
	Transcript string `json:"transcript_path"`
	Cwd        string `json:"cwd"`
}

// Together is how close the parts of one compaction start, as Claude Code starts
// them all at once. A registration's claim to it stands that long
// (standing.Works), and the session's next compaction can be claimed after.
// Which compaction a part is of never rests on it (latest). Tests shorten it.
var Together = 30 * time.Second

// read reads a hook's event and names the conversation whose context is being
// filled; ok is false when there is nothing for this run to do. Only here does it
// matter which hook fired:
//
//   - SubagentStart: an agent starts. Its context is filled when it is an agent
//     of a charge, and new: a message to one that has replied resumes it, whole.
//   - PreCompact: a session, or an agent, is about to compact, and its transcript
//     can be begun.
//   - SessionStart with the source compact: it has compacted.
//
// Where the event names an agent, the conversation is the agent's, whichever hook
// it is from, and its type says the charge it carries. transcript_path is then its
// session's log, not its own. A session started as an agent of a type (--agent) has
// a type and no agent, and is a session like any other.
func (r *run) read(stdin io.Reader) (ok bool) {
	var in input
	data, err := io.ReadAll(stdin)
	if err == nil {
		err = json.Unmarshal(data, &in)
	}
	if err != nil {
		r.fail(fmt.Errorf("the event is not a JSON object of the kind expected: %v", err))
		return false
	}
	project := os.Getenv("CLAUDE_PROJECT_DIR")
	if project == "" {
		project = in.Cwd
	}
	if project == "" {
		project, _ = os.Getwd()
	}
	session := claude.SessionLog(in.Transcript)
	r.Conversation = Conversation{Name: in.Session, Log: session, Folder: filepath.Dir(session)}
	if in.Agent == "" && claude.IsAgent(in.Transcript) {
		in.Agent = strings.TrimPrefix(claude.Stem(in.Transcript), "agent-")
	}
	if in.Agent != "" {
		r.Name, r.Log = in.Agent, claude.NewAgentLog(session, in.Agent)
		if charge.Find(in.AgentType, project) != nil {
			r.Charge = in.AgentType
		}
	}

	var claim string // who does the event, among the registrations that fire
	var window time.Duration
	switch {
	case in.Hook == "SubagentStart":
		if r.Charge == "" {
			return false
		}
		r.hook, r.due = in.Hook, true
		claim, window = "agent-"+r.Name, 24*time.Hour
	case in.Hook == "PreCompact" || in.Hook == "SessionStart" && in.Source == "compact":
		if Off() {
			return false
		}
		r.hook = "SessionStart"
		claim, window = "restore-"+r.Name, Together
		if in.Hook == "PreCompact" {
			claim = "prepare-" + r.Name
		}
	default:
		return false
	}
	if in.Transcript == "" || !safeName(r.Name) {
		r.fail(fmt.Errorf("the event has no usable id (%q) or transcript_path (%q)", r.Name, in.Transcript))
		return false
	}
	if r.hook == "SubagentStart" {
		// Only an agent that a session started itself is ever resumed, never one of a
		// workflow's, so its log is the only one to look at.
		resumed, err := claude.HasReplied(r.Log)
		if err != nil {
			r.fail(err)
		}
		if resumed || err != nil {
			return false
		}
	}
	// Every registration that fires runs this; the one that claims the event does
	// it, and speaks for it.
	works, err := standing.Works(project, claim, window)
	if err != nil {
		r.fail(err)
		return false
	}
	if r.due = works; !works {
		return false
	}
	r.place = own.Place("", r.Folder)
	if err := os.MkdirAll(r.place, 0o755); err != nil {
		r.fail(err)
		return false
	}
	return true
}

// Off reports whether restores are turned off: PIPEFALL_RESTORE=off, set in a
// settings file's env.
func Off() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("PIPEFALL_RESTORE"))) {
	case "off", "false", "no", "0":
		return true
	}
	return false
}

var safe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// safeName reports whether s can name a file: a conversation's id.
func safeName(s string) bool {
	return safe.MatchString(s) && !strings.Contains(s, "..")
}

// kind is what pipefall's records call what the hook puts in.
func (r *run) kind() string {
	if r.hook == "SubagentStart" {
		return logs.HandoverKind
	}
	return logs.RestoreKind
}

// say returns the part's context to Claude Code as JSON, every character outside
// printable ASCII escaped, with nothing for the person to see, and notes it in
// pipefall's record of what it printed into the conversation (package printed).
func (r *run) say(context string) {
	fmt.Fprintf(r.stdout, `{"hookSpecificOutput": {"hookEventName": "%s", "additionalContext": %s}}`, r.hook, text.QuoteJSON(context))
	r.due = false
	if err := printed.Note(r.Name, printed.Print{Kind: r.kind(), Event: r.hook, Part: r.part, Parts: r.parts}, context); err != nil {
		r.note(err)
	}
}

// fail records what went wrong. The run that renders leaves it as the render's
// end, for the parts to find. The first part, where something is due, says in one
// line that it isn't there. Any other ends without its piece, and the part after
// it goes on without it.
func (r *run) fail(err error) {
	r.note(err)
	switch {
	case r.part == 0 && r.ev.ID != "":
		r.finish(r.ev, Rendered{Failed: err.Error()})
	case r.part == 1 && r.due:
		r.say(r.failed(r.ev))
	}
}

// late is the line the first part says when the transcript is not ready.
func (r *run) late(ev Event) string {
	where := ev.Transcript
	if where == "" {
		where = r.place
	}
	return fmt.Sprintf("%s It is still being written, to %s: read it there before you go on, once it has appeared.", parts.Late, where)
}

// failed is the line the first part says when there will be no transcript.
func (r *run) failed(ev Event) string {
	line := fmt.Sprintf("%s The reason is in %s.", parts.Failed, r.errorsLog())
	if ev.Lineage != nil && len(ev.Lineage.Ended) > 0 {
		line += fmt.Sprintf(" The newest log of that work is %s.", ev.Lineage.Ended[len(ev.Lineage.Ended)-1].Path)
	}
	return line + " Say so before you go on without it."
}

// errorsLog is pipefall's errors.log: in the project's place once the project is
// known, else in the state folder.
func (r *run) errorsLog() string {
	folder := own.State()
	if r.Folder != "" && r.Folder != "." {
		folder = own.Place("", r.Folder)
	}
	return filepath.Join(folder, "errors.log")
}

// note appends an entry to errors.log, headed by the conversation and the part,
// or the render, that it is of.
func (r *run) note(err error) {
	name, what := r.Name, "render"
	if name == "" {
		name = "-"
	}
	if r.part > 0 {
		what = fmt.Sprintf("part %d", r.part)
	}
	path := r.errorsLog()
	os.MkdirAll(filepath.Dir(path), 0o755)
	f, openErr := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if openErr != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s, %s\n%v\n\n", name, what, time.Now().UTC().Format(time.RFC3339), err)
}
