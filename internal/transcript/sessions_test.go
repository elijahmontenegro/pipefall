package transcript

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The records below take the shapes Claude Code wrote for a charge run with
// `claude -p`, each start in a session of its own: the agent's log in that
// session's subagents folder, another hook's run that printed nothing, then a
// hook_success for each of pipefall's parts, run by its installed program,
// and the added context they make, with the fields such a session writes
// (entrypoint "sdk-cli", hookKinds, rendered). The words are made up.

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// handedRecords are an agent's records of the handover it was given in
// pieces, then its first exchange.
func handedRecords(t *testing.T, agent, session string, pieces []string, asked, said string) []string {
	common := func(r map[string]any) map[string]any {
		r["isSidechain"], r["agentId"], r["sessionId"], r["cwd"] = true, strings.TrimPrefix(agent, "agent-"), session, "C:/work/repo"
		r["entrypoint"], r["userType"], r["version"], r["timestamp"] = "sdk-cli", "external", "2.1.340", "2026-01-02T00:00:00.000Z"
		return r
	}
	success := func(command, stdout string) string {
		return asJSON(t, common(map[string]any{"type": "attachment", "attachment": map[string]any{
			"type": "hook_success", "hookName": "SubagentStart:scribe", "toolUseID": "toolu_1", "hookEvent": "SubagentStart",
			"content": "", "stdout": stdout, "stderr": "", "exitCode": 0, "command": command, "durationMs": 300}}))
	}
	records := []string{success("C:/work/home/hooks/notify.cmd", "")}
	for k, piece := range pieces {
		stdout := asJSON(t, map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "SubagentStart", "additionalContext": piece}})
		records = append(records, success(fmt.Sprintf("C:/work/home/.claude/pipefall/bin/0.3.0/pipefall.exe handover --part %d --parts 40", k+1), stdout))
	}
	records = append(records,
		asJSON(t, common(map[string]any{"type": "attachment", "uuid": "h-" + agent, "parentUuid": nil,
			"attachment": map[string]any{"type": "hook_additional_context", "content": pieces, "hookName": "SubagentStart",
				"toolUseID": "toolu_1", "hookEvent": "SubagentStart", "hookKinds": []string{"SettingsHookText"}},
			"renderedRole": "system", "rendered": []map[string]any{{"content": "SubagentStart hook additional context: " + strings.Join(pieces, "\n")}}})),
		asJSON(t, common(map[string]any{"type": "user", "uuid": "u-" + agent, "parentUuid": "h-" + agent,
			"message": map[string]any{"role": "user", "content": asked}})),
		asJSON(t, common(map[string]any{"type": "assistant", "uuid": "a-" + agent, "parentUuid": "u-" + agent,
			"message": map[string]any{"role": "assistant", "model": "test-model", "content": []any{map[string]any{"type": "text", "text": said}}}})))
	return records
}

// madeUpHandover is a transcript as pipefall hands one over, of the agents
// named, in two pieces joined by a line end.
func madeUpHandover(agents ...string) []string {
	head := "# Context for continuing this work\n\nA made-up preamble of a handover."
	var body []string
	for _, a := range agents {
		body = append(body, fmt.Sprintf("# Session: Keep the codeword (%s)\n- session: `%s`\n\n\U0000276F Keep the codeword.\n\U000025CF A made-up line of %s's work.", a, a, a))
	}
	return []string{head, "\n" + strings.Join(body, "\n\n") + "\n"}
}

