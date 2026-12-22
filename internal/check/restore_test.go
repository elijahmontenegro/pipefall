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

	"github.com/elijahmontenegro/pipefall/internal/carry"
	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/parts"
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
	carry.Main([]string{"prepare"}, bytes.NewReader(event), &out)
	if out.Len() > 0 {
		t.Fatalf("prepare printed %q", out.String())
	}
	found, _ := filepath.Glob(filepath.Join(p.Place(), session+"-*-parts*.md"))
	if len(found) != 1 {
		t.Fatalf("transcripts: %v", found)
	}
	return found[0]
}

// restored is the parts a restore of the document inserts.
func restored(t *testing.T, document string) []string {
	t.Helper()
	data, err := os.ReadFile(document)
	if err != nil {
		t.Fatal(err)
	}
	return parts.Cut(string(data))
}

// restoredAs is a restore's parts as Claude Code records them, numbered as
// given, in the order given, after another hook's context.
func restoredAs(pieces []string, numbers ...int) []map[string]any {
	if numbers == nil {
		for n := range pieces {
			numbers = append(numbers, n+1)
		}
	}
	commands, texts := []string{"C:/work/hooks/remind.cmd"}, []string{"another hook's context"}
	for _, n := range numbers {
		commands = append(commands, fixture.RestoreCommand(n, parts.Count))
		texts = append(texts, pieces[n-1])
	}
	return fixture.Hooked("SessionStart", "compact", commands, texts)
}

