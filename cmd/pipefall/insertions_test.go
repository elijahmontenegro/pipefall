package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/parts"
)

// These tests run pipefall's hooks as Claude Code runs them, each part a
// process of its own, on made-up logs written as Claude Code writes them, with
// pipefall's own renderer: what a handover and a restore insert, and what a
// rendering makes of what they inserted.

// insertingProject is a made-up project whose renders are pipefall's own.
func insertingProject(t *testing.T) *fixture.Project {
	p := fixture.New(t, 0)
	p.Set("PIPEFALL_TEST_STANDIN", "")
	p.Set("DISABLE_AUTOUPDATER", "1")
	return p
}

// pipefall runs this binary as pipefall, in the project's environment.
func pipefall(t *testing.T, p *fixture.Project, stdin []byte, args ...string) []byte {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, args...)
	cmd.Env = append(p.Environ(), "PIPEFALL_TEST_AS=pipefall")
	cmd.Stdin = bytes.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("pipefall %q: %v %s", args, err, stderr.String())
	}
	return out
}

// hookParts runs count parts of a hook at once, as Claude Code does, and
// gives what they added, in the parts' order.
func hookParts(t *testing.T, p *fixture.Project, event map[string]string, hook string, count int) []string {
	t.Helper()
	data, _ := json.Marshal(event)
	said := make([]string, count)
	var wg sync.WaitGroup
	for part := 1; part <= count; part++ {
		wg.Go(func() {
			out := pipefall(t, p, data, hook, "--part", strconv.Itoa(part), "--parts", strconv.Itoa(count))
			if len(out) == 0 {
				return
			}
			var r map[string]map[string]string
			if err := json.Unmarshal(out, &r); err != nil {
				t.Errorf("part %d: %v", part, err)
			}
			said[part-1] = r["hookSpecificOutput"]["additionalContext"]
		})
	}
	wg.Wait()
	var texts []string
	for _, s := range said {
		if s != "" {
			texts = append(texts, s)
		}
	}
	return texts
}

// joined is what parts carried, joined as Claude Code joins them.
func joined(texts []string) string { return parts.Join(texts) }

// session writes a log as Claude Code writes one, record by record.
type session struct {
	t         *testing.T
	path      string
	id, cwd   string
	sidechain bool
	at        time.Time
	parent    string
	n         int
	records   []map[string]any
}

func newSession(t *testing.T, path, id, cwd string, sidechain bool) *session {
	return &session{t: t, path: path, id: id, cwd: cwd, sidechain: sidechain, at: time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)}
}

// add writes a record, linked to the one before it unless it is a root.
func (s *session) add(kind string, fields map[string]any, root bool) {
	s.n++
	s.at = s.at.Add(time.Minute)
	// Unique across logs: a document's claims go by uuid.
	uuid := fmt.Sprintf("%08x-0000-4000-8000-%012d", crc32.ChecksumIEEE([]byte(s.path)), s.n)
	r := map[string]any{"type": kind, "uuid": uuid, "parentUuid": nil, "timestamp": s.at.Format("2006-01-02T15:04:05.000Z"),
		"sessionId": s.id, "cwd": s.cwd, "entrypoint": "cli", "isSidechain": s.sidechain, "userType": "external"}
	if s.parent != "" && !root {
		r["parentUuid"] = s.parent
	}
	for k, v := range fields {
		r[k] = v
	}
	s.parent = uuid
	s.records = append(s.records, r)
	fixture.WriteLog(s.t, s.path, s.records...)
}

// turn is a prompt and its answer.
func (s *session) turn(prompt, answer string) {
	s.prompt(prompt)
	s.answer(answer)
}

func (s *session) prompt(text string) {
	s.add("user", map[string]any{"message": map[string]any{"role": "user", "content": text}}, false)
}

func (s *session) answer(text string) {
	s.add("assistant", map[string]any{"message": map[string]any{"role": "assistant", "model": "test-model",
		"content": []any{map[string]any{"type": "text", "text": text}},
		"usage":   map[string]any{"input_tokens": 10, "cache_creation_input_tokens": 0, "cache_read_input_tokens": 150000, "output_tokens": 90}}}, false)
}

