package check

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/parts"
)

// An agent has a start, and each time it compacts a restore: check says of both.

// appendTo writes records at the end of a log.
func appendTo(t *testing.T, log string, records ...map[string]any) {
	t.Helper()
	f, err := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, r := range records {
		line, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(append(line, '\n')); err != nil {
			t.Fatal(err)
		}
	}
}

// compacts makes the agent whose log this is compact, and gives it back the charge's work
// before it and its own, as the hooks do: the parts that go in, numbered so, and the
// request that held them all. It gives the transcript's name.
func compacts(t *testing.T, p *fixture.Project, before charge.Lineage, log string, numbers ...int) string {
	t.Helper()
	info, err := os.Stat(log)
	if err != nil {
		t.Fatal(err)
	}
	pieces, name := given(t, p, before.With(logs.Upto{Path: log, Size: info.Size()}, time.Now()))
	if numbers == nil {
		for n := range pieces {
			numbers = append(numbers, n+1)
		}
	}
	var commands, texts []string
	for _, n := range numbers {
		commands, texts = append(commands, fixture.RestoreCommand(n, parts.Count)), append(texts, pieces[n-1])
	}
	hooked := fixture.Hooked("SessionStart", "compact", commands, texts)
	appendTo(t, log, append(compacted(hooked), map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "on"}})...)
	// The request stands before the reply that compacted ends with.
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	reply, _ := json.Marshal(talk()[1])
	request, _ := json.Marshal(map[string]any{"type": "api-request-blob", "hash": "h2", "message": map[string]any{"role": "user",
		"content": []any{map[string]any{"type": "text", "text": "SessionStart hook additional context: " + strings.Join(texts, "\n") + nextAttachment}}}})
	at := strings.LastIndex(string(data), string(reply))
	if err := os.WriteFile(log, []byte(string(data[:at])+string(request)+"\n"+string(data[at:])), 0o644); err != nil {
		t.Fatal(err)
	}
	return name
}

// of is a charge's lineage of these logs, as they are now.
func of(t *testing.T, paths ...string) (l charge.Lineage) {
	t.Helper()
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		l.Ended = append(l.Ended, charge.Agent{Upto: logs.Upto{Path: path, Size: info.Size()}})
	}
	return l
}

// TestCheckSaysOfAnAgentsStartAndOfItsRestore: of an agent of a charge that has compacted,
// whether its handover went in, and whether its last restore did, each against the
// transcript that it was cut from and what the model was sent then.
func TestCheckSaysOfAnAgentsStartAndOfItsRestore(t *testing.T) {
	p := fixture.New(t, 400)
	p.Setenv()
	p.Define("builder", "", "")
	old := p.Agent("old", "builder", true, nil, time.Hour)
	pieces, handover := handedOver(t, p, old)
	log := p.Agent("new", "builder", true, nil, 0, append(handed(pieces), requested(pieces, "\n", nextAttachment))...)
	compacts(t, p, of(t, old), log)
	// The last one has words of its own: of two transcripts that say the same, either
	// would be the one that went in.
	p.Set("PIPEFALL_TEST_LINE", strings.Repeat("given back a second time, ", 4))
	p.Setenv()
	restore := compacts(t, p, of(t, old), log)
	if handover == restore {
		t.Fatalf("the start's transcript and the restore's have one name, %s", handover)
	}
	n := len(pieces)
	whole := fmt.Sprintf("agents handed on: 1, the newest last: agent-old\nparts in order: true, whole: true (%d of %d parts)\njoined parts equal a transcript: %%s\nlines: %%d\n", n, n)
	const equal = "the model's text after the heading equals the transcript: true\n"
	want := "agent new: builder\n" + fmt.Sprintf(whole, handover, strings.Count(parts.Join(pieces), "\n")) +
		"Claude Code's heading: \"SubagentStart hook additional context: \"\n" + equal +
		"compactions in its log: 2\nrestore inserted at 2026-01-02T11:00:00Z\n"
	for _, args := range [][]string{{"new"}, {"--restore", "new"}, {"agent-new"}} {
		code, out, errs := run(t, append(args, "--project", p.Project, "--wait", "0")...)
		if code != 0 || !strings.HasPrefix(out, want) {
			t.Fatalf("%q: exit %d: %s\n%s\nwant it to open\n%s", args, code, errs, out, want)
		}
		rest := out[len(want):]
		if !strings.HasPrefix(rest, "agents handed on: 1, the newest last: agent-old\nparts in order: true, whole: true (") ||
			!strings.Contains(rest, "joined parts equal a transcript: "+restore+"\n") ||
			!strings.Contains(rest, "Claude Code's heading: \"SessionStart hook additional context: \"\n"+equal+"model: ") {
			t.Errorf("%q: of its restore:\n%s", args, rest)
		}
	}
	if _, out, _ := run(t, "new", "--show", "--project", p.Project, "--wait", "0"); out != "Claude Code's heading: \"SubagentStart hook additional context: \"\n"+equal+
		"Claude Code's heading: \"SessionStart hook additional context: \"\n"+equal {
		t.Errorf("--show: %q", out)
	}
	// A part of the last restore missing is the restore's, and the start stays whole.
	compacts(t, p, of(t, old), log, 1, 3, 4)
	_, out, _ := run(t, "new", "--project", p.Project, "--wait", "0")
	start, rest, _ := strings.Cut(out, "compactions in its log: 3\n")
	if !strings.Contains(start, "whole: true") || !strings.Contains(rest, "whole: false (3 of ") || !strings.Contains(rest, "missing: parts 2") {
		t.Errorf("a part of its restore is missing:\n%s", out)
	}
}

