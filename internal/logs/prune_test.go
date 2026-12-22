package logs

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/ordered"
)

func rec(role, said, uuid, parent, ts string) string {
	p := "null"
	if parent != "" {
		p = quote(parent)
	}
	return `{"type":"` + role + `","uuid":"` + uuid + `","parentUuid":` + p + `,"timestamp":"` + ts + `","cwd":"/repo","message":{"role":"` + role + `","content":[{"type":"text","text":` + quote(said) + `}]}}`
}

func attachment(uuid, parent, ts string) string {
	return `{"type":"attachment","uuid":"` + uuid + `","parentUuid":"` + parent + `","timestamp":"` + ts + `"}`
}

func dropped(t *testing.T, export bool, skip func(ordered.Value) bool, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s.jsonl")
	(&world{t: t}).log(path, 0, lines...)
	var got map[string]bool
	if export {
		var g Regenerations
		Each(path, func(r Record) error { g.Add(r.Value); return nil })
		got = g.Dropped()
	} else {
		g := Rewinds{Skip: skip}
		Each(path, func(r Record) error { g.Add(r.Value); return nil })
		got = g.Dropped()
	}
	var ids []string
	for u := range got {
		ids = append(ids, u)
	}
	slices.Sort(ids)
	return strings.Join(ids, " ")
}

func TestAPromptNothingEverAnsweredIsARewind(t *testing.T) {
	got := dropped(t, false, nil,
		rec("user", "first", "u1", "", "2026-01-01T00:00:01Z"),
		rec("assistant", "reply one", "a1", "u1", "2026-01-01T00:00:02Z"),
		rec("user", "stop the loop", "gone", "a1", "2026-01-01T00:00:03Z"),
		attachment("att", "gone", "2026-01-01T00:00:04Z"),
		rec("user", "carry on instead", "u2", "a1", "2026-01-01T00:00:05Z"),
		rec("assistant", "reply two", "a2", "u2", "2026-01-01T00:00:06Z"))
	if got != "gone" {
		t.Errorf("dropped %q, want the rewound prompt alone", got)
	}
}

func TestAPromptAnsweredThroughAnAttachmentIsNoRewind(t *testing.T) {
	got := dropped(t, false, nil,
		rec("user", "okay so like what now", "u1", "", "2026-01-01T00:00:01Z"),
		attachment("att", "u1", "2026-01-01T00:00:02Z"),
		rec("assistant", "here is what", "a1", "att", "2026-01-01T00:00:03Z"),
		rec("user", "thanks", "u2", "a1", "2026-01-01T00:00:04Z"))
	if got != "" {
		t.Errorf("dropped %q", got)
	}
}

// The user sends, then sends again: the first branch is abandoned, with
// everything under it, and the newest is the one followed.
func TestTheOlderOfTwoUserSiblingsGoesWithItsBranch(t *testing.T) {
	got := dropped(t, false, nil,
		rec("user", "start", "u1", "", "2026-01-01T00:00:01Z"),
		rec("user", "a note", "dead", "u1", "2026-01-01T00:00:02Z"),
		rec("assistant", "on the dead branch", "d1", "dead", "2026-01-01T00:00:03Z"),
		rec("user", "a note again", "live", "u1", "2026-01-01T00:00:04Z"),
		rec("assistant", "go on", "a1", "live", "2026-01-01T00:00:05Z"))
	if got != "d1 dead" {
		t.Errorf("dropped %q", got)
	}
	// Written in the same second, the later in the file is the newer.
	got = dropped(t, false, nil,
		rec("user", "start", "u1", "", "2026-01-01T00:00:01Z"),
		rec("user", "one", "x1", "u1", "2026-01-01T00:00:02Z"),
		rec("assistant", "r1", "r1", "x1", "2026-01-01T00:00:03Z"),
		rec("user", "two", "x2", "u1", "2026-01-01T00:00:02Z"),
		rec("assistant", "r2", "r2", "x2", "2026-01-01T00:00:03Z"))
	if got != "r1 x1" {
		t.Errorf("a tie in time: dropped %q", got)
	}
}

// A tool call and its result sharing a parent are no fork.
func TestSiblingsThatAreNotAllUsersAreNoFork(t *testing.T) {
	got := dropped(t, false, nil,
		rec("user", "start", "u1", "", "2026-01-01T00:00:01Z"),
		rec("assistant", "calling", "a1", "u1", "2026-01-01T00:00:02Z"),
		rec("user", "a result", "r1", "u1", "2026-01-01T00:00:03Z"),
		rec("assistant", "done", "a2", "r1", "2026-01-01T00:00:04Z"))
	if got != "" {
		t.Errorf("dropped %q", got)
	}
}