// compact is a compaction: its boundary, a root, and its summary.
func (s *session) compact(summary string) {
	logical := s.parent
	s.add("system", map[string]any{"subtype": "compact_boundary", "content": "Conversation compacted", "level": "info",
		"logicalParentUuid": logical, "compactMetadata": map[string]any{"trigger": "manual", "preTokens": 150100}}, true)
	s.add("user", map[string]any{"isCompactSummary": true, "isVisibleInTranscriptOnly": true, "message": map[string]any{"role": "user",
		"content": "This session is being continued from a previous conversation that ran out of context. Summary: " + summary}}, false)
}

// inserted is what Claude Code records of a hook's parts, those of hook (the
// command's first word) in order: each part's output with its command, then
// the context they added, in order.
func (s *session) inserted(event, name, hook string, texts []string) {
	var items []any
	for k, text := range texts {
		stdout, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": event, "additionalContext": text}})
		command := fmt.Sprintf("C:/work/home/.claude/pipefall/bin/9.9.9/pipefall.exe %s --part %d --parts 8", hook, k+1)
		s.add("attachment", map[string]any{"attachment": map[string]any{"type": "hook_success", "hookName": name, "hookEvent": event,
			"toolUseID": event, "stdout": string(stdout), "stderr": "", "exitCode": 0, "command": command}}, false)
		items = append(items, text)
	}
	s.add("attachment", map[string]any{"attachment": map[string]any{"type": "hook_additional_context", "hookName": event,
		"hookEvent": event, "toolUseID": event, "content": items}}, false)
}

// restoreOf runs a compaction's restore: prepare before it, the parts after.
func restoreOf(t *testing.T, p *fixture.Project, s *session) []string {
	t.Helper()
	pre, _ := json.Marshal(map[string]string{"hook_event_name": "PreCompact", "session_id": s.id, "transcript_path": s.path,
		"cwd": p.Real, "trigger": "manual", "custom_instructions": ""})
	if out := pipefall(t, p, pre, "restore", "prepare"); len(out) > 0 {
		t.Fatalf("prepare printed %q", out)
	}
	texts := hookParts(t, p, map[string]string{"hook_event_name": "SessionStart", "session_id": s.id,
		"transcript_path": s.path, "cwd": p.Real, "source": "compact"}, "restore", 8)
	if len(texts) == 0 || !strings.HasPrefix(texts[0], preambleHead) {
		t.Fatalf("the restore inserted %d parts", len(texts))
	}
	return texts
}

// wholeRecord is the whole record of the session's newest restore.
func wholeRecord(t *testing.T, p *fixture.Project, id string) string {
	t.Helper()
	found, _ := filepath.Glob(filepath.Join(p.Place(), "*_"+id[:8]+"_transcript_all.md"))
	if len(found) != 1 {
		t.Fatalf("whole records: %v", found)
	}
	data, _ := os.ReadFile(found[0])
	return string(data)
}

const (
	preambleHead = "# Context for continuing this work"
	standIn      = "[inserted by the SessionStart hook] [the session's own record up to this compaction, restored here by pipefall in "
)

// once reports what of said a text holds other than once.
func once(text string, said ...string) []string {
	var wrong []string
	for _, s := range said {
		if n := strings.Count(text, s); n != 1 {
			wrong = append(wrong, fmt.Sprintf("%q %d times", s, n))
		}
	}
	return wrong
}

