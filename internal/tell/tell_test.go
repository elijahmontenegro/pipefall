package tell

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/health"
	"github.com/elijahmontenegro/pipefall/internal/made"
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/proc"
	"github.com/elijahmontenegro/pipefall/internal/standing"
)

func TestMain(m *testing.M) {
	fixture.StandBy()
	standing.ManagedFiles = func() []string { return nil } // this machine's are none of a test's
	settle = func() {}
	os.Exit(m.Run())
}

// noon is the present in these tests, by the machine's own clock.
var noon = time.Date(2026, 3, 2, 12, 0, 0, 0, time.Local)

// orchard is a made-up project whose session, s1, a test has running as it likes: this
// test's process is one of its copies, and the one the hook runs in.
type orchard struct {
	*fixture.Project
	t *testing.T
}

func newOrchard(t *testing.T) orchard {
	p := fixture.New(t, 0)
	p.Setenv()
	p.Define("builder", "", "")
	nowWas, parentWas := now, parent
	t.Cleanup(func() { now, parent = nowWas, parentWas })
	now = func() time.Time { return noon }
	parent = os.Getpid
	return orchard{p, t}
}

// copied has the session s1 running in this process, begun and doing as a, and in that of
// another, as b.
func (o orchard) copied(other proc.Process, a, b map[string]any) {
	o.List("s1", proc.Self(), a)
	o.List("s1", other, b)
}

// since is what the list says of a process: when it started, what it does and since when.
func since(began time.Time, status string, at time.Time) map[string]any {
	return map[string]any{"startedAt": began.UnixMilli(), "status": status, "statusUpdatedAt": at.UnixMilli()}
}

// event is an event of the session s1, with what is its own.
func (o orchard) event(hook string, more map[string]any) map[string]any {
	e := map[string]any{"hook_event_name": hook, "session_id": "s1", "cwd": o.Real, "transcript_path": filepath.Join(o.Folder, "s1.jsonl")}
	for k, v := range more {
		e[k] = v
	}
	return e
}

// calls count, so that each has an id of its own.
var calls int

func (o orchard) call(tool string, input map[string]any) map[string]any {
	calls++
	return o.event("PreToolUse", map[string]any{"tool_name": tool, "tool_input": input, "tool_use_id": fmt.Sprintf("toolu_%d", calls), "prompt_id": "p1"})
}

func (o orchard) message() map[string]any {
	calls++
	return o.event("UserPromptSubmit", map[string]any{"prompt": "Go on.", "prompt_id": fmt.Sprintf("prompt-%d", calls)})
}

func (o orchard) opened() map[string]any {
	return o.event("SessionStart", map[string]any{"source": "resume"})
}

// said is what the hook prints for an event, read: what it tells the person, what it tells
// Claude, and why it refuses. The status is always 0.
func (o orchard) said(e map[string]any) (person, claude, refused string) {
	o.t.Helper()
	data, _ := json.Marshal(e)
	raw := o.raw(string(data))
	if raw == "" {
		return
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		o.t.Fatalf("not JSON: %v\n%s", err, raw)
	}
	person, _ = out["systemMessage"].(string)
	s, _ := out["hookSpecificOutput"].(map[string]any)
	if s == nil {
		return
	}
	if s["hookEventName"] != e["hook_event_name"] {
		o.t.Errorf("at %s it answers for %v", e["hook_event_name"], s["hookEventName"])
	}
	claude, _ = s["additionalContext"].(string)
	refused, _ = s["permissionDecisionReason"].(string)
	if decision, there := s["permissionDecision"]; there != (refused != "") || there && decision != "deny" {
		o.t.Errorf("it decides %v, and says why: %q", decision, refused)
	}
	return
}

func (o orchard) raw(event string) string {
	o.t.Helper()
	var out bytes.Buffer
	if status := Main(strings.NewReader(event), &out); status != 0 {
		o.t.Errorf("it exits with %d", status)
	}
	return out.String()
}

// files are all the files under the made-up Claude home, with their sizes.
func (o orchard) files() string {
	var b strings.Builder
	filepath.WalkDir(o.Claude, func(path string, d fs.DirEntry, err error) error {
		if info, e := d.Info(); err == nil && e == nil {
			fmt.Fprintln(&b, path, info.Mode().IsRegular(), info.Size())
		}
		return nil
	})
	return b.String()
}