func TestWhatIsNoRewindByTheSecondRule(t *testing.T) {
	// Each unanswered message under its own root, so that none has a sibling.
	under := func(uuid, line string) []string {
		return []string{rec("assistant", "reply", "p-"+uuid, "", "2026-01-01T00:00:02Z"), line}
	}
	lines := [][]string{
		under("tr", `{"type":"user","uuid":"tr","parentUuid":"p-tr","timestamp":"2026-01-01T00:00:03Z","message":{"role":"user","content":[{"type":"tool_result","content":"out"}]}}`),
		under("meta", `{"type":"user","uuid":"meta","parentUuid":"p-meta","isMeta":true,"timestamp":"2026-01-01T00:00:03Z","message":{"role":"user","content":"Caveat"}}`),
		under("blank", rec("user", "  ", "blank", "p-blank", "2026-01-01T00:00:03Z")),
		under("cmd", rec("user", "<command-name>/clear</command-name>", "cmd", "p-cmd", "2026-01-01T00:00:03Z")),
		under("said", rec("user", "said and rewound", "said", "p-said", "2026-01-01T00:00:03Z")),
		under("last", rec("user", "the last, in flight", "last", "p-last", "2026-01-01T00:00:09Z")),
	}
	var all []string
	for _, l := range lines {
		all = append(all, l...)
	}
	if got := dropped(t, false, nil, all...); got != "said" {
		t.Errorf("dropped %q, want only the message with words", got)
	}
	never := func(ordered.Value) bool { return false }
	if got := dropped(t, false, never, all...); got != "cmd said" {
		t.Errorf("with no rule for what is skipped, dropped %q", got)
	}
}

// An export is one chain: what is off the path from its last message back to
// its first is a regenerated answer, and goes with everything under it.
func TestAnExportsRegeneratedAnswersGo(t *testing.T) {
	msg := func(uuid, parent, sender string) string {
		p := "null"
		if parent != "" {
			p = quote(parent)
		}
		return `{"uuid":"` + uuid + `","parent_message_uuid":` + p + `,"sender":"` + sender + `","created_at":"2026-01-01T00:00:00Z","content":[]}`
	}
	got := dropped(t, true, nil,
		msg("q1", "", "human"),
		msg("old", "q1", "assistant"),
		msg("q2", "old", "human"),
		msg("new", "q1", "assistant"),
		msg("q3", "new", "human"),
		msg("a3", "q3", "assistant"))
	if got != "old q2" {
		t.Errorf("dropped %q", got)
	}
}

func TestATimestampWithAnOffsetOrWithoutIsAMoment(t *testing.T) {
	want := time.Date(2026, 1, 12, 0, 0, 0, 0, time.UTC)
	for _, s := range []string{
		"2026-01-12T00:00:00Z", "2026-01-12T00:00:00.000Z", "2026-01-12T00:00:00", "2026-01-12T00:00:00.000000",
		"2026-01-12T01:00:00+01:00", "2026-01-12 00:00:00", "2026-01-11T19:00:00-0500", "2026-01-12T00:00",
	} {
		got, ok := Time(s)
		if !ok || !got.Equal(want) {
			t.Errorf("Time(%q) = %v %v", s, got, ok)
		}
	}
	// One form subtracts from the other.
	a, _ := Time("2026-01-01T00:00:00Z")
	b, _ := Time("2026-01-12T00:00:00")
	if b.Sub(a) != 11*24*time.Hour {
		t.Errorf("mixed forms subtract to %v", b.Sub(a))
	}
	if _, ok := Time("yesterday"); ok {
		t.Error("read a time from words")
	}
}

