package check

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/restore"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

const session = "0a1b2c3d-0000-4000-8000-000000000002"

// talk is a session's conversation, interactive.
func talk() []map[string]any {
	return []map[string]any{
		{"type": "user", "entrypoint": "cli", "timestamp": "2026-01-02T10:00:00Z",
			"message": map[string]any{"role": "user", "content": "a question, and the words hook_non_blocking_error"}},
		{"type": "assistant", "entrypoint": "cli", "timestamp": "2026-01-02T10:01:00Z",
			"message": map[string]any{"role": "assistant", "model": "test-model", "content": []any{},
				"usage": map[string]any{"input_tokens": 10, "cache_read_input_tokens": 899890, "output_tokens": 100}}},
	}
}

// prepared renders the session's record as the PreCompact hook does, and is
// the restore's document.
func prepared(t *testing.T, p *fixture.Project, log string) string {
	t.Helper()
	event, _ := json.Marshal(map[string]string{"hook_event_name": "PreCompact", "session_id": session,
		"transcript_path": log, "trigger": "manual"})
	var out bytes.Buffer
	restore.Main([]string{"prepare"}, bytes.NewReader(event), &out)
	if out.Len() > 0 {
		t.Fatalf("prepare printed %q", out.String())
	}
	found := documents(filepath.Join(p.Data, filepath.Base(p.Folder), "restore", session))
	if len(found) != 1 {
		t.Fatalf("documents: %v", found)
	}
	return found[0]
}

// restored is the parts a restore of the document inserts within a budget.
func restored(t *testing.T, document string, budget int) []any {
	t.Helper()
	text, err := text.ReadFile(document)
	if err != nil {
		t.Fatal(err)
	}
	pieces := parts.Cut(text)
	k := restore.Fit(pieces, 64, budget, document)
	var inserted []any
	for entry := 1; entry <= k; entry++ {
		n := parts.Piece(entry, len(pieces), k)
		label := restore.Label(n, len(pieces))
		if entry == 1 {
			label += restore.Note(len(pieces), k, document)
		}
		inserted = append(inserted, label+"\n"+pieces[n-1])
	}
	return inserted
}

// compacted is what Claude Code records after a compaction: the compaction,
// then its SessionStart hooks, failing ones given by name, and the context
// they added beside another hook's; then the reply after it.
func compacted(inserted []any, failing ...string) []map[string]any {
	records := []map[string]any{{"type": "system", "subtype": "compact_boundary", "entrypoint": "cli",
		"compactMetadata": map[string]any{"preTokens": 900000}}}
	for _, hook := range failing {
		records = append(records, map[string]any{"type": "attachment", "attachment": map[string]any{
			"type": "hook_non_blocking_error", "hookName": hook, "hookEvent": "SessionStart", "stderr": "it failed"}})
	}
	if inserted != nil {
		records = append(records, map[string]any{"type": "attachment", "timestamp": "2026-01-02T11:00:00Z",
			"attachment": map[string]any{"type": "hook_additional_context", "hookName": "SessionStart",
				"hookEvent": "SessionStart", "content": append([]any{"another hook's context"}, inserted...)}})
	}
	return append(records, talk()[1])
}

func checkRestoreOf(t *testing.T, p *fixture.Project, records ...map[string]any) string {
	t.Helper()
	fixture.WriteLog(t, filepath.Join(p.Folder, session+".jsonl"), records...)
	code, out, errs := run(t, "--restore", session, "--project", p.Project)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	return out
}

func wants(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("no %q in:\n%s", w, out)
		}
	}
}

func TestCheckRestoreSeesAWholeRestoreInOrder(t *testing.T) {
	p := fixture.New(t, 400)
	p.Setenv()
	log := filepath.Join(p.Folder, session+".jsonl")
	fixture.WriteLog(t, log, talk()...)
	document := prepared(t, p, log)
	inserted := restored(t, document, 1000000)
	n := len(inserted)
	out := checkRestoreOf(t, p, append(talk(), compacted(inserted)...)...)
	wants(t, out, "session "+session+": compactions in its log: 1\n", "restore inserted at 2026-01-02T11:00:00Z\n",
		fmt.Sprintf("parts in order: true, whole: true (%d parts, labelled of [%d])\n", n, n),
		"joined parts equal the restore's transcript: "+filepath.Base(document)+"\n", "ends at the resume line: true",
		"hook errors around it: 0; pipefall errors for its restores: 0 (")

	// Out of order, or one missing, it is not as it should be.
	inserted[1], inserted[2] = inserted[2], inserted[1]
	wants(t, checkRestoreOf(t, p, append(talk(), compacted(inserted)...)...), "parts in order: false",
		"the restore's transcript: NONE")
}

func TestCheckRestoreSeesTheFirstAndTheNewest(t *testing.T) {
	p := fixture.New(t, 4000)
	p.Setenv()
	log := filepath.Join(p.Folder, session+".jsonl")
	fixture.WriteLog(t, log, talk()...)
	document := prepared(t, p, log)
	inserted := restored(t, document, 80000)
	text, _ := text.ReadFile(document)
	total, k := len(parts.Cut(text)), len(inserted)
	if k >= total {
		t.Fatalf("the budget should leave some of %d pieces out", total)
	}
	wants(t, checkRestoreOf(t, p, append(talk(), compacted(inserted)...)...),
		fmt.Sprintf("parts in order: true, whole: true (%d parts, labelled of [%d]); parts 2 to %d, the oldest after the first, did not fit",
			k, total, total-k+1),
		"joined parts equal the restore's transcript: "+filepath.Base(document)+" (its first part and its newest)")
}