// TestASessionCompactedTwiceEachTimeRestored: each restore holds the one
// before it as one line, never its parts, and a rendering of the whole session
// holds every exchange once.
func TestASessionCompactedTwiceEachTimeRestored(t *testing.T) {
	p := insertingProject(t)
	const id = "5e551011-0000-4000-8000-000000000001"
	s := newSession(t, filepath.Join(p.Folder, id+".jsonl"), id, p.Project, false)
	s.turn("Count the apples.", "Seven apples in the basket.")
	first := restoreOf(t, p, s)
	if wrong := once(joined(first), preambleHead, "Seven apples in the basket."); len(wrong) > 0 || strings.Contains(joined(first), standIn) {
		t.Errorf("the first restore: %v", wrong)
	}
	s.compact("apples were counted.")
	s.inserted("SessionStart", "SessionStart:compact", "restore", first)
	s.turn("And the pears?", "Three pears on the shelf.")

	second := restoreOf(t, p, s)
	document := joined(second)
	if wrong := once(document, preambleHead, standIn, "Three pears on the shelf."); len(wrong) > 0 {
		t.Errorf("the second restore's document: %v", wrong)
	}
	if strings.Contains(document, parts.RestorePrefix) {
		t.Error("the second restore holds the first's label")
	}
	if wrong := once(wholeRecord(t, p, id), preambleHead, standIn, "Seven apples in the basket.", "Three pears on the shelf."); len(wrong) > 0 {
		t.Errorf("the second restore's whole record: %v", wrong)
	}
	s.compact("pears were counted.")
	s.inserted("SessionStart", "SessionStart:compact", "restore", second)
	// The check finds what went in to be the rendering pipefall made.
	checked := string(pipefall(t, p, nil, "check", "--restore", id, "--project", p.Project))
	if !strings.Contains(checked, "joined parts equal a transcript: ") || strings.Contains(checked, "transcript: NONE") {
		t.Errorf("check --restore:\n%s", checked)
	}
	if again := string(pipefall(t, p, nil, "check", id, "--project", p.Project)); again != checked {
		t.Errorf("check with the session's id alone:\n%s\nand with --restore:\n%s", again, checked)
	}
	s.turn("And the plums?", "Five plums in the bowl.")

	out := filepath.Join(p.Base, "rendered") + string(filepath.Separator)
	pipefall(t, p, nil, "transcript", s.path, "--last", "3", "-o", out)
	found, _ := filepath.Glob(filepath.Join(out, "*_transcript_all.md"))
	if len(found) != 1 {
		t.Fatalf("whole records: %v", found)
	}
	whole, _ := os.ReadFile(found[0])
	if wrong := once(string(whole), preambleHead, "Seven apples in the basket.", "Three pears on the shelf.", "Five plums in the bowl."); len(wrong) > 0 {
		t.Errorf("the session's whole record: %v", wrong)
	}
	if n := strings.Count(string(whole), standIn); n != 2 || strings.Contains(string(whole), parts.RestorePrefix) {
		t.Errorf("the session's whole record stands in for %d restores, not 2", n)
	}
}

// TestWhatNextRenderedIsWhatTheAgentIsGiven: `pipefall next`, which a person runs
// through the copy of the program that is there to run by hand, renders the very
// transcript that the hooks' copy then gives the agent, and it is made once.
func TestWhatNextRenderedIsWhatTheAgentIsGiven(t *testing.T) {
	p := insertingProject(t)
	p.Define("builder", "", "")
	const main = "5e551011-0000-4000-8000-000000000003"
	a := newSession(t, filepath.Join(p.Folder, main, "subagents", "agent-0000b1.jsonl"), main, p.Project, true)
	a.turn("Count the quinces.", "Eleven quinces in the loft.")
	os.WriteFile(filepath.Join(filepath.Dir(a.path), "agent-0000b1.meta.json"), []byte(`{"agentType":"builder"}`), 0o644)

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	byHand := filepath.Join(p.Base, "by hand", filepath.Base(self))
	os.MkdirAll(filepath.Dir(byHand), 0o755)
	if err := os.WriteFile(byHand, program, 0o755); err != nil {
		t.Fatal(err)
	}
	next := exec.Command(byHand, "next", "builder", "--project", p.Project)
	next.Env = append(p.Environ(), "PIPEFALL_TEST_AS=pipefall")
	said, err := next.Output()
	if err != nil {
		t.Fatalf("next: %v\n%s", err, said)
	}
	texts := hookParts(t, p, map[string]string{"hook_event_name": "SubagentStart", "session_id": main,
		"transcript_path": filepath.Join(p.Folder, main+".jsonl"), "cwd": p.Real, "agent_id": "0000b2", "agent_type": "builder"}, "handover", parts.Count)
	made, _ := filepath.Glob(filepath.Join(p.Place(), "*-parts*.md"))
	if len(made) != 1 || !strings.Contains(string(said), "transcript: "+filepath.Base(made[0])+"\n") {
		t.Fatalf("transcripts made: %v; next said:\n%s", made, said)
	}
	if document, err := os.ReadFile(made[0]); err != nil || joined(texts) != string(document) {
		t.Errorf("the agent was not given what next rendered: %v", err)
	}
}