func TestScanSaysWhatALogSaysOfItself(t *testing.T) {
	w := newWorld(t)
	summary := "This session is being continued from a previous conversation that ran out of context."
	path := w.log(filepath.Join(w.root, "s.jsonl"), 0,
		`{"type":"summary"}`,
		`{"type":"ai-title","aiTitle":"first title"}`,
		rec("user", "<command-name>x</command-name>", "u0", "", "2026-01-01T00:00:00Z"),
		`{"type":"user","uuid":"u1","cwd":"/repo","gitBranch":"main","timestamp":"2026-01-01T00:00:01Z","message":{"role":"user","content":[{"type":"text","text":"  build\n the   thing "}]}}`,
		`not json`,
		rec("assistant", "ok", "a1", "u1", "2026-01-01T00:00:02Z"),
		rec("user", summary, "s1", "a1", "2026-01-01T00:00:03Z"),
		`{"type":"ai-title","aiTitle":"second title"}`,
		`{"cwd":"/other","gitBranch":"dev","timestamp":"2026-01-02T00:00:00Z","compactionSummary":"x"}`)
	s := Scan(path, true)
	if s.Title != "second title" || s.Cwd != "/repo" || s.Branch != "main" || s.Prompt != "build the thing" ||
		s.Started != "2026-01-01T00:00:00Z" || s.Ended != "2026-01-02T00:00:00Z" || s.Turns != 4 || s.Compactions != 2 {
		t.Errorf("deep: %+v", s)
	}
	// Shallow, it stops once it has a title and a folder.
	s = Scan(path, false)
	if s.Title != "first title" || s.Cwd != "/repo" || s.Turns != 1 || s.Prompt != "" || s.Ended != "2026-01-01T00:00:00Z" {
		t.Errorf("shallow: %+v", s)
	}
	// A log can open with a summary, of what is in another. No one said that.
	path = w.log(filepath.Join(w.root, "f.jsonl"), 0,
		rec("user", summary, "s1", "", "2026-01-01T00:00:00Z"),
		rec("user", "and the gate", "u1", "s1", "2026-01-01T00:00:01Z"))
	if s := Scan(path, true); s.Prompt != "and the gate" || s.Compactions != 1 {
		t.Errorf("a summary for a prompt: %+v", s)
	}
	// A last-prompt record names the prompt.
	path = w.log(filepath.Join(w.root, "p.jsonl"), 0,
		rec("user", "typed", "u1", "", "2026-01-01T00:00:01Z"),
		`{"type":"last-prompt","lastPrompt":"the newest"}`)
	if s := Scan(path, true); s.Prompt != "the newest" {
		t.Errorf("prompt: %q", s.Prompt)
	}
}

// TestAnAgentsLogStartsWithItsFirstStep: what the person had told the session
// that started an agent, copied into the agent's log before its first step, was
// said before the agent was there. A message queued for a session at work was
// not.
func TestAnAgentsLogStartsWithItsFirstStep(t *testing.T) {
	w := newWorld(t)
	queued := func(said, ts string) string {
		return `{"type":"attachment","timestamp":"` + ts + `","cwd":"/repo","attachment":{"type":"queued_command","prompt":` + quote(said) + `}}`
	}
	for name, c := range map[string]struct {
		records []string
		began   string
	}{
		"copies before the first step": {[]string{queued("plan it", "2026-01-01T08:00:00Z"), queued("go", "2026-01-01T09:00:00Z"),
			rec("user", "Build it.", "u1", "", "2026-01-02T10:00:00Z"), rec("assistant", "Built.", "a1", "u1", "2026-01-02T11:00:00Z")}, "2026-01-02T10:00:00Z"},
		"a message queued at work": {[]string{`{"type":"mode"}`, rec("user", "Build it.", "u1", "", "2026-01-02T10:00:00Z"),
			queued("and the gate", "2026-01-02T10:30:00Z"), rec("assistant", "Built.", "a1", "u1", "2026-01-02T11:00:00Z")}, "2026-01-02T10:00:00Z"},
		"hooks before the first prompt": {[]string{`{"type":"attachment","timestamp":"2026-01-02T09:59:00Z","attachment":{"type":"hook_success"}}`,
			rec("user", "Build it.", "u1", "", "2026-01-02T10:00:00Z")}, "2026-01-02T09:59:00Z"},
		"copies alone": {[]string{queued("plan it", "2026-01-01T08:00:00Z")}, ""},
	} {
		path := w.log(filepath.Join(w.root, "agent-one.jsonl"), 0, c.records...)
		want, _ := Time(c.began)
		if s := Scan(path, true); s.Started != c.began || !Began(path).Equal(want) {
			t.Errorf("%s: started %q, began %s, want %q", name, s.Started, Began(path), c.began)
		}
	}
	if at := Began(filepath.Join(w.root, "none.jsonl")); !at.IsZero() {
		t.Errorf("a log that isn't there began at %s", at)
	}
}