// TestCheckOfAnAgentWithNoCharge: an agent that no one hands anything on to is not said to
// have been given no handover, once it has compacted: of it, only the restore. Where the
// log is makes no difference: a workflow's agent has its own in its run's folder.
func TestCheckOfAnAgentWithNoCharge(t *testing.T) {
	p := fixture.New(t, 400)
	p.Setenv()
	for id, folder := range map[string]string{"helper": "subagents", "hand": filepath.Join("subagents", "workflows", "wf_one")} {
		log := filepath.Join(p.Session, folder, "agent-"+id+".jsonl")
		fixture.WriteLog(t, log, talk()...)
		os.WriteFile(filepath.Join(filepath.Dir(log), "agent-"+id+".meta.json"), []byte(`{"agentType":"reader"}`), 0o644)
		name := compacts(t, p, charge.Lineage{}, log)
		code, out, errs := run(t, id, "--project", p.Project, "--wait", "0")
		if code != 0 || !strings.HasPrefix(out, "agent "+id+": reader (takes no charge here)\ncompactions in its log: 1\nrestore inserted at 2026-01-02T11:00:00Z\nparts in order: true, whole: true (") ||
			!strings.Contains(out, "joined parts equal a transcript: "+name+"\n") || !strings.Contains(out, "equals the transcript: true\n") {
			t.Errorf("%s: exit %d: %s\n%s", id, code, errs, out)
		}
		// Compacted again, and given nothing: turned off since, or no hook ran.
		appendTo(t, log, compacted(nil)...)
		if _, out, _ = run(t, id, "--project", p.Project, "--wait", "0"); !strings.Contains(out, "compactions in its log: 2\nrestore inserted at ") {
			t.Errorf("%s: its last restore is an earlier compaction's:\n%s", id, out)
		}
	}
	bare := filepath.Join(p.Session, "subagents", "agent-bare.jsonl")
	fixture.WriteLog(t, bare, append(talk(), compacted(nil)...)...)
	if _, out, _ := run(t, "bare", "--project", p.Project, "--wait", "0"); !strings.Contains(out, "compactions in its log: 1\nrestore: NONE was inserted\n") || strings.Contains(out, "handover") {
		t.Errorf("one that was given nothing back:\n%s", out)
	}
}

// TestCheckRestoreWithNoIdMayTakeAnAgent: what pipefall restored last in the project may be
// an agent, which has no log among the sessions'.
func TestCheckRestoreWithNoIdMayTakeAnAgent(t *testing.T) {
	p := fixture.New(t, 400)
	p.Setenv()
	log := p.Agent("helper", "reader", true, nil, 0)
	compacts(t, p, charge.Lineage{}, log)
	record, _ := json.Marshal(map[string]any{"id": "x", "conversation": "helper", "log": log, "hook": "SessionStart", "created": time.Now()})
	if err := os.WriteFile(filepath.Join(p.Place(), "helper.event.json"), record, 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errs := run(t, "--restore", "--project", p.Project, "--wait", "0")
	if code != 0 || !strings.HasPrefix(out, "the agent pipefall restored last here: helper\nagent helper: reader") || !strings.Contains(out, "whole: true") {
		t.Errorf("exit %d: %s\n%s", code, errs, out)
	}
}
