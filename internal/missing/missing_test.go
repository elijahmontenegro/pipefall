package missing

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/printed"
	"github.com/elijahmontenegro/pipefall/internal/release"
	"github.com/elijahmontenegro/pipefall/internal/sent"
)

// made is a project with a transcript of n parts written in pipefall's state,
// and its pieces.
func made(t *testing.T, n int) (*fixture.Project, string, []string) {
	t.Helper()
	p := fixture.New(t, 0)
	p.Setenv()
	var b strings.Builder
	for k := range n {
		if k > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "part %d %s", k+1, strings.Repeat("x", parts.Cap-20))
	}
	path := filepath.Join(p.Data, "a-transcript.md")
	os.MkdirAll(p.Data, 0o755)
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	pieces := parts.Cut(b.String())
	if len(pieces) != n {
		t.Fatalf("%d pieces, not %d", len(pieces), n)
	}
	return p, path, pieces
}

// handed is a handover's parts as Claude Code records them, numbered as
// given, in the order given.
func handed(pieces []string, numbers ...int) []map[string]any {
	var commands, texts []string
	for _, n := range numbers {
		commands = append(commands, fixture.HandoverCommand(n, parts.Count))
		texts = append(texts, pieces[n-1])
	}
	return fixture.Hooked("SubagentStart", "builder", commands, texts)
}

// noteHandover notes a handover to agent id made ago.
func noteHandover(t *testing.T, p *fixture.Project, id, transcript string, ago time.Duration) {
	t.Helper()
	if err := Note(Noted{Kind: logs.HandoverKind, Name: id, Key: id, Folder: p.Folder, Transcript: transcript,
		Made: time.Now().Add(-ago)}); err != nil {
		t.Fatal(err)
	}
}

// sentence is what the person is told of one transcript: for whom, what it was given at,
// how it went wrong, and the transcript.
func sentence(who, what string, made time.Time, wrong, transcript string) string {
	return fmt.Sprintf("When %s %s at %s, %s (the whole transcript is at %s).", who, what, made.Local().Format("15:04 on 2 January"), wrong, transcript)
}

const one = "pipefall: a transcript didn't go in as it should. "

func TestAWholeHandoverIsToldNothing(t *testing.T) {
	p, path, pieces := made(t, 4)
	noteHandover(t, p, "whole", path, 0)
	p.Agent("whole", "builder", true, nil, 0, handed(pieces, 1, 2, 3, 4)...)
	if found := checked(time.Now()); len(found) != 0 || Pending() {
		t.Errorf("found %+v, a note left: %v", found, Pending())
	}
}

func TestAPartMissingOrOutOfOrderIsTold(t *testing.T) {
	p, path, pieces := made(t, 5)
	noteHandover(t, p, "gap", path, 0)
	p.Agent("gap", "builder", true, nil, 0, handed(pieces, 1, 2, 4, 5)...)
	noteHandover(t, p, "swapped", path, 0)
	p.Agent("swapped", "builder", true, nil, 0, handed(pieces, 1, 3, 2, 4, 5)...)
	now := time.Now()
	line := Line(checked(now))
	want := "pipefall: 2 transcripts didn't go in as they should. " +
		sentence("agent gap (builder)", "started", now, "part 3 of its transcript didn't go in", path) + " " +
		sentence("agent swapped (builder)", "started", now, "the parts of its transcript went in out of order", path)
	if line != want || strings.Contains(line, "\n") || Pending() {
		t.Errorf("told %q, not %q; a note left: %v", line, want, Pending())
	}
}

// TestANoteWaitsForTheRecord: an insertion Claude Code has not recorded yet
// waits; once the session went on without it, and the note has settled, none
// of its parts went in; a note too old is dropped.
func TestANoteWaitsForTheRecord(t *testing.T) {
	p, path, _ := made(t, 3)
	noteHandover(t, p, "soon", path, time.Minute)
	if found := checked(time.Now()); len(found) != 0 || !Pending() {
		t.Fatalf("a note with nothing recorded yet: %+v, kept %v", found, Pending())
	}
	p.Agent("soon", "builder", true, nil, 0)
	if found := checked(time.Now()); len(found) != 0 || !Pending() {
		t.Fatalf("a young note: %+v, kept %v", found, Pending())
	}
	found := checked(time.Now().Add(Settle))
	if line := Line(found); line != one+sentence("agent soon (builder)", "started", time.Now().Add(-time.Minute), "none of its transcript went in", path) {
		t.Errorf("%q", line)
	}
	noteHandover(t, p, "old", path, Drop+time.Hour)
	if found := checked(time.Now()); len(found) != 0 || Pending() {
		t.Errorf("an old note: %+v, kept %v", found, Pending())
	}
}

