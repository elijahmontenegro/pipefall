package logs

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// agents lays out a charge whose agents were started by different sessions,
// as `claude -p` runs each start in a session of its own: in project repo,
// session s1 started agent-aaaa1111 and session s2 agent-bbbb2222, each in
// its own subagents folder; in project other, session s9 started
// agent-cccc3333. The agents' logs are written after the sessions'.
func agents(w *world) (repo string, logs map[string]string) {
	dir, sessions := w.project("repo")
	_, other := w.project("other")
	logs = map[string]string{}
	for _, l := range []struct{ folder, session, agent string }{
		{sessions, "s1", "agent-aaaa1111"}, {sessions, "s2", "agent-bbbb2222"}, {other, "s9", "agent-cccc3333"},
	} {
		logs[l.session] = w.log(filepath.Join(l.folder, l.session+".jsonl"), 1, cliRecord)
		sub := filepath.Join(l.folder, l.session, "subagents")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			w.t.Fatal(err)
		}
		logs[l.agent] = w.log(filepath.Join(sub, l.agent+".jsonl"), 5, cliRecord)
	}
	return dir, logs
}

// TestNamedFindsAnAgentAnotherSessionStarted: the log a transcript names is
// found from any log of its project, beside it or not, and in any project.
func TestNamedFindsAnAgentAnotherSessionStarted(t *testing.T) {
	w := newWorld(t)
	_, logs := agents(w)
	for _, c := range []struct{ from, id, want string }{
		{"agent-bbbb2222", "agent-aaaa1111", "agent-aaaa1111"}, // another session's agent, in this project
		{"s2", "agent-aaaa1111", "agent-aaaa1111"},             // from a session's own log
		{"agent-bbbb2222", "s1", "s1"},                         // a session of this project
		{"agent-bbbb2222", "agent-cccc3333", "agent-cccc3333"}, // another project's agent
		{"agent-aaaa1111", "agent-bbbb2222", "agent-bbbb2222"},
	} {
		got, ok := Named(logs[c.from], c.id)
		if !ok || !SamePath(got, logs[c.want]) {
			t.Errorf("from %s, %s: %q %v, want %q", c.from, c.id, got, ok, logs[c.want])
		}
	}
	if got, ok := Named(logs["agent-bbbb2222"], "agent-dddd4444"); ok {
		t.Errorf("an agent that is nowhere was found: %q", got)
	}
}

// TestResolveFindsAnAgentByItsID: a command line can name an agent by its id,
// whole or the start of one, in any case; with nothing named, the newest
// session is still a session, never an agent.
func TestResolveFindsAnAgentByItsID(t *testing.T) {
	w := newWorld(t)
	repo, logs := agents(w)
	for _, id := range []string{"agent-aaaa1111", "AGENT-AAAA", "agent-cccc3333"} {
		want := logs["agent-aaaa1111"]
		if id == "agent-cccc3333" {
			want = logs[id]
		}
		if got, ok := Resolve(id, repo, false); !ok || !SamePath(got, want) {
			t.Errorf("%s: %q %v", id, got, ok)
		}
	}
	if got, ok := Resolve("", repo, false); !ok || filepath.Base(filepath.Dir(got)) == "subagents" {
		t.Errorf("the newest session is an agent's log: %q %v", got, ok)
	}
}

// TestSessionIDsAreTheSessionsATranscriptHolds: each session a transcript's
// headers name, once, in order; not one named in what a session said, which is
// indented, or in the middle of a line.
func TestSessionIDsAreTheSessionsATranscriptHolds(t *testing.T) {
	doc := "# Session: a\n- session: `agent-aaaa1111`\n- when: now\n\n# Session: b\r\n- session: `s2`\r\n\n\U0000276F see\n  - session: `quoted`\n" +
		"the line - session: `inside`\n- session: ``\n- session: `agent-aaaa1111`\n- session: `last`"
	if got := SessionIDs(doc); !slices.Equal(got, []string{"agent-aaaa1111", "s2", "last"}) {
		t.Errorf("%q", got)
	}
	if got := SessionIDs(""); len(got) != 0 {
		t.Errorf("of nothing: %q", got)
	}
}