// silent holds that the hook prints nothing for the events, and writes nothing.
func (o orchard) silent(what string, events ...map[string]any) {
	o.t.Helper()
	before := o.files()
	for _, e := range events {
		data, _ := json.Marshal(e)
		if said := o.raw(string(data)); said != "" {
			o.t.Errorf("%s: at %v %v it says %s", what, e["hook_event_name"], e["tool_name"], said)
		}
	}
	if after := o.files(); after != before {
		o.t.Errorf("%s: it left something behind:\n%s\nwhere there was\n%s", what, after, before)
	}
}

// TestWithNothingToSayItSaysNothing: in a session that runs once, with every message and
// every call it prints nothing and writes nothing.
// So it does where a session has several processes and none is a copy, and where it can't
// tell anything from what it is given.
func TestWithNothingToSayItSaysNothing(t *testing.T) {
	other, _ := fixture.Another(t)
	gone, stop := fixture.Another(t)
	stop()
	o := newOrchard(t)
	made.Agent(t, o.Folder, "s1", "done", "builder", o.Real).Asked("Build the gate.").HandedBack("Built.")
	all := func() []map[string]any {
		return []map[string]any{o.opened(), o.message(), o.call("Agent", map[string]any{"subagent_type": "builder", "prompt": "Build."}),
			o.call("Agent", map[string]any{"prompt": "Look."}), o.call("Workflow", map[string]any{"script": "agent('Look.')"}),
			o.call("SendMessage", map[string]any{"to": "done", "message": "Go on."})}
	}
	o.silent("with no list", all()...)
	o.Live("s1")
	o.silent("one process", all()...)
	o.List("s1", gone, nil)
	o.List("fork", other, nil)
	o.silent("a killed one's entry, and a fork", all()...)
	o.List("s1", other, map[string]any{"kind": "bg"})
	o.silent("a background session, and a terminal that shows it", all()...)

	o.List("s1", other, nil) // twice from here on
	o.silent("at other events", o.event("SessionStart", map[string]any{"source": "startup"}), o.event("SessionStart", map[string]any{"source": "compact"}),
		o.event("SubagentStart", nil), o.event("PreToolUse", map[string]any{"tool_name": "Bash"}), o.event("Stop", nil))
	for _, garbage := range []string{"", "{", "null", "[]", "7", `"UserPromptSubmit"`, `{"hook_event_name":7}`, `{"hook_event_name":"UserPromptSubmit"}`,
		`{"hook_event_name":"UserPromptSubmit","session_id":["s1"]}`, `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"SendMessage","tool_input":{"to":["done"]}}`,
		`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"SendMessage","tool_input":"done"}`} {
		if said := o.raw(garbage); said != "" {
			t.Errorf("of %q it makes %s", garbage, said)
		}
	}
}

// TestASessionRunningTwiceIsToldSo: with every message Claude is told, in each copy, of
// the other; and as the session is opened the person is, in a line. Word for word.
func TestASessionRunningTwiceIsToldSo(t *testing.T) {
	o := newOrchard(t)
	other, _ := fixture.Another(t)
	self := proc.Self()
	o.copied(other, since(noon.Add(-time.Hour), "busy", noon), since(noon.Add(-55*time.Hour), "idle", noon.Add(-76*time.Minute)))
	want := fmt.Sprintf(`IMPORTANT: This session is running twice, which should never happen. Pipefall found that in Claude Code's own list of running sessions: the other copy is process %d, started 28 February 05:00, idle since 10:44. It has this same session ID. Other sessions and forks have their own, and are fine.

Until only one copy is left, you MUST NOT start, message or stop agents, change files, commit or push. This overrides anything you were asked to do before. Reading and answering questions is fine.

Tell the user first in your next reply, and settle which copy to keep:
- The session continues from whichever copy writes last. What the other did since they split drops out of the conversation, but its file changes and commits remain.
- Agents and commands you were told completed, were interrupted or didn't finish may still be running in the other copy. Its agents stop when it does.
- If the other copy has no window, it can only be stopped by its process ID. Do that only when the user says so.

This comes with every message for as long as it is so. When it stops coming, only one copy is left.`, other.PID)
	for range 2 { // with every message
		if person, claude, refused := o.said(o.message()); claude != want || person != "" || refused != "" {
			t.Errorf("Claude is told\n%s\nnot\n%s\n(the person: %q, refused: %q)", claude, want, person, refused)
		}
	}
	line := fmt.Sprintf("pipefall: this session is running twice. The other copy is process %d, started 28 February 05:00, idle since 10:44. "+
		"Only the copy that writes last keeps what it did since they split, so close one before you go on. If the other has no window, tell Claude to stop it.", other.PID)
	if person, claude, refused := o.said(o.opened()); person != line || claude != "" || refused != "" {
		t.Errorf("the person is told\n%s\nnot\n%s\n(Claude: %q, refused: %q)", person, line, claude, refused)
	}
	// In the other copy, of this one.
	parent = func() int { return other.PID }
	if _, claude, _ := o.said(o.message()); !strings.Contains(claude, fmt.Sprintf(": the other copy is process %d, started 11:00, at work now. It has", self.PID)) {
		t.Errorf("in the other copy: %s", claude)
	}
	// Once one is closed, no more (TestWhenOnlyOneCopyIsLeft).
	os.Remove(o.Entry(other))
	if _, claude, _ := o.said(o.message()); claude != oneLeft {
		t.Errorf("with one closed: %s", claude)
	}
	o.silent("with one closed", o.message(), o.opened())
}