// TestARestoresMissingPartsAreTold: a session's, and an agent's, by the id that
// `pipefall check` takes.
func TestARestoresMissingPartsAreTold(t *testing.T) {
	p, path, pieces := made(t, 5)
	for name, log := range map[string]string{"0a1b2c3d": filepath.Join(p.Folder, "0a1b2c3d-0000-4000-8000-000000000009.jsonl"),
		"a1": filepath.Join(p.Session, "subagents", "workflows", "wf_one", "agent-a1.jsonl")} {
		before := []map[string]any{{"type": "user", "cwd": p.Real, "message": map[string]any{"role": "user", "content": "a question"}}}
		fixture.WriteLog(t, log, before...)
		info, _ := os.Stat(log)
		if err := Note(Noted{Kind: logs.RestoreKind, Name: name, Key: name + "-1", Log: log, Offset: info.Size(), Transcript: path}); err != nil {
			t.Fatal(err)
		}
		var commands, texts []string
		for _, n := range []int{1, 3, 4} {
			commands = append(commands, fixture.RestoreCommand(n, parts.Count))
			texts = append(texts, pieces[n-1])
		}
		fixture.WriteLog(t, log, append(before, fixture.Hooked("SessionStart", "compact", commands, texts)...)...)
		who := "session " + name + " (the project)"
		if name == "a1" {
			os.WriteFile(strings.TrimSuffix(log, ".jsonl")+".meta.json", []byte(`{"agentType": "builder"}`), 0o644)
			who = "agent a1 (builder, the project)"
		}
		want := one + sentence(who, "was compacted", time.Now(), "parts 2 and 5 of its transcript didn't go in", path)
		if line := Line(checked(time.Now())); line != want {
			t.Errorf("%q, not %q", line, want)
		}
	}
}

// TestALabelledInsertionIsToldNothing: where Claude Code records each hook's
// command as "command hook N", a handover and a restore that went in whole
// are known by pipefall's record of what its parts printed (their pieces
// don't open as a transcript, so nothing else could know them), and nothing
// is told, though the notes have settled.
func TestALabelledInsertionIsToldNothing(t *testing.T) {
	p, path, pieces := made(t, 4)
	const sid = "0a1b2c3d-0000-4000-8000-000000000008"
	for k, piece := range pieces {
		for _, n := range []struct{ name, kind, event string }{{"quiet", logs.HandoverKind, "SubagentStart"}, {sid, logs.RestoreKind, "SessionStart"}} {
			if err := printed.Note(n.name, printed.Print{Kind: n.kind, Event: n.event, Part: k + 1, Parts: parts.Count}, piece); err != nil {
				t.Fatal(err)
			}
		}
	}
	noteHandover(t, p, "quiet", path, 0)
	p.Agent("quiet", "builder", true, nil, 0, fixture.Labelled(handed(pieces, 1, 2, 3, 4), "quiet", "session-1")...)
	log := filepath.Join(p.Folder, sid+".jsonl")
	before := []map[string]any{{"type": "user", "message": map[string]any{"role": "user", "content": "a question"}}}
	fixture.WriteLog(t, log, before...)
	info, _ := os.Stat(log)
	if err := Note(Noted{Kind: logs.RestoreKind, Name: "0a1b2c3d", Key: "0a1b2c3d-8", Log: log, Offset: info.Size(), Transcript: path}); err != nil {
		t.Fatal(err)
	}
	var commands []string
	for n := range pieces {
		commands = append(commands, fixture.RestoreCommand(n+1, parts.Count))
	}
	restored := fixture.Labelled(fixture.Hooked("SessionStart", "compact", commands, pieces), "", sid)
	fixture.WriteLog(t, log, append(append(before, restored...), before...)...)
	if found := checked(time.Now().Add(Settle)); len(found) != 0 || Pending() {
		t.Errorf("told %q, a note left: %v", Line(found), Pending())
	}
}

