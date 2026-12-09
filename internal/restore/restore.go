// Package restore puts a main session's own record back into its context
// after the session compacts: what a person does by hand when they render the
// session with the transcript tool and paste the document in.
//
// Two hooks do it. Before the compaction, `pipefall restore prepare`
// (PreCompact, run in the background) records the event and renders the
// session's log as it stands then. After it, `pipefall restore --part K
// --parts N` (SessionStart with source compact, one hook entry per part) waits
// for that rendering and returns its part, labelled and in order as a
// handover's parts are: the document's first piece, then as many of the
// newest as fit in about a quarter of what the session held before it
// compacted, or of 200,000 tokens (parts.Floor) if it held less.
//
// The rendering is pipefall's own, in this process, as a person renders a
// session: the log, in the default mode, into a folder. It reads the log only
// as far as it stood when the event began. An earlier restore in the log is
// one line in it, as the renderer never renders a restore, so restores never
// nest.
//
// What the compaction kept word for word is in the restore again, at the end
// of its record: Claude Code names those messages in the compaction's own
// record, which it writes only once every SessionStart hook has returned.
//
// Nothing is shown to the person. The hooks print nothing when there is
// nothing to do, never exit 2, and write what goes wrong to errors.log.
package restore

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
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
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/standing"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// Prefix starts everything a restore inserts, so that the transcript tool
// knows it and never renders it again.
const Prefix = parts.RestorePrefix

const (
	// Count is how many parts a restore has room for: one SessionStart hook
	// entry each.
	Count = 64

	// CharsPerToken and Share size a restore: about 1/Share of the tokens
	// the session held before it compacted, or of parts.Floor if it held
	// less, at CharsPerToken characters (UTF-16 units) a token (Room).
	CharsPerToken = parts.CharsPerToken
	Share         = 4

	// DefaultTokens stands for what the session held when nothing says.
	DefaultTokens = 200000

	// Keep is how long a restore's files are kept.
	Keep = 30 * 24 * time.Hour

	// workKeep is how long a copy of a log may stay: an earlier version
	// rendered a copy, and one older was left by a render that died.
	workKeep = time.Hour
)

// What a test changes.
var (
	// Deadline is how long the parts wait for the rendering. Past it, the
	// first part says in one line where the whole record will be, and the
	// others insert nothing.
	Deadline = 120 * time.Second

	// Stale is how old an event whose owner is gone may be and still count.
	Stale = 10 * time.Minute

	// Together is how close the parts of one compaction start, as Claude
	// Code starts them all at once: the window of their claim and of the
	// first part's late mark. Whether a part belongs to a compaction whose
	// restore is done is decided by the log's boundaries (look), not by it.
	Together = 30 * time.Second

	// Poll is how often a part looks for the rendering.
	Poll = 200 * time.Millisecond

	// RenderTimeout is how long the transcript tool may take.
	RenderTimeout = 20 * time.Minute

	// spawnWait is how long a part waits for a render it started to record
	// itself.
	spawnWait = 10 * time.Second

	// self is how this program runs itself: its binary, and the words before
	// a restore command.
	self = func() (string, []string, error) {
		exe, err := os.Executable()
		return exe, []string{"restore"}, err
	}
)

// Label is the line a restore's part starts with. Like a handover's, it says
// "part K of N".
func Label(part, total int) string { return parts.RestoreLabel(part, total) }

// lateLine is what the first part inserts when the rendering is not ready by
// the deadline.
func lateLine(output string) string {
	return fmt.Sprintf("%s It is still being rendered into %s: the whole record will be "+
		"the file there whose name ends in _transcript_all.md. Read it for anything from before this compaction.",
		parts.RestoreLate, output)
}

// failedLine is what the first part inserts when there is no rendering to
// wait for.
func failedLine(errorsLog, log string) string {
	return fmt.Sprintf("%s The reason is in %s. The session's log is %s.", parts.RestoreFailed, errorsLog, log)
}

// Off reports whether the restore is turned off: PIPEFALL_RESTORE=off, set in
// a settings file's env.
func Off() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("PIPEFALL_RESTORE"))) {
	case "off", "false", "no", "0":
		return true
	}
	return false
}

// run is one hook's run.
type run struct {
	detached   bool // a prepare that a part started: the part claimed the event
	stdout     io.Writer
	started    time.Time
	what       string // what errors.log calls this run
	part       int    // the part this run returns, or 0 for prepare
	session    string
	sessionLog string
	project    string // the project's folder of sessions
	place      place
	due        bool // a restore is due: the first part says when it fails
	said       bool
}

