// Package tell is the hook that tells whoever is about to act what they need to know, at
// the moment they act (`pipefall tell`). It runs as a session is opened again, with every
// message, and before Claude starts an agent or messages one. There are two things it can
// have to say.
//
// A session is running twice. A session's processes each go on from the one log as if they
// were alone: what one writes drops the other's out of the conversation, and an agent at
// work in one is finished, or was never there, to the other. That is never right
// (claude.Copies), so Claude is told with every message, in each of them, what it must not
// do until one is left, and is refused the two things that make it worst: to start an
// agent, and to message one of the session's own. The person is told as it is opened.
//
// Another agent of a charge is at work, when Claude starts one. That is as it should be: a
// charge is shared, and its agents can work side by side, whichever sessions start them.
// So nothing is refused, and Claude is told who is on what, to see whether the two tasks
// are one.
//
// Nearly always there is nothing to say. Then it prints nothing and leaves nothing behind,
// and it looks at no more than Claude Code's list of running sessions. And it can't get in
// the way by failing: a hook that exits with the status 2 has Claude Code block the call,
// or take the person's message away, and that is what Go exits with where a program
// panics. So what it refuses it says in words, every panic ends here, and where it can't
// tell, it says nothing.
//
// Once Claude has been told that the session is running twice, it is also told when that is
// over (over). The warnings stay in its conversation, and a model can go on holding to them.
package tell

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/health"
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/standing"
	"github.com/elijahmontenegro/pipefall/internal/text"
	"github.com/elijahmontenegro/pipefall/internal/transcript"
)

// event is what a hook's event says that this hook uses.
type event struct {
	Hook       string `json:"hook_event_name"`
	Source     string `json:"source"`
	Session    string `json:"session_id"`
	Agent      string `json:"agent_id"`
	Transcript string `json:"transcript_path"`
	Cwd        string `json:"cwd"`
	Prompt     string `json:"prompt_id"`
	Call       string `json:"tool_use_id"`
	Tool       string `json:"tool_name"`
	Input      struct {
		AgentType string `json:"subagent_type"`
		To        string `json:"to"`
	} `json:"tool_input"`
}

// What a test replaces: the process that runs this hook, which is Claude Code's own, as
// pipefall's entries are run with no shell between; and the wait before a second look at
// the copies of a session. Someone can quit a session and open it again at once, and for
// a moment the copy that is closing can still be listed.
var (
	parent = os.Getppid
	settle = func() { time.Sleep(1500 * time.Millisecond) }
)

// Main runs the hook, with its event on stdin. It returns the exit status: always 0.
func Main(stdin io.Reader, stdout io.Writer) int {
	defer func() {
		if v := recover(); v != nil {
			err := fmt.Errorf("panic: %v\n%s", v, debug.Stack())
			health.Fault(err)
			own.Note("tell", err)
		}
	}()
	var e event
	if data, _ := io.ReadAll(stdin); claude.Decode(data, &e) {
		io.WriteString(stdout, e.answer())
	}
	return 0
}

// answer is what the hook says to Claude Code at an event, or "".
func (e event) answer() string {
	switch {
	case e.Hook == "SessionStart" && e.Source == "resume":
		if c, ok := e.copies(); ok {
			return `{"systemMessage": ` + text.QuoteJSON(c.toPerson()) + `}`
		}
	case e.Hook == "UserPromptSubmit":
		if c, ok := e.copies(); ok {
			return e.context(c.toClaude())
		}
		if e.over() {
			return e.context(oneLeft)
		}
	case e.Hook == "PreToolUse" && (e.Tool == "Agent" || e.Tool == "Workflow"):
		if c, ok := e.copies(); ok {
			return refusal(c.notStarted())
		}
		if words := e.others(); words != "" {
			return e.context(words)
		}
	case e.Hook == "PreToolUse" && e.Tool == "SendMessage":
		if len(claude.Copies(e.Session)) > 0 && e.toItsOwn() {
			if c, ok := e.copies(); ok {
				return refusal(c.notSent())
			}
		}
	}
	return ""
}

// context is the output that tells Claude something at the event. Where that is a call it
// is about to make, it says nothing of whether the call may go on: to allow it would skip
// the person's own permission.
func (e event) context(words string) string {
	return fmt.Sprintf(`{"hookSpecificOutput": {"hookEventName": "%s", "additionalContext": %s}}`, e.Hook, text.QuoteJSON(words))
}