// compacted is what Claude Code records after a compaction: the compaction,
// then its SessionStart hooks, failing ones given by name, and the records of
// those that added context; then the reply after it.
func compacted(hooked []map[string]any, failing ...string) []map[string]any {
	records := []map[string]any{{"type": "system", "subtype": "compact_boundary", "entrypoint": "cli",
		"compactMetadata": map[string]any{"preTokens": 900000}}}
	for _, hook := range failing {
		records = append(records, map[string]any{"type": "attachment", "attachment": map[string]any{
			"type": "hook_non_blocking_error", "hookName": hook, "hookEvent": "SessionStart", "stderr": "it failed"}})
	}
	for _, r := range hooked {
		r["timestamp"] = "2026-01-02T11:00:00Z"
		records = append(records, r)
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
	pieces := restored(t, document)
	n := len(pieces)
	out := checkRestoreOf(t, p, append(talk(), compacted(restoredAs(pieces))...)...)
	wants(t, out, "session "+session+": compactions in its log: 1\n", "restore inserted at 2026-01-02T11:00:00Z\n",
		fmt.Sprintf("parts in order: true, whole: true (%d of %d parts); other hooks' texts in the same block: 1, 0 of them between its parts\n", n, n),
		"joined parts equal a transcript: "+filepath.Base(document)+"\n", "\nlines: ",
		"hook errors around it: 0; pipefall errors for it: 0 (")
	if strings.Contains(out, "resume") {
		t.Errorf("check looks for a resume line:\n%s", out)
	}

	// Out of order, it is not as it should be.
	order := []int{1, 3, 2}
	for k := 4; k <= n; k++ {
		order = append(order, k)
	}
	wants(t, checkRestoreOf(t, p, append(talk(), compacted(restoredAs(pieces, order...))...)...), "parts in order: false",
		"equal a transcript: "+filepath.Base(document)+" (its parts, out of order)\n")
}

// TestCheckRestoreNamesAPartMissing: a part that printed nothing left a gap,
// which the check names.
func TestCheckRestoreNamesAPartMissing(t *testing.T) {
	p := fixture.New(t, 4000)
	p.Setenv()
	log := filepath.Join(p.Folder, session+".jsonl")
	fixture.WriteLog(t, log, talk()...)
	document := prepared(t, p, log)
	pieces := restored(t, document)
	n := len(pieces)
	if n < 4 {
		t.Fatalf("the document should need four parts or more, it needs %d", n)
	}
	some := []int{1}
	for k := 3; k <= n; k++ {
		some = append(some, k)
	}
	wants(t, checkRestoreOf(t, p, append(talk(), compacted(restoredAs(pieces, some...))...)...),
		fmt.Sprintf("parts in order: true, whole: false (%d of %d parts); missing: parts 2:", n-1, n),
		"joined parts equal a transcript: "+filepath.Base(document)+" (some of its parts)")
}

func TestCheckRestoreSaysWhatWentInInstead(t *testing.T) {
	p := fixture.New(t, 10)
	p.Setenv()
	for _, late := range []string{parts.Late + " It is still being written, to X.", parts.RestorePrefix + ": not ready in time.] It is still being rendered into X."} {
		said := fixture.Hooked("SessionStart", "compact", []string{fixture.RestoreCommand(1, parts.Count)}, []string{late})
		wants(t, checkRestoreOf(t, p, append(talk(), compacted(said)...)...),
			"restore: one line went in in place of the transcript: "+parts.Late+"\n")
	}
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
	records := append(append(talk(), earlier), compacted(restoredAs([]string{"the record\n"}), "SessionStart:compact")...)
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
	pieces := restored(t, prepared(t, p, log))
	fixture.WriteLog(t, log, append(talk(), compacted(restoredAs(pieces))...)...)
	// An older restore of another session, as 0.5 recorded one, and an agent's start
	// since, which is no session's.
	const another = "0a1b2c3d-0000-4000-8000-000000000001"
	record := func(name string, fields map[string]any) {
		t.Helper()
		content, _ := json.Marshal(fields)
		path := filepath.Join(p.Place(), filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	record("restore/"+another+".event.json", map[string]any{"id": "x", "session": another, "created": time.Now().Add(-time.Hour)})
	record("a1.event.json", map[string]any{"id": "y", "conversation": "a1", "hook": "SubagentStart", "created": time.Now().Add(time.Hour)})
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
	if code, _, errs := run(t, "--restore", session, "another", "--project", p.Project); code != 1 || !strings.Contains(errs, "one id, or none") {
		t.Errorf("two sessions: exit %d, %s", code, errs)
	}
	record("restore/"+another+".event.json", map[string]any{"id": "x", "session": another, "created": time.Now().Add(2 * time.Hour)})
	if code, out, errs := run(t, "--restore", "--project", p.Project); code != 1 || !strings.Contains(out, "restored last here: "+another+"\n") ||
		!strings.Contains(errs, "no log of session "+another) {
		t.Errorf("0.5's record is the newest: exit %d, %s%s", code, out, errs)
	}
}

// TestCheckFindsARestoreAnEarlierVersionMade: up to 0.5 a session's transcripts were
// in a folder of its own, and its errors said that they were a restore's.
func TestCheckFindsARestoreAnEarlierVersionMade(t *testing.T) {
	p := fixture.New(t, 400)
	p.Setenv()
	log := filepath.Join(p.Folder, session+".jsonl")
	fixture.WriteLog(t, log, talk()...)
	document := prepared(t, p, log)
	pieces := restored(t, document)
	older := filepath.Join(p.Place(), "restore", session, "a-question_0a1b2c3d_transcript_parts-40.md")
	os.MkdirAll(filepath.Dir(older), 0o755)
	if err := os.Rename(document, older); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(filepath.Dir(older), "a-question_0a1b2c3d_transcript_all.md"), []byte("the whole record"), 0o644)
	os.WriteFile(filepath.Join(p.Place(), "errors.log"), []byte(session+" restore part 3, 2026-01-02T11:00:00Z\nx\n\n"+session+
		" restore prepare, 2026-01-02T11:00:00Z\ny\n\n"+session+" part 4, 2026-01-02T11:00:00Z\nz\n\n"+session+
		" render, 2026-01-02T11:00:00Z\nw\n\nanother restore part 3, 2026-01-02T11:00:00Z\nv\n\n"), 0o644)
	wants(t, checkRestoreOf(t, p, append(talk(), compacted(restoredAs(pieces))...)...), "whole: true",
		"joined parts equal a transcript: "+filepath.Base(older)+"\n", "pipefall errors for it: 4 (")
}