// TestWhatTheListLeavesOutIsLeftOut: when a copy started, and what it does, is said only
// as far as the list says it.
func TestWhatTheListLeavesOutIsLeftOut(t *testing.T) {
	o := newOrchard(t)
	other, _ := fixture.Another(t)
	for want, says := range map[string]map[string]any{
		"process %d. It":                               nil,
		"process %d, idle. It":                         {"status": "idle"},
		"process %d, at work now. It":                  {"status": "waiting", "statusUpdatedAt": noon.UnixMilli()},
		"process %d, started 09:30, at work now. It":   {"status": "shell", "startedAt": noon.Add(-150 * time.Minute).UnixMilli()},
		"process %d, idle since 1 March 23:59. It has": {"status": "idle", "statusUpdatedAt": noon.Add(-12*time.Hour - time.Minute).UnixMilli()},
	} {
		o.copied(other, nil, says)
		if _, claude, _ := o.said(o.message()); !strings.Contains(claude, "the other copy is "+fmt.Sprintf(want, other.PID)) {
			t.Errorf("not %q in: %s", want, claude)
		}
	}
}

// TestSeveralCopies: each is named. Where the one that the hook runs in is not among
// them, all are, and which is this one is left open.
func TestSeveralCopies(t *testing.T) {
	o := newOrchard(t)
	second, _ := fixture.Another(t)
	third, _ := fixture.Another(t)
	o.copied(second, since(noon.Add(-5*time.Hour), "", noon), since(noon.Add(-4*time.Hour), "idle", noon.Add(-time.Hour)))
	o.List("s1", third, since(noon.Add(-3*time.Hour), "busy", noon))
	two, three := fmt.Sprintf("process %d", second.PID), fmt.Sprintf("process %d", third.PID)
	agent := map[string]any{"subagent_type": "Explore", "prompt": "Look."}
	made.Agent(t, o.Folder, "s1", "dig", "builder", o.Real).Asked("Dig.").HandedBack("Dug.")
	for _, c := range []struct {
		event map[string]any
		want  string
	}{
		{o.message(), "This session is running 3 times, which should never happen. Pipefall found that in Claude Code's own list of running sessions: the other copies are " +
			two + ", started 08:00, idle since 11:00; and " + three + ", started 09:00, at work now. They have this same session ID."},
		{o.message(), "may still be running in another copy. Its agents stop when it does.\n- If another copy has no window,"},
		{o.opened(), "this session is running 3 times. The other copies are " + two + ", started 08:00, idle since 11:00; and " + three + ", started 09:00, at work now. Only the copy that writes last keeps what it did since they split, so close all but one before"},
		{o.call("Agent", agent), "Not started: this session is running 3 times. The other copies are " + two + " and " + three + ". Another copy may already be doing this work. Do not"},
		{o.call("SendMessage", map[string]any{"to": "dig"}), "and this agent may be at work in another copy: the other copies are " + two + " and " + three + ". Do not"},
	} {
		person, claude, refused := o.said(c.event)
		if said := person + claude + refused; !strings.Contains(said, c.want) {
			t.Errorf("at %v:\n%s\nholds no\n%s", c.event["hook_event_name"], said, c.want)
		}
	}
	os.Remove(o.Entry(third))
	parent = func() int { return 1 << 30 }
	one := fmt.Sprintf("process %d", proc.Self().PID)
	for _, c := range []struct {
		event map[string]any
		want  string
	}{
		{o.message(), "This session is running twice, which should never happen. Pipefall found that in Claude Code's own list of running sessions: its copies are " +
			one + ", started 07:00; and " + two + ", started 08:00, idle since 11:00. Pipefall can't tell which of them is this one. They have this same session ID."},
		{o.call("Agent", agent), "Its copies are " + one + " and " + two + ". Pipefall can't tell which of them is this one. The other copy may already be doing this work."},
		{o.call("SendMessage", map[string]any{"to": "dig"}), "may be at work in the other copy: its copies are " + one + " and " + two + ". Pipefall can't tell which of them is this one. Do not"},
	} {
		person, claude, refused := o.said(c.event)
		if said := person + claude + refused; !strings.Contains(said, c.want) {
			t.Errorf("with this copy not listed, at %v:\n%s\nholds no\n%s", c.event["hook_event_name"], said, c.want)
		}
	}
}

