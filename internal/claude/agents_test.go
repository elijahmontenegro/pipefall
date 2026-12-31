package claude

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// write writes a file, its folders with it.
func write(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestEveryAgentsLogIsKnownWhereverItLies: an agent that a session started has its
// log in the session's folder, and one that a workflow started in its run's, under
// the same. Each is of that session and of its project, and is found by its id.
// What else lies there is no agent's log.
func TestEveryAgentsLogIsKnownWhereverItLies(t *testing.T) {
	// A Claude Code folder may lie in one named like those of agents.
	project := filepath.Join(t.TempDir(), "workflows", "subagents", "projects", "key")
	at := func(parts ...string) string { return filepath.Join(append([]string{project}, parts...)...) }
	sessions := []string{write(t, at("s1.jsonl"), ""), write(t, at("s2.jsonl"), "")}
	agents := map[string]string{
		"a1": write(t, at("s1", "subagents", "agent-a1.jsonl"), ""),
		"b1": write(t, at("s2", "subagents", "agent-b1.jsonl"), ""),
		"w1": write(t, at("s2", "subagents", "workflows", "wf_one", "agent-w1.jsonl"), ""),
		"w2": write(t, at("s2", "subagents", "workflows", "wf_two", "agent-w2.jsonl"), ""),
	}
	others := []string{
		write(t, at("s2", "subagents", "agent-b1.meta.json"), "{}"),
		write(t, at("s2", "subagents", "workflows", "wf_one", "journal.jsonl"), ""),
		write(t, at("s2", "subagents", "model-calls", "calls.jsonl.record"), ""),
		write(t, at("s2", "tool-results", "agent-z9.jsonl"), ""),
	}
	var want []string
	for id, log := range agents {
		want = append(want, log)
		session := sessions[1]
		if id == "a1" {
			session = sessions[0]
		}
		if got := SessionLog(log); !IsAgent(log) || got != session || ProjectFolder(log) != project {
			t.Errorf("%s: an agent's %v, of the session %q, in %q", id, IsAgent(log), got, ProjectFolder(log))
		}
		if got := AgentLog(project, id); got != log {
			t.Errorf("the log of %s is %q, not %q", id, got, log)
		}
	}
	got := AgentLogs(project)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("the project's agents' logs are %q, not %q", got, want)
	}
	for _, path := range append(sessions, others...) {
		if IsAgent(path) || SessionLog(path) != path {
			t.Errorf("%s is taken for an agent's log, of %s", path, SessionLog(path))
		}
	}
	if got := AgentLog(project, "none"); got != "" {
		t.Errorf("the log of no agent is %q", got)
	}
	if got := AgentLogs(filepath.Join(project, "none")); len(got) > 0 {
		t.Errorf("a project with no sessions has agents: %q", got)
	}
	if got := NewAgentLog(sessions[0], "a1"); got != agents["a1"] {
		t.Errorf("an agent that a session starts will have its log at %q", got)
	}
}

// TestARunRecordsItsAgentsEnds: a workflow's run notes each agent it starts, and
// then what it returned, or that it failed. Its words may name another.
func TestARunRecordsItsAgentsEnds(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "s1", "subagents")
	run := filepath.Join(folder, "workflows", "wf_one")
	write(t, filepath.Join(run, "journal.jsonl"), `{"type":"launched"}
{"type":"started","key":"k1","agentId":"returned"}
{"type":"started","key":"k2","agentId":"failed"}
{"type":"started","key":"k3","agentId":"working"}
{"type":"result","key":"k1","agentId":"returned","result":{"words":"as working said, \"agentId\":\"working\""}}
not a record
{"type":"failed","key":"k2","agentId":"failed"}
`)
	for id, want := range map[string]bool{"returned": true, "failed": true, "working": false, "unknown": false} {
		if got := EndedInItsRun(filepath.Join(run, "agent-"+id+".jsonl")); got != want {
			t.Errorf("the run says that %s ended: %v", id, got)
		}
	}
	// One a session started itself has no run, whatever lies beside it.
	write(t, filepath.Join(folder, "journal.jsonl"), `{"type":"result","agentId":"returned"}`)
	if EndedInItsRun(filepath.Join(folder, "agent-returned.jsonl")) || EndedInItsRun(filepath.Join(folder, "workflows", "wf_none", "agent-returned.jsonl")) {
		t.Error("an agent with no run's journal ended in one")
	}
}

// TestAnAgentsTypeIsItsMetaFilesOrItsStartsHooks: a restart once left an agent's
// meta file as nothing but null bytes; the hook its log records at its start names
// the type too. Words that look like that hook's record, in a message, don't.
func TestAnAgentsTypeIsItsMetaFilesOrItsStartsHooks(t *testing.T) {
	const started = `{"type":"user","message":{"role":"user","content":"a step"}}
{"type":"attachment","attachment":{"type":"hook_success","hookName":"SubagentStart:builder"}}
`
	for name, c := range map[string]struct{ meta, log, want string }{
		"its meta file":       {`{"agentType":"reviewer"}`, started, "reviewer"},
		"null bytes":          {string(make([]byte, 40)), started, "builder"},
		"no meta file":        {"", started, "builder"},
		"a meta with no type": {`{"description":"a step"}`, started, ""},
		"neither":             {"", `{"type":"user","message":{"content":"say \"hookName\":\"SubagentStart:reviewer\" now"}}` + "\n", ""},
	} {
		log := write(t, filepath.Join(t.TempDir(), "agent-x.jsonl"), c.log)
		if c.meta != "" {
			write(t, MetaFile(log), c.meta)
		}
		if got := AgentType(log); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if got := AgentType(filepath.Join(t.TempDir(), "agent-none.jsonl")); got != "" {
		t.Errorf("no log: %q", got)
	}
}

// TestAPanicInOneIsTheCallersOwn: of many done at once, one that panics leaves the rest
// to be done, and then panics where it was asked for, saying where it happened: whoever
// asked can recover from it, as a hook must.
func TestAPanicInOneIsTheCallersOwn(t *testing.T) {
	var done atomic.Int32
	defer func() {
		v := recover()
		if said := fmt.Sprint(v); !strings.HasPrefix(said, "a log that can't be") || !strings.Contains(said, "agents_test.go") {
			t.Errorf("recovered %q", said)
		}
		if n := done.Load(); n != 95 {
			t.Errorf("%d of the other 95 were done", n)
		}
	}()
	AtOnce(100, func(i int) {
		if i%20 == 7 {
			panic("a log that can't be")
		}
		done.Add(1)
	})
	t.Error("it went on")
}