// TestAChargeStartedBySessionsOfTheirOwnIsFollowedAndStoodIn: three agents
// of a charge, each started by a session of its own, as `claude -p` starts
// them. The newest's transcript walks back through each handover to the
// agent before, in another session's folder, and stands each handover in as
// one line: no transcript nests inside another.
func TestAChargeStartedBySessionsOfTheirOwnIsFollowedAndStoodIn(t *testing.T) {
	w := newWorld(t)
	_, dir := w.sessions("repo")
	paths := map[string]string{}
	for i, a := range []struct{ session, agent string }{{"s1", "agent-aaaa1111"}, {"s2", "agent-bbbb2222"}, {"s3", "agent-cccc3333"}} {
		w.log(filepath.Join(dir, a.session+".jsonl"), i*10, 0, user("Start a scribe."))
		sub := filepath.Join(dir, a.session, "subagents")
		os.MkdirAll(sub, 0o755)
		paths[a.agent] = filepath.Join(sub, a.agent+".jsonl")
		asked, said := "Keep the codeword.", fmt.Sprintf("Codeword %d kept.", i+1)
		var records []string
		switch i {
		case 0:
			records = []string{
				`{"type":"user","uuid":"u0","isSidechain":true,"timestamp":"2026-01-01T00:00:00Z","message":{"role":"user","content":"Keep the codeword."}}`,
				`{"type":"assistant","uuid":"a0","parentUuid":"u0","isSidechain":true,"timestamp":"2026-01-01T00:01:00Z","message":{"role":"assistant","content":[{"type":"text","text":"Codeword 1 kept."}]}}`,
			}
		case 1:
			records = handedRecords(t, a.agent, a.session, madeUpHandover("agent-aaaa1111"), asked, said)
		case 2:
			records = handedRecords(t, a.agent, a.session, madeUpHandover("agent-aaaa1111", "agent-bbbb2222"), asked, said)
		}
		w.log(paths[a.agent], i*10+1, 0, records...)
	}
	out := filepath.Join(w.root, "out") + string(filepath.Separator)
	if code, _, notes := run(paths["agent-cccc3333"], "--last", "3", "-o", out); code != 0 {
		t.Fatalf("--last 3: exit %d: %s", code, notes)
	}
	found, _ := filepath.Glob(filepath.Join(out, "*_transcript_last-3.md"))
	if len(found) != 1 {
		t.Fatalf("--last 3 wrote %v", found)
	}
	data, _ := os.ReadFile(found[0])
	doc := string(data)
	for _, a := range []string{"agent-aaaa1111", "agent-bbbb2222", "agent-cccc3333"} {
		if !strings.Contains(doc, "("+a+")") {
			t.Errorf("--last 3 does not hold %s", a)
		}
	}
	if n := strings.Count(doc, "# Context for continuing this work"); n != 1 {
		t.Errorf("%d preambles: a handover nests", n)
	}
	if n := strings.Count(doc, "[the transcript of "); n != 2 || strings.Contains(doc, "made-up line") || strings.Contains(doc, "made-up preamble") {
		t.Errorf("the handovers are not each one line (%d stand-ins):\n%s", n, doc)
	}
	for i := 1; i <= 3; i++ {
		if n := strings.Count(doc, fmt.Sprintf("Codeword %d kept.", i)); n != 1 {
			t.Errorf("codeword %d is said %d times", i, n)
		}
	}
	// Alone, the newest agent's transcript stands its handover in with the
	// command that renders the agents before, in other sessions' folders.
	if code, _, notes := run(paths["agent-cccc3333"], "-o", out); code != 0 {
		t.Fatalf("--last 1: exit %d: %s", code, notes)
	}
	found, _ = filepath.Glob(filepath.Join(out, "*_agent-cccc3333_transcript.md"))
	if len(found) != 1 {
		t.Fatalf("--last 1 wrote %v", found)
	}
	data, _ = os.ReadFile(found[0])
	one := string(data)
	if !strings.Contains(one, "[the transcript of 2 sessions it was handed, ") || !strings.Contains(one, `"`+paths["agent-aaaa1111"]+`"`) ||
		!strings.Contains(one, `"`+paths["agent-bbbb2222"]+`"`) || strings.Contains(one, "made-up line") {
		t.Errorf("--last 1:\n%s", one)
	}
	// The command the preamble gives, an agent named by its id, finds it.
	if code, _, notes := run("agent-bbbb2222", "-a", "-o", out); code != 0 {
		t.Errorf("an agent named by its id: exit %d: %s", code, notes)
	}
}