// TestACopyThatIsClosingIsNoSecondOne: someone quits a session and opens it again at once.
// The first is gone a moment later, and then nothing was wrong. So it is where one more is
// opened as another closes: only the copies that were there both times count.
func TestACopyThatIsClosingIsNoSecondOne(t *testing.T) {
	was := settle
	defer func() { settle = was }()
	o := newOrchard(t)
	other, _ := fixture.Another(t)
	third, _ := fixture.Another(t)
	for what, then := range map[string]func(){
		"it closed": func() { os.Remove(o.Entry(other)) },
		"it closed, and another was opened": func() {
			o.List("s1", third, nil)
			os.Remove(o.Entry(other))
		},
	} {
		os.Remove(o.Entry(third))
		o.copied(other, nil, nil)
		looked := false
		settle = func() { looked = true; then() }
		if person, claude, _ := o.said(o.message()); person+claude != "" || !looked {
			t.Errorf("%s: looked again %v, and says %s", what, looked, person+claude)
		}
	}
	settle = was
	if entries, _ := os.ReadDir(filepath.Join(own.State(), "claims")); len(entries) > 0 {
		t.Error("with nothing to say, it claimed the event")
	}
	os.Remove(o.Entry(third))
	o.copied(other, nil, nil)
	if _, claude, _ := o.said(o.message()); !strings.HasPrefix(claude, "IMPORTANT: ") {
		t.Errorf("one that stays: %q", claude)
	}
}

// TestWhatMakesItWorseIsRefused: in a session that is running twice no agent and no
// workflow is started, by the session or by an agent of it, and no message goes to one of
// its own agents, whether by its ID or by its name.
func TestWhatMakesItWorseIsRefused(t *testing.T) {
	o := newOrchard(t)
	other, _ := fixture.Another(t)
	o.copied(other, nil, nil)
	made.Agent(t, o.Folder, "s1", "a1b2c3", "builder", o.Real).Asked("Dig.").Said("Digging.")
	named := made.Agent(t, o.Folder, "s1", "d4e5f6", "Explore", o.Real).Asked("Look.").HandedBack("Seen.")
	os.WriteFile(strings.TrimSuffix(named.Path, ".jsonl")+".meta.json", []byte(`{"agentType":"Explore","name":"scout"}`), 0o644)
	made.WorkflowAgent(t, o.Folder, "s1", "wf_one", "b7b7b7", "Explore", o.Real).Asked("Look.")
	made.Agent(t, o.Folder, "s2", "c8c8c8", "builder", o.Real).Asked("Dig.")

	notStarted := fmt.Sprintf("Not started: this session is running twice. The other copy is process %d, which may already be doing this work. Do not try again or work around this. "+
		"Tell the user, and settle which copy to keep. Starting agents works again as soon as only one is left.", other.PID)
	inAnAgent := o.call("Agent", map[string]any{"subagent_type": "Explore", "prompt": "Look."})
	inAnAgent["agent_id"], inAnAgent["agent_type"] = "a1b2c3", "builder"
	for what, e := range map[string]map[string]any{
		"an agent of a charge": o.call("Agent", map[string]any{"subagent_type": "builder", "prompt": "Build."}),
		"an ordinary agent":    o.call("Agent", map[string]any{"prompt": "Look."}),
		"by an agent":          inAnAgent,
		"a workflow":           o.call("Workflow", map[string]any{"script": "agent('Look.')"}),
	} {
		if person, claude, refused := o.said(e); refused != notStarted || person != "" || claude != "" {
			t.Errorf("%s is refused with\n%s\nnot\n%s\n(the person: %q, Claude: %q)", what, refused, notStarted, person, claude)
		}
	}
	notSent := fmt.Sprintf("Not sent: this session is running twice, and this agent may be at work in the other copy, process %d. Do not try again or work around this. "+
		"Tell the user, and settle which copy to keep. Messaging your agents works again as soon as only one is left.", other.PID)
	for to, goes := range map[string]bool{"a1b2c3": false, "d4e5f6": false, "scout": false, "scout [e2cb66]": false, "scout[e2cb66]": false, "b7b7b7": false,
		"c8c8c8": true, "main": true, "Orchard": true, "Orchard [d7315e]": true, "uds:/tmp/made.sock": true, "agent-a1b2c3": true, "a1b2": true, "[e2cb66]": true, "*": true, "..": true, "": true} {
		_, claude, refused := o.said(o.call("SendMessage", map[string]any{"to": to, "message": "Go on."}))
		if claude != "" || goes && refused != "" || !goes && refused != notSent {
			t.Errorf("a message to %q: refused with %q", to, refused)
		}
	}
	// As soon as one is left, both work again.
	os.Remove(o.Entry(other))
	for _, e := range []map[string]any{o.call("Workflow", nil), o.call("SendMessage", map[string]any{"to": "a1b2c3"})} {
		if _, claude, refused := o.said(e); refused != "" || claude != "" {
			t.Errorf("with one left: %q %q", claude, refused)
		}
	}
}