// restores writes a session's log with a restore for each of given, an hour apart, the
// last one now, as an interactive session records them ("command hook N"), and notes each.
// Of a restore's pieces, those in lost never went in.
func restores(t *testing.T, p *fixture.Project, session string, lost []int, given ...[]string) (transcripts []string, at []time.Time) {
	t.Helper()
	log := filepath.Join(p.Folder, session+".jsonl")
	records := []map[string]any{{"type": "user", "message": map[string]any{"role": "user", "content": "a question"}}}
	for i, pieces := range given {
		when := time.Now().Add(time.Duration(i+1-len(given)) * time.Hour)
		transcript := filepath.Join(p.Data, fmt.Sprintf("%s-%d.md", session, i))
		if err := os.WriteFile(transcript, []byte(strings.Join(pieces, "\n")), 0o644); err != nil {
			t.Fatal(err)
		}
		fixture.WriteLog(t, log, records...)
		info, _ := os.Stat(log)
		if err := Note(Noted{Kind: logs.RestoreKind, Name: session, Key: fmt.Sprint(session, "-", i), Log: log, Offset: info.Size(), Transcript: transcript, Made: when}); err != nil {
			t.Fatal(err)
		}
		var texts []string
		for k, piece := range pieces {
			if i == 0 && slices.Contains(lost, k+1) {
				continue
			}
			texts = append(texts, piece)
			if err := printed.Note(session, printed.Print{Kind: logs.RestoreKind, Event: "SessionStart", Part: k + 1, Parts: parts.Count,
				At: when.Add(time.Duration(k-len(pieces)) * 250 * time.Millisecond)}, piece); err != nil {
				t.Fatal(err)
			}
		}
		for _, r := range fixture.Labelled(fixture.Restored(parts.Count, texts...), "", session) {
			r["timestamp"] = when.UTC().Format(time.RFC3339Nano)
			records = append(records, r)
		}
		transcripts, at = append(transcripts, transcript), append(at, when)
	}
	fixture.WriteLog(t, log, records...)
	return transcripts, at
}

// TestASessionRestoredAgainBeforeTheCheck: a session that was compacted twice before
// another started was given most of the first transcript again in the second, in pieces
// that are other parts of it. Nothing is told where both are whole, and what is missing
// from the first is told by its own numbers. (On 2026-12-22 two that were whole were told
// to be out of order: their numbers were read from the restore after them.)
func TestASessionRestoredAgainBeforeTheCheck(t *testing.T) {
	p, _, first := made(t, 5)
	second := []string{first[0], first[3], first[4], "the work since then"}
	restores(t, p, "whole", nil, first, second)
	if found := checked(time.Now()); len(found) != 0 || Pending() {
		t.Errorf("both whole: told %q, a note left: %v", Line(found), Pending())
	}
	transcripts, at := restores(t, p, "gap", []int{2}, first, second)
	want := one + sentence("session gap", "was compacted", at[0], "part 2 of its transcript didn't go in", transcripts[0])
	if line := Line(checked(time.Now())); line != want {
		t.Errorf("told %q, not %q", line, want)
	}
}

// TestTwoPartsWithTheSameTextAreInOrder: pipefall's record can't tell two such parts from
// each other, and the transcript can.
func TestTwoPartsWithTheSameTextAreInOrder(t *testing.T) {
	p, _, pieces := made(t, 4)
	restores(t, p, "twins", nil, []string{pieces[0], pieces[1], pieces[1], pieces[3]})
	if found := checked(time.Now()); len(found) != 0 || Pending() {
		t.Errorf("told %q, a note left: %v", Line(found), Pending())
	}
}