// Main runs `pipefall restore prepare` (the PreCompact hook) or `pipefall
// restore --part K --parts N` (the SessionStart hook), with the event on
// stdin, and returns the exit status: always 0.
func Main(args []string, stdin io.Reader, stdout io.Writer) int {
	r := &run{stdout: stdout, started: time.Now(), what: "restore"}
	defer func() {
		if v := recover(); v != nil {
			err := fmt.Errorf("panic: %v\n%s", v, debug.Stack())
			health.Fault(err)
			r.fail(err)
		}
	}()
	if len(args) > 0 && args[0] == "prepare" {
		r.what = "restore prepare"
		r.prepare(args[1:], stdin)
	} else {
		r.insertPart(args, stdin)
	}
	return 0
}

// input is what a hook's event says that the restore uses.
type input struct {
	Event      string `json:"hook_event_name"`
	Session    string `json:"session_id"`
	Transcript string `json:"transcript_path"`
	Trigger    string `json:"trigger"`
	Source     string `json:"source"`
	Cwd        string `json:"cwd"`
	AgentID    string `json:"agent_id"`
}

func readInput(stdin io.Reader) (input, error) {
	var in input
	data, err := io.ReadAll(stdin)
	if err != nil {
		return in, err
	}
	if err := json.Unmarshal(data, &in); err != nil {
		return in, fmt.Errorf("the event is not a JSON object of the kind expected: %v", err)
	}
	return in, nil
}

var safe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// safeName reports whether s can name a file: a session's or an event's id.
func safeName(s string) bool {
	return safe.MatchString(s) && !strings.Contains(s, "..")
}

// begin reports whether the restore runs for this event, and finds its place.
// It does not when it is turned off, for another event, for an agent, or for
// a session that is not interactive (`claude -p` and the SDK).
func (r *run) begin(in input, event string) bool {
	if Off() || in.Event != event || in.AgentID != "" {
		return false
	}
	if in.Transcript == "" || !safeName(in.Session) {
		r.fail(fmt.Errorf("the event has no usable session_id (%q) or transcript_path (%q)", in.Session, in.Transcript))
		return false
	}
	r.session = in.Session
	r.sessionLog = filepath.Clean(in.Transcript)
	if filepath.Base(filepath.Dir(r.sessionLog)) == "subagents" {
		return false
	}
	if strings.HasPrefix(claude.Entrypoint(r.sessionLog), "sdk") {
		return false
	}
	if !r.detached {
		// Every registration that fires runs this; the one that claims the
		// event does it.
		key := map[string]string{"PreCompact": "prepare-", "SessionStart": "restore-"}[event] + r.session
		project := os.Getenv("CLAUDE_PROJECT_DIR")
		if project == "" {
			project = in.Cwd
		}
		works, err := standing.Works(project, key, Together)
		if err != nil {
			r.fail(err)
			return false
		}
		if !works {
			return false
		}
	}
	r.project = filepath.Dir(r.sessionLog)
	folder, err := charge.Renderings(r.project, charge.DataRoot(""))
	if err != nil {
		r.fail(err)
		return false
	}
	r.place = place{folder: filepath.Join(folder, "restore"), session: r.session}
	if err := os.MkdirAll(r.place.folder, 0o755); err != nil {
		r.fail(err)
		return false
	}
	return true
}

// say returns the part's context to Claude Code, every character outside
// ASCII escaped, and nothing for the person to see.
func (r *run) say(context string) {
	fmt.Fprintf(r.stdout, `{"hookSpecificOutput": {"hookEventName": "SessionStart", "additionalContext": %s}}`,
		text.QuoteJSON(context))
	r.said = true
}

// fail records what went wrong and, when a restore is due, has the first part
// say in one line that it could not be made.
func (r *run) fail(err error) {
	r.note(err)
	if r.due && r.part == 1 && !r.said {
		r.say(failedLine(r.errorsLog(), r.sessionLog))
	}
}

// errorsLog is pipefall's errors.log: in the project's folder once the
// project is known, as the handover's, else in pipefall's data folder.
func (r *run) errorsLog() string {
	if r.project != "" {
		if folder, err := charge.Renderings(r.project, charge.DataRoot("")); err == nil {
			return filepath.Join(folder, "errors.log")
		}
	}
	root := charge.DataRoot("")
	os.MkdirAll(root, 0o755)
	return filepath.Join(root, "errors.log")
}

// note appends an entry to errors.log, headed by the session's id.
func (r *run) note(err error) {
	what := r.what
	if r.part > 0 {
		what = fmt.Sprintf("restore part %d", r.part)
	}
	session := r.session
	if session == "" {
		session = "-"
	}
	f, openErr := os.OpenFile(r.errorsLog(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if openErr != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s, %s\n%v\n\n", session, what, time.Now().UTC().Format(time.RFC3339), err)
}

// newID names an event: when it was made, and four random bytes.
func newID() string {
	var b [4]byte
	rand.Read(b[:])
	return time.Now().UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b[:])
}