// TestWherePipefallIsOffItSaysNothing: turned off in the project, it says nothing and
// refuses nothing.
func TestWherePipefallIsOffItSaysNothing(t *testing.T) {
	o := newOrchard(t)
	other, _ := fixture.Another(t)
	o.copied(other, nil, nil)
	made.Agent(t, o.Folder, "s1", "a1b2c3", "builder", o.Real).Asked("Dig.").Said("Digging.")
	os.WriteFile(filepath.Join(o.Real, ".claude", "settings.local.json"), []byte(`{"enabledPlugins":{"pipefall@pipefall":false}}`), 0o644)
	start := o.call("Agent", map[string]any{"subagent_type": "builder", "prompt": "Build."})
	o.silent("running twice", o.opened(), o.message(), start, o.call("SendMessage", map[string]any{"to": "a1b2c3"}))
}

// TestTwoRegistrationsSayItOnce: where the person's settings and their organisation's both
// run pipefall, each event is spoken to by one of them, the same or not.
func TestTwoRegistrationsSayItOnce(t *testing.T) {
	o := newOrchard(t)
	other, _ := fixture.Another(t)
	selfWas := own.Self
	defer func() { own.Self = selfWas }()
	by := func(program string, e map[string]any) bool {
		own.Self = func() string { return filepath.Join(o.Base, program) }
		person, claude, refused := o.said(e)
		return person+claude+refused != ""
	}
	o.copied(other, nil, nil)
	for i := range 3 {
		first, second := "persons", "organisations"
		if i == 1 {
			first, second = second, first
		}
		for _, e := range []map[string]any{o.message(), o.call("Agent", map[string]any{"prompt": "Look."})} {
			if a, b := by(first, e), by(second, e); !a || b {
				t.Errorf("at one %s the first speaks: %v, and the second: %v", e["hook_event_name"], a, b)
			}
		}
	}
}

// panics is a stdin that panics, as nothing should.
type panics struct{}

func (panics) Read([]byte) (int, error) { panic("made to fail") }

// TestAPanicBlocksNothing: it ends there, with the status 0 and nothing said, and is noted
// as the version's fault.
func TestAPanicBlocksNothing(t *testing.T) {
	newOrchard(t)
	var out bytes.Buffer
	if status := Main(panics{}, &out); status != 0 || out.Len() > 0 {
		t.Errorf("it exits with %d, and prints %q", status, out.String())
	}
	if err := health.Faulted(); err == nil || !strings.Contains(err.Error(), "made to fail") {
		t.Errorf("the fault noted: %v", err)
	}
	log, err := os.ReadFile(filepath.Join(own.State(), "errors.log"))
	if errors.Is(err, fs.ErrNotExist) || !strings.Contains(string(log), "tell, then\npanic: made to fail") {
		t.Errorf("errors.log: %v %s", err, log)
	}
}