// TestANewerVersionsNoteIsLeftToIt: an older program, as the plugin's can be, checks
// nothing a newer one put in, and leaves the note for that version or one after it.
func TestANewerVersionsNoteIsLeftToIt(t *testing.T) {
	p, path, pieces := made(t, 3)
	was := release.Version
	t.Cleanup(func() { release.Version = was })
	for _, checks := range []string{"0.8.0", "0.8.1"} {
		release.Version = "0.8.0"
		noteHandover(t, p, "newer", path, 0)
		p.Agent("newer", "builder", true, nil, 0, handed(pieces, 1, 3)...)
		for _, older := range []string{"0.7.1", "dev"} {
			release.Version = older
			if found := checked(time.Now()); len(found) != 0 || Pending() {
				t.Errorf("%s judged what 0.8.0 put in: %q, waiting for it: %v", older, Line(found), Pending())
			}
		}
		release.Version = checks
		if waits, found := Pending(), checked(time.Now()); !waits || len(found) != 1 || Pending() {
			t.Errorf("%s: waiting %v, found %+v, a note left: %v", checks, waits, found, Pending())
		}
	}
}

// TestNotesOfVersionsUpTo070: they lie in another folder and name no version. This one
// checks them too, and leaves none of its own there, where every one of those would judge
// it.
func TestNotesOfVersionsUpTo070(t *testing.T) {
	p, path, pieces := made(t, 3)
	data, _ := json.Marshal(map[string]any{"kind": logs.HandoverKind, "name": "earlier", "key": "earlier", "folder": p.Folder, "transcript": path, "made": time.Now()})
	os.MkdirAll(before(), 0o755)
	os.WriteFile(filepath.Join(before(), "handover-earlier.json"), data, 0o644)
	p.Agent("earlier", "builder", true, nil, 0, handed(pieces, 1, 2)...)
	if waits, found := Pending(), checked(time.Now()); !waits || len(found) != 1 || fmt.Sprint(found[0].Missing) != "[3]" {
		t.Errorf("waiting %v, found %+v", waits, found)
	}
	noteHandover(t, p, "own", path, 0)
	if entries, _ := os.ReadDir(before()); len(entries) != 0 {
		t.Errorf("%d notes where versions up to 0.7.0 look", len(entries))
	}
}

// TestANoteBeingWrittenWaits: a session's start can come upon a note that a part of
// another is just writing. It stays; one still unreadable once it has settled goes.
func TestANoteBeingWrittenWaits(t *testing.T) {
	made(t, 1)
	os.MkdirAll(Folder(), 0o755)
	os.WriteFile(filepath.Join(Folder(), "restore-s-1.json"), nil, 0o644)
	if found := checked(time.Now()); len(found) != 0 || !Pending() {
		t.Errorf("found %+v, kept %v", found, Pending())
	}
	if found := checked(time.Now().Add(Settle + time.Minute)); len(found) != 0 || Pending() {
		t.Errorf("once settled: found %+v, kept %v", found, Pending())
	}
}

// TestANoteIsWrittenOnce: every part of a handover notes it; the first to
// write the note does.
func TestANoteIsWrittenOnce(t *testing.T) {
	p, path, _ := made(t, 2)
	noteHandover(t, p, "once", path, 0)
	if err := Note(Noted{Kind: logs.HandoverKind, Name: "once", Key: "once", Transcript: "elsewhere"}); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(Folder())
	data, _ := os.ReadFile(filepath.Join(Folder(), "handover-once.json"))
	if len(entries) != 1 || !strings.Contains(string(data), "a-transcript.md") {
		t.Errorf("%d notes: %s", len(entries), data)
	}
}

func TestPartsAreNamedAsAPersonSaysThem(t *testing.T) {
	for list, want := range map[string]string{"3": "part 3", "3 7": "parts 3 and 7", "3 7 9": "parts 3, 7 and 9"} {
		var n []int
		for _, f := range strings.Fields(list) {
			var k int
			fmt.Sscan(f, &k)
			n = append(n, k)
		}
		if got := numbers(n); got != want {
			t.Errorf("%v: %q", n, got)
		}
	}
}

// checked is what Check found, its line on the join aside.
func checked(now time.Time) []Found {
	found, _ := Check(now)
	return found
}