// TestAHandoverChainThenARestore: an agent handed the transcript of one that
// was itself handed one gets both, each once, the inner handover a line; then
// the session that ran them compacts and is restored, twice, with no handover
// or restore nested in what it is given.
func TestAHandoverChainThenARestore(t *testing.T) {
	p := insertingProject(t)
	p.Define("builder", "", "")
	const main = "5e551011-0000-4000-8000-000000000002"
	m := newSession(t, filepath.Join(p.Folder, main+".jsonl"), main, p.Project, false)
	m.turn("Start the builders on the orchard.", "The first builder is counting quinces.")
	agents := filepath.Join(p.Folder, main, "subagents")
	meta, _ := json.Marshal(map[string]string{"agentType": "builder"})
	agent := func(id string, age time.Duration, write func(*session)) {
		a := newSession(t, filepath.Join(agents, "agent-"+id+".jsonl"), main, p.Project, true)
		a.add("attachment", map[string]any{"attachment": map[string]any{"type": "hook_success", "hookName": "SubagentStart:builder",
			"hookEvent": "SubagentStart", "toolUseID": "SubagentStart", "stdout": "", "exitCode": 0}}, false)
		write(a)
		os.WriteFile(filepath.Join(agents, "agent-"+id+".meta.json"), meta, 0o644)
		past := time.Now().Add(-age)
		os.Chtimes(a.path, past, past)
	}
	handover := func(id string) []string {
		return hookParts(t, p, map[string]string{"hook_event_name": "SubagentStart", "session_id": main, "transcript_path": m.path,
			"cwd": p.Real, "agent_id": id, "agent_type": "builder"}, "handover", 8)
	}
	agent("0000a1", 3*time.Hour, func(a *session) { a.turn("Count the quinces.", "Eleven quinces in the loft.") })
	toSecond := handover("0000a2")
	if wrong := once(joined(toSecond), preambleHead, "Eleven quinces in the loft."); len(wrong) > 0 {
		t.Fatalf("the second agent's handover: %v", wrong)
	}
	agent("0000a2", 2*time.Hour, func(a *session) {
		a.prompt("Carry on.")
		a.inserted("SubagentStart", "SubagentStart:builder", "handover", toSecond)
		a.answer("Nine medlars by the wall.")
	})
	checked := string(pipefall(t, p, nil, "check", "0000a2", "--project", p.Project, "--wait", "0"))
	if !strings.Contains(checked, "joined parts equal a transcript: ") || strings.Contains(checked, "transcript: NONE") {
		t.Errorf("check:\n%s", checked)
	}
	document := joined(handover("0000a3"))
	if wrong := once(document, preambleHead, "Eleven quinces in the loft.", "Nine medlars by the wall.", "agent-0000a1 is in this document"); len(wrong) > 0 {
		t.Errorf("the third agent's handover: %v\n%s", wrong, document)
	}
	if n := strings.Count(document, "\n# Session: "); n != 2 {
		t.Errorf("the third agent's handover holds %d sessions, not 2", n)
	}

	m.turn("How is the orchard?", "Quinces and medlars are counted.")
	first := restoreOf(t, p, m)
	m.compact("the builders counted the orchard.")
	m.inserted("SessionStart", "SessionStart:compact", "restore", first)
	m.turn("And now?", "The orchard is done.")
	second := joined(restoreOf(t, p, m))
	if wrong := once(second, preambleHead, standIn, "The orchard is done."); len(wrong) > 0 {
		t.Errorf("the second restore: %v", wrong)
	}
	if strings.Contains(second, "Eleven quinces in the loft.") || strings.Contains(second, parts.RestorePrefix) || strings.Count(second, "\n# Session: ") != 1 {
		t.Error("the second restore holds an agent's handover, a restore, or another session")
	}
}