func TestCheckRestoreSaysWhatWentInInstead(t *testing.T) {
	p := fixture.New(t, 10)
	p.Setenv()
	late := restore.Prefix + ": not ready in time.] It is still being rendered into somewhere."
	wants(t, checkRestoreOf(t, p, append(talk(), compacted([]any{late})...)...),
		"one line instead of the record: "+restore.Prefix+": not ready in time.]\n")
	wants(t, checkRestoreOf(t, p, append(talk(), compacted(nil)...)...), "restore: NONE was inserted\n")
}

// TestCheckRestoreCountsTheFailuresAroundIt by their records: those after the
// compaction before the restore and before the reply after it, not earlier
// ones, and not the words.
func TestCheckRestoreCountsTheFailuresAroundIt(t *testing.T) {
	p := fixture.New(t, 10)
	p.Setenv()
	earlier := map[string]any{"type": "attachment", "attachment": map[string]any{
		"type": "hook_non_blocking_error", "hookName": "PreToolUse:Bash", "stderr": "it failed"}}
	records := append(append(talk(), earlier), compacted([]any{restore.Label(1, 1) + "\nthe record\n"}, "SessionStart:compact")...)
	wants(t, checkRestoreOf(t, p, records...), "hook errors around it: 1 (SessionStart:compact);")
}

// TestCheckRestoreWithNoSessionTakesTheNewest: with no session named, the
// check takes the one pipefall restored last in the project, by when its
// restore began; a session can still be named either way.
func TestCheckRestoreWithNoSessionTakesTheNewest(t *testing.T) {
	p := fixture.New(t, 400)
	p.Setenv()
	if code, _, errs := run(t, "--restore", "--project", p.Project); code != 1 || !strings.Contains(errs, "pipefall has restored no session in ") {
		t.Errorf("with no restore: exit %d, %s", code, errs)
	}
	log := filepath.Join(p.Folder, session+".jsonl")
	fixture.WriteLog(t, log, talk()...)
	inserted := restored(t, prepared(t, p, log), 1000000)
	fixture.WriteLog(t, log, append(talk(), compacted(inserted)...)...)
	// An older restore of another session.
	older, _ := json.Marshal(restore.Event{ID: "x", Session: "0a1b2c3d-0000-4000-8000-000000000001",
		Created: time.Now().Add(-time.Hour)})
	if err := os.WriteFile(filepath.Join(p.Data, filepath.Base(p.Folder), "restore", "0a1b2c3d-0000-4000-8000-000000000001.event.json"), older, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--restore"}, {"--restore", session}, {"--restore=" + session}} {
		code, out, errs := run(t, append(args, "--project", p.Project)...)
		if code != 0 {
			t.Fatalf("%q: exit %d: %s", args, code, errs)
		}
		wants(t, out, "session "+session+": compactions in its log: 1\n", "parts in order: true, whole: true")
		if picked := strings.Contains(out, "the session pipefall restored last here: "+session+"\n"); picked != (len(args) == 1 && args[0] == "--restore") {
			t.Errorf("%q says it picked a session: %v\n%s", args, picked, out)
		}
	}
	if code, _, errs := run(t, "--restore", session, "another", "--project", p.Project); code != 1 || !strings.Contains(errs, "one session id, or none") {
		t.Errorf("two sessions: exit %d, %s", code, errs)
	}
}

// TestCheckRestoreSaysWhenTheBudgetWasOf200K: a session that held less than
// 200,000 tokens had a share of 200,000, and the check says so.
func TestCheckRestoreSaysWhenTheBudgetWasOf200K(t *testing.T) {
	p := fixture.New(t, 400)
	p.Setenv()
	log := filepath.Join(p.Folder, session+".jsonl")
	fixture.WriteLog(t, log, talk()...)
	inserted := restored(t, prepared(t, p, log), 1000000)
	folder := filepath.Join(p.Data, filepath.Base(p.Folder), "restore")
	var ev restore.Event
	if err := json.Unmarshal(must(os.ReadFile(filepath.Join(folder, session+".event.json"))), &ev); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		held int64
		says string
	}{
		{80000, "budget: 80000 tokens the session held, from the last reply before it, so a share of 200,000; %d of %d pieces\n"},
		{300000, "budget: 300000 tokens the session held, from the last reply before it; %d of %d pieces\n"},
	} {
		consumed, _ := json.Marshal(restore.Consumed{Parts: len(inserted), Pieces: len(inserted), Tokens: c.held, Source: "the last reply before it"})
		if err := os.WriteFile(filepath.Join(folder, session+"-"+ev.ID+".consumed.json"), consumed, 0o644); err != nil {
			t.Fatal(err)
		}
		wants(t, checkRestoreOf(t, p, append(talk(), compacted(inserted)...)...), fmt.Sprintf(c.says, len(inserted), len(inserted)))
	}
}

func must(data []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return data
}