// TestAJoinSeenOtherwiseIsToldAndLearned: the request record shows Claude
// Code joining the parts with nothing, where they were cut for one line end:
// what the model was sent is not the transcript, which is told, and the join
// seen is kept for the parts to come, which is told too.
func TestAJoinSeenOtherwiseIsToldAndLearned(t *testing.T) {
	p, path, pieces := made(t, 3)
	noteHandover(t, p, "joined", path, 0)
	request := map[string]any{"type": "api-request-blob", "hash": "h", "message": map[string]any{"role": "user",
		"content": []any{map[string]any{"type": "text", "text": "SubagentStart hook additional context: " + strings.Join(pieces, "") + "\n\nnext"}}}}
	p.Agent("joined", "builder", true, nil, 0, append(handed(pieces, 1, 2, 3), request)...)
	found, changed := Check(time.Now())
	if len(found) != 1 || found[0].Differs != len(pieces[0]) {
		t.Fatalf("found %+v", found)
	}
	if line := Line(found); line != one+sentence("agent joined (builder)", "started", time.Now(), "what went in isn't exactly its transcript", path) {
		t.Errorf("%q", line)
	}
	if changed != `pipefall: Claude Code now joins hooks' texts with "", not "\n"; the next handovers and restores are cut for it.` || sent.Joiner() != "" {
		t.Errorf("%q, the join kept %q", changed, sent.Joiner())
	}
}

// TestAReminderTagIsToldNothing: a transcript that names Claude Code's reminder tag, in
// its first part and in a later one, went in as it is, though Claude Code writes the
// bracket of each its own way. A difference beside one is told.
func TestAReminderTagIsToldNothing(t *testing.T) {
	p, path, _ := made(t, 3)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const open, shut = "<system-reminder>", "</system-reminder>"
	text := strings.Replace(string(data), "part 1 "+strings.Repeat("x", len(open)), "part 1 "+open, 1)
	text = strings.Replace(text, "part 3 "+strings.Repeat("x", len(shut)), "part 3 "+shut, 1)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	pieces := parts.Cut(text)
	wrote := strings.NewReplacer(open, "&lt;system-reminder>", shut, "&lt;/system-reminder>").Replace(text)
	for id, model := range map[string]string{"tagged": wrote, "changed": strings.Replace(wrote, "/system-reminder>x", "/system-reminder>y", 1)} {
		noteHandover(t, p, id, path, 0)
		request := map[string]any{"type": "api-request-blob", "hash": "h", "message": map[string]any{"role": "user",
			"content": []any{map[string]any{"type": "text", "text": "SubagentStart hook additional context: " + model + "\n\nnext"}}}}
		p.Agent(id, "builder", true, nil, 0, append(handed(pieces, 1, 2, 3), request)...)
	}
	found, changed := Check(time.Now())
	if line := Line(found); line != one+sentence("agent changed (builder)", "started", time.Now(), "what went in isn't exactly its transcript", path) || changed != "" {
		t.Errorf("told %q and %q", line, changed)
	}
}

// TestAnotherHooksTextIsToldNothing: what another hook printed can go in before
// pipefall's parts, which are whole after it.
func TestAnotherHooksTextIsToldNothing(t *testing.T) {
	p, path, pieces := made(t, 3)
	noteHandover(t, p, "beside", path, 0)
	commands, texts := []string{"C:/work/hooks/remind.cmd"}, []string{"Remember the tests."}
	for k := range pieces {
		commands, texts = append(commands, fixture.HandoverCommand(k+1, parts.Count)), append(texts, pieces[k])
	}
	request := map[string]any{"type": "api-request-blob", "hash": "h", "message": map[string]any{"role": "user",
		"content": []any{map[string]any{"type": "text", "text": "SubagentStart hook additional context: " + strings.Join(texts, "\n") + "\n\nnext"}}}}
	p.Agent("beside", "builder", true, nil, 0, append(fixture.Hooked("SubagentStart", "builder", commands, texts), request)...)
	if found, changed := Check(time.Now()); Line(found) != "" || changed != "" || Pending() {
		t.Errorf("told %q and %q, a note left: %v", Line(found), changed, Pending())
	}
}