// refusal is the output that has a call not made, and tells Claude why.
func refusal(why string) string {
	return fmt.Sprintf(`{"hookSpecificOutput": {"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": %s}}`, text.QuoteJSON(why))
}

// copies are the copies of the event's session, where it runs more than once, still does a
// moment later, and this program is the one to say so. Where it is Claude that hears of
// it, with a message or as a call is refused, that leaves a mark (over).
func (e event) copies() (copies, bool) {
	seen := claude.Copies(e.Session)
	if len(seen) == 0 || e.off() {
		return copies{}, false
	}
	settle()
	still := slices.DeleteFunc(claude.Copies(e.Session), func(p claude.Process) bool {
		return !slices.ContainsFunc(seen, func(q claude.Process) bool { return p.PID == q.PID && p.Began.Equal(q.Began) })
	})
	if len(still) < 2 || !e.mine() {
		return copies{}, false
	}
	c := copies{all: len(still), others: still}
	if self := parent(); slices.ContainsFunc(still, func(p claude.Process) bool { return p.PID == self }) {
		c.others = slices.DeleteFunc(still, func(p claude.Process) bool { return p.PID == self })
	}
	if e.Hook != "SessionStart" && e.Transcript != "" {
		mark := e.mark()
		err := os.MkdirAll(filepath.Dir(mark), 0o755)
		if err == nil {
			err = os.WriteFile(mark, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644)
		}
		if err != nil {
			own.Note("tell", err)
		}
	}
	return c, true
}

// mark is the file that says that Claude has heard of the session running twice. It lies in
// the project's place, and goes after a month with the rest there (carry.Prune): someone
// can come back to a session after days.
func (e event) mark() string {
	log := claude.SessionLog(e.Transcript)
	return filepath.Join(own.Place("", filepath.Dir(log)), claude.Stem(log)+".twice")
}

// over reports whether the session was running twice, as Claude has heard, and is running
// once now: to the first that asks, and to no other, since taking the mark away is the
// answer. In a session that never ran twice it only finds no mark. It must be running once
// for sure: no copies are known either where one was sent to the background.
func (e event) over() bool {
	mark := e.mark()
	return claude.Exists(mark) && len(claude.Running(e.Session)) == 1 && !e.off() && os.Remove(mark) == nil
}

func (e event) project() string { return claude.HookProject(e.Cwd) }

// off reports whether pipefall is turned off in the project. It is asked only once there
// may be something to say, and before anything that takes time.
func (e event) off() bool { return standing.Read(e.project()).Off() != "" }

// mine reports whether this program is the one that speaks at the event: a person's
// settings and their organisation's can each have it run, and it is said once. Where that
// can't be settled, better twice than not at all.
func (e event) mine() bool {
	key := e.Session + "-" + e.Hook
	for _, id := range []string{e.Prompt, e.Call} {
		if id != "" {
			key = id
		}
	}
	first, err := standing.Claim("tell-"+key, 30*time.Second)
	if err != nil {
		own.Note("tell", err)
		return true
	}
	return first
}

// toItsOwn reports whether a message is certainly for one of the session's own agents: by
// its ID, whose log lies with the session's, or by the name that Claude gave it, which
// Claude Code lists with a short identifier behind it: "scout [e2cb66]". To any other it
// may go: to a session, an address, or whatever Claude Code makes of it.
func (e event) toItsOwn() bool {
	to, _, _ := strings.Cut(e.Input.To, "[")
	to = strings.TrimSpace(to)
	return to != "" && slices.ContainsFunc(claude.AgentLogsOf(e.Transcript), func(log string) bool {
		return claude.Stem(log) == "agent-"+to || claude.AgentName(log) == to
	})
}

// others is what whoever starts an agent of a charge is told of the others at work, or "".
// The agent that starts one itself is none of them.
func (e event) others() string {
	kind := e.Input.AgentType
	if kind == "" || charge.Find(kind, e.project()) == nil || e.off() {
		return ""
	}
	running := charge.LineageOf(claude.ProjectFolder(e.Transcript), kind, e.Agent, time.Time{}).Running
	if len(running) == 0 || !e.mine() {
		return ""
	}
	var list []other
	for _, a := range running {
		at, err := transcript.OnATask(a)
		if err != nil {
			own.Note("tell", err)
			continue
		}
		list = append(list, other{at, a.Session() == e.Session})
	}
	return atWork(kind, list)
}
