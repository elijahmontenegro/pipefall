package carry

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
)

// A session compacts, and its own work before that goes back into its context.

const sessionID = "0a1b2c3d-0000-4000-8000-000000000001"

// conversation is a session's records: turns of a question and a reply, then
// Claude Code's own reply at a compaction.
func conversation(entrypoint string, turns int) []map[string]any {
	var records []map[string]any
	for n := range turns {
		records = append(records,
			map[string]any{"type": "user", "entrypoint": entrypoint, "sessionId": sessionID,
				"message": map[string]any{"role": "user", "content": fmt.Sprintf("question %d", n)}},
			map[string]any{"type": "assistant", "entrypoint": entrypoint, "sessionId": sessionID,
				"message": map[string]any{"role": "assistant", "model": "test-model",
					"content": []any{map[string]any{"type": "text", "text": fmt.Sprintf("answer %d", n)}}}})
	}
	return append(records, map[string]any{"type": "assistant", "entrypoint": entrypoint, "sessionId": sessionID,
		"message": map[string]any{"role": "assistant", "model": "<synthetic>", "content": []any{},
			"usage": map[string]any{"input_tokens": 0, "output_tokens": 0}}})
}

// sessionLog writes the session's log: a conversation, then the records given.
func sessionLog(t *testing.T, p *fixture.Project, entrypoint string, extra ...map[string]any) string {
	t.Helper()
	log := filepath.Join(p.Folder, sessionID+".jsonl")
	fixture.WriteLog(t, log, append(conversation(entrypoint, 3), extra...)...)
	return log
}

// appended writes lines at the end of a log, as they are.
func appended(t *testing.T, log string, lines ...string) {
	t.Helper()
	f, err := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
		t.Fatal(err)
	}
}

// compacted appends a compaction's boundary to the session's log, as Claude Code
// writes it.
func compacted(t *testing.T, log string) {
	t.Helper()
	appended(t, log, `{"type":"system","subtype":"compact_boundary","content":"Conversation compacted",`+
		`"compactMetadata":{"trigger":"auto","preTokens":900000}}`)
}

// wentOn appends an exchange to the session's log: it went on.
func wentOn(t *testing.T, log string) {
	t.Helper()
	appended(t, log, `{"type":"user","message":{"role":"user","content":"another question"}}`,
		`{"type":"assistant","message":{"role":"assistant","model":"test-model","content":[{"type":"text","text":"another answer"}]}}`)
}

func preCompact(log string) []byte {
	event, _ := json.Marshal(map[string]string{"hook_event_name": "PreCompact", "session_id": sessionID,
		"transcript_path": log, "cwd": filepath.Dir(log), "trigger": "manual", "custom_instructions": ""})
	return event
}

func sessionStart(log, source string) []byte {
	event, _ := json.Marshal(map[string]string{"hook_event_name": "SessionStart", "session_id": sessionID,
		"transcript_path": log, "cwd": filepath.Dir(log), "source": source})
	return event
}

// prepare runs the PreCompact hook to its end; it must print nothing.
func prepare(t *testing.T, p *fixture.Project, log string, env ...string) {
	t.Helper()
	out, err := command(t, p, preCompact(log), env, "restore", "prepare").Output()
	if err != nil || len(out) > 0 {
		t.Fatalf("prepare: %v, printed %q", err, out)
	}
}

// compact runs every part of the hook after a compaction at once.
func compact(t *testing.T, p *fixture.Project, log string, count int, env ...string) map[int]finished {
	t.Helper()
	return launch(t, p, "restore", sessionStart(log, "compact"), count, upTo(count), env...)
}

// restored is what each part put back, for those that did.
func restored(t *testing.T, done map[int]finished) map[int]string {
	t.Helper()
	return said(t, done, "SessionStart")
}

// document is the transcript of the session's newest event.
func document(t *testing.T, p *fixture.Project) string {
	t.Helper()
	return string(must(os.ReadFile(renderedOf(t, p, sessionID).Transcript)))
}

func TestPrepareThenEveryPartInOrder(t *testing.T) {
	p := fixture.New(t, 1200)
	log := sessionLog(t, p, "cli")
	size := int64(len(must(os.ReadFile(log))))
	prepare(t, p, log)

	ev := recordOf(t, p, sessionID)
	if ev.Size != size || ev.Maker != "" || ev.Log != log || ev.Hook != "SessionStart" {
		t.Errorf("the event: %+v", ev)
	}
	document := document(t, p)
	if !strings.Contains(document, "It is the session log `"+log+"` rendered.") || ev.Transcript != renderedOf(t, p, sessionID).Transcript {
		t.Error("the document does not name the session's own log, or the event another document")
	}
	whole := leftBehind(t, p, "*_transcript_all.md")
	if len(whole) != 1 || !strings.Contains(string(must(os.ReadFile(whole[0]))), "`"+log+"`") {
		t.Errorf("the whole record: %v", whole)
	}
	if got := p.Renders(); !slices.Equal(got, []string{renderOf(sessionID + ".jsonl")}) {
		t.Errorf("renders: %v", got)
	}

	done := compact(t, p, log, parts.Count)
	texts := restored(t, done)
	pieces := parts.Cut(document)
	if len(pieces) < 10 {
		t.Fatalf("the document should need many parts, it needs %d", len(pieces))
	}
	if got := keys(texts); !slices.Equal(got, upTo(len(pieces))) {
		t.Fatalf("parts inserted: %v of %d; errors.log:\n%s", got, len(pieces), errorsLogged(p))
	}
	exactly(t, document, texts, upTo(len(pieces)))
	if !inOrder(t, p, sessionID, upTo(len(pieces))) {
		t.Error("each part must finish after the one before it")
	}
	observe(t, p, sessionID, done, upTo(len(pieces)))
	if v := verdictOf(t, p, sessionID); v.Is != Ready || v.Compactions != 0 {
		t.Errorf("the verdict: %+v", v)
	}
	if left := leftBehind(t, p, "*.pid", "*.lock", "*.making", "*.tmp"); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
	// Each part noted what it printed into the session, for pipefall to know
	// its own texts whatever Claude Code records of the hooks.
	p.Setenv()
	var book printed.Book
	for part, text := range texts {
		if found, ok := book.Find([]string{sessionID}, "SessionStart", text); !ok || found.Part != part || found.Kind != logs.RestoreKind || found.Parts < len(pieces) {
			t.Errorf("part %d: pipefall's record has %+v, %v", part, found, ok)
		}
	}

	// A part that starts once the restore is done adds nothing, and renders
	// nothing.
	if texts := restored(t, compact(t, p, log, 1)); len(texts) > 0 {
		t.Errorf("a late part inserted %v", keys(texts))
	}
	if got := p.Renders(); len(got) != 1 {
		t.Errorf("renders: %v", got)
	}
	if logged := errorsLogged(p); logged != "" {
		t.Errorf("errors.log: %s", logged)
	}
}

// TestALatePartIsThisCompactionsHoweverLate: a part that starts more than
// Together after the others, once their restore is done, inserts nothing and
// renders nothing: until Claude Code writes this compaction's boundary, which
// it does once every SessionStart hook has returned, no part is a later
// compaction's. Once the boundary is there, a compaction with no event of its
// own is a new one, and renders and inserts.
func TestALatePartIsThisCompactionsHoweverLate(t *testing.T) {
	p := fixture.New(t, 400)
	p.Set("PIPEFALL_TEST_TOGETHER", "3s")
	log := sessionLog(t, p, "cli")
	prepare(t, p, log)
	began := time.Now()
	if texts := restored(t, compact(t, p, log, 8)); len(texts) == 0 {
		t.Fatal("the restore inserted nothing")
	}
	time.Sleep(time.Until(began.Add(4 * time.Second)))
	if texts := restored(t, compact(t, p, log, 8)); len(texts) > 0 {
		t.Errorf("parts started %s after the others inserted %v", time.Since(began).Round(time.Second), keys(texts))
	}
	if got := p.Renders(); len(got) != 1 {
		t.Errorf("renders: %v", got)
	}

	compacted(t, log)
	done := compact(t, p, log, 8)
	if texts := restored(t, done); len(texts) == 0 {
		t.Error("the next compaction, with no event of its own, inserted nothing")
	}
	if got, ev := p.Renders(), recordOf(t, p, sessionID); len(got) != 2 || ev.Maker == "" {
		t.Errorf("renders: %v, the event %+v", got, ev)
	}
}

// TestABoundaryWrittenBeforeTheHooksIsThisCompactions: were Claude Code to
// write a compaction's boundary before its SessionStart hooks, the parts
// would count it when they write the event's verdict, and a late part would find
// the same count; the next compaction's boundary is one more.
func TestABoundaryWrittenBeforeTheHooksIsThisCompactions(t *testing.T) {
	p := fixture.New(t, 400)
	log := sessionLog(t, p, "cli")
	prepare(t, p, log)
	compacted(t, log)
	if texts := restored(t, compact(t, p, log, 8)); len(texts) == 0 {
		t.Fatal("the restore inserted nothing")
	}
	if v := verdictOf(t, p, sessionID); v.Compactions != 1 {
		t.Errorf("the verdict counts %d compactions after the event, not 1", v.Compactions)
	}
	if texts := restored(t, compact(t, p, log, 8)); len(texts) > 0 {
		t.Errorf("a late part inserted %v", keys(texts))
	}
	compacted(t, log)
	if texts := restored(t, compact(t, p, log, 8)); len(texts) == 0 {
		t.Error("the next compaction inserted nothing")
	}
	if got := p.Renders(); len(got) != 2 {
		t.Errorf("renders: %v", got)
	}
}

// TestWithNoEventOnePartStartsTheRender: when PreCompact did not run, one part
// starts a render, which the others wait for. The record's lines hold
// characters beyond ASCII, which the parts escape.
func TestWithNoEventOnePartStartsTheRender(t *testing.T) {
	p := fixture.New(t, 400)
	p.Set("PIPEFALL_TEST_LINE", strings.Repeat("\U0001F600", 30)+" said, with \U000000E9 and \U00006F22\U00005B57")
	log := sessionLog(t, p, "cli")
	done := compact(t, p, log, parts.Count)
	texts := restored(t, done)
	document := document(t, p)
	pieces := parts.Cut(document)
	if got := keys(texts); len(pieces) < 3 || !slices.Equal(got, upTo(len(pieces))) {
		t.Fatalf("parts inserted: %v of %d", got, len(pieces))
	}
	exactly(t, document, texts, upTo(len(pieces)))
	if !inOrder(t, p, sessionID, upTo(len(pieces))) {
		t.Error("each part must finish after the one before it")
	}
	observe(t, p, sessionID, done, upTo(len(pieces)))
	if got, ev := p.Renders(), recordOf(t, p, sessionID); len(got) != 1 || ev.Maker == "" {
		t.Errorf("renders: %v, the event %+v", got, ev)
	}
}

// TestPastTheDeadlineTheFirstPartSaysWhereTheTranscriptWillBe: the first part
// inserts one line, the others nothing, and the render goes on. One part finds
// that the deadline has passed, and every part does what it wrote: none waits its
// turn, as the parts' own notes show, nor starts a render of its own.
func TestPastTheDeadlineTheFirstPartSaysWhereTheTranscriptWillBe(t *testing.T) {
	p := fixture.New(t, 400)
	release := p.Hold()
	log := sessionLog(t, p, "cli")
	preparing := command(t, p, preCompact(log), nil, "restore", "prepare")
	first := begun(t, p, sessionID, func() {
		if err := preparing.Start(); err != nil {
			t.Fatal(err)
		}
	})
	began := time.Now()
	done := compact(t, p, log, 16, "PIPEFALL_TEST_DEADLINE=2s")
	texts := restored(t, done)
	if got := keys(texts); !slices.Equal(got, []int{1}) {
		t.Fatalf("parts inserted: %v", got)
	}
	if !strings.HasPrefix(texts[1], parts.Late+" ") || !strings.Contains(texts[1], " to "+first.Transcript+": ") ||
		filepath.Dir(first.Transcript) != p.Place() {
		t.Errorf("the first part: %q", texts[1])
	}
	v := verdictOf(t, p, sessionID)
	if v.Is != Late {
		t.Errorf("the verdict: %+v", v)
	}
	if held := v.At.Sub(began); held < 2*time.Second {
		t.Errorf("part %d gave up %s after the parts were launched, with a deadline of 2 s", v.Part, held)
	}
	for part := range done {
		if waited(p, sessionID, part) {
			t.Errorf("part %d waited its turn", part)
		}
	}
	if now := recordOf(t, p, sessionID); now.ID != first.ID {
		t.Errorf("a part started a render of its own, %s, beside %s; errors.log:\n%s", now.ID, first.ID, errorsLogged(p))
	}
	release()
	if err := preparing.Wait(); err != nil {
		t.Fatal(err)
	}
	if !fileExists(first.Transcript) || len(leftBehind(t, p, "*_transcript_all.md")) != 1 {
		t.Error("the render did not go on to its end")
	}
	// A part that starts now does what the others did.
	if texts := restored(t, launch(t, p, "restore", sessionStart(log, "compact"), 16, []int{1, 2})); len(texts) > 0 {
		t.Errorf("once the transcript was there, parts %v went in", keys(texts))
	}
}

// TestWhatIsNotForTheRestoreIsLeftAlone: turned off, a session that is not
// interactive, another start, or an agent that compacted, however the event names
// it.
func TestWhatIsNotForTheRestoreIsLeftAlone(t *testing.T) {
	for _, c := range []struct {
		name, entrypoint, source string
		env                      []string
		agent                    string
	}{
		{"turned off", "cli", "compact", []string{"PIPEFALL_RESTORE=off"}, ""},
		{"turned off in other words", "cli", "compact", []string{"PIPEFALL_RESTORE=False"}, ""},
		{"claude -p", "sdk-cli", "compact", nil, ""},
		{"the SDK", "sdk-ts", "compact", nil, ""},
		{"a session's start", "cli", "startup", nil, ""},
		{"an agent, by its log", "cli", "compact", nil, "log"},
		{"an agent, by its id", "cli", "compact", nil, "id"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := fixture.New(t, 400)
			log := sessionLog(t, p, c.entrypoint)
			before, after := preCompact(log), sessionStart(log, c.source)
			if c.agent != "" {
				own := filepath.Join(p.Session, "subagents", "agent-a1.jsonl")
				fixture.WriteLog(t, own, conversation("cli", 2)...)
				name := func(event []byte) []byte {
					var e map[string]string
					json.Unmarshal(event, &e)
					if e["transcript_path"] = own; c.agent == "id" {
						e["transcript_path"], e["agent_id"] = filepath.Join(p.Folder, "session-1.jsonl"), "a1"
					}
					return must(json.Marshal(e))
				}
				before, after = name(before), name(after)
			}
			if c.source == "compact" {
				if out, err := command(t, p, before, c.env, "restore", "prepare").Output(); err != nil || len(out) > 0 {
					t.Fatalf("prepare: %v, printed %q", err, out)
				}
			}
			if texts := restored(t, launch(t, p, "restore", after, 4, upTo(4), c.env...)); len(texts) > 0 {
				t.Errorf("inserted %v", keys(texts))
			}
			if found := leftBehind(t, p, "*"); len(found) > 0 {
				t.Errorf("made %v", found)
			}
		})
	}
}

// earlier leaves an event of the session's whose render has ended, as a
// compaction before left it.
func earlier(t *testing.T, p *fixture.Project, log string, ago time.Duration) (r *run, ev Event) {
	t.Helper()
	stale := filepath.Join(p.Place(), "stale.md")
	if err := os.MkdirAll(p.Place(), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(stale, []byte("# A stale record\n"), 0o644)
	r = placed(p, sessionID)
	info := must(os.Stat(log))
	ev = Event{ID: "20260101T000000Z-00000000", Conversation: Conversation{Name: sessionID, Log: log, Folder: p.Folder},
		Hook: "SessionStart", Parts: parts.Count, Size: info.Size(), Owner: deadProcess(t).String(), Created: time.Now().Add(-ago).UTC()}
	if err := r.put(ev); err != nil {
		t.Fatal(err)
	}
	if err := r.finish(ev, Rendered{Transcript: stale, Joiner: parts.Joiner}); err != nil {
		t.Fatal(err)
	}
	return r, ev
}

// TestAStaleEventIsIgnored: an event the session went on after, as one of a
// compaction that was called off, or one an earlier compaction's parts ruled on,
// is not waited for: the parts render anew. An event is not stale for its age: a
// compaction can take as long as it does.
func TestAStaleEventIsIgnored(t *testing.T) {
	for _, c := range []struct {
		name  string
		since func(*testing.T, *run, Event, string)
		stale bool
	}{
		{"the session went on after it", func(t *testing.T, r *run, ev Event, log string) { wentOn(t, log) }, true},
		{"ruled on by an earlier compaction's parts", func(t *testing.T, r *run, ev Event, log string) {
			r.ev = ev
			if err := r.rule(Verdict{Is: Ready}, nil); err != nil {
				t.Fatal(err)
			}
			compacted(t, log) // the earlier compaction's boundary, after its hooks
		}, true},
		{"nothing said since, though it is old", func(*testing.T, *run, Event, string) {}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := fixture.New(t, 400)
			log := sessionLog(t, p, "cli")
			r, ev := earlier(t, p, log, 40*time.Minute)
			c.since(t, r, ev, log)
			texts := restored(t, compact(t, p, log, parts.Count))
			renders, fresh := len(p.Renders()), recordOf(t, p, sessionID).ID != ev.ID
			if fresh != c.stale || (renders == 1) != c.stale {
				t.Errorf("rendered %d times, a new event: %v", renders, fresh)
			}
			if len(texts) == 0 || strings.Contains(texts[1], "A stale record") == c.stale {
				t.Errorf("inserted %v", keys(texts))
			}
		})
	}
}

// restoreRecords are what Claude Code records of an earlier restore: the
// SessionStart hooks' output, and the context they added, with another hook's
// context beside it, and as the model was given it.
func restoreRecords(words string) []map[string]any {
	part := words + "\n"
	stdout, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": "SessionStart", "additionalContext": part}})
	other := "another hook's context"
	return []map[string]any{
		{"type": "attachment", "entrypoint": "cli", "attachment": map[string]any{"type": "hook_success",
			"hookName": "SessionStart:compact", "hookEvent": "SessionStart", "toolUseID": "SessionStart",
			"content": "", "stdout": string(stdout), "stderr": "", "exitCode": 0, "durationMs": 100,
			"command": "pipefall restore --part 1 --parts 64"}},
		{"type": "attachment", "entrypoint": "cli", "attachment": map[string]any{"type": "hook_additional_context",
			"hookName": "SessionStart", "hookEvent": "SessionStart", "toolUseID": "SessionStart",
			"content": []any{other, part}},
			"renderedRole": "system", "rendered": []any{map[string]any{"content": "<system-reminder>\n" +
				"SessionStart hook additional context: " + other + "\n" + part + "\n</system-reminder>"}}},
	}
}

// TestTheRenderReadsTheLogAsFarAsTheEvent: the render reads the log as it
// stood when the event was recorded, though it has grown since, and only whole
// records: here a render a part started, with the size the part saw. An
// earlier restore is read as one.
func TestTheRenderReadsTheLogAsFarAsTheEvent(t *testing.T) {
	p := fixture.New(t, 0)
	log := sessionLog(t, p, "cli", restoreRecords("words from before")...)
	r := placed(p, sessionID)
	r.Conversation, r.hook = Conversation{Name: sessionID, Log: log, Folder: p.Folder}, "SessionStart"
	ev := must(r.create(parts.Count))
	appended(t, log, `{"type":"system","subtype":"compact_boundary"}`, `{"type":"user","mess`)
	ev.Size += 10 // in the middle of the record after
	os.MkdirAll(p.Place(), 0o755)
	if err := r.put(ev); err != nil {
		t.Fatal(err)
	}
	if out, err := command(t, p, nil, nil, "restore", "prepare", "--event", r.recorded()).Output(); err != nil || len(out) > 0 {
		t.Fatalf("prepare: %v, printed %q", err, out)
	}
	document := document(t, p)
	records := len(conversation("cli", 3)) + 2
	if !strings.Contains(document, fmt.Sprintf("record %d of the log (an earlier restore)\n", records)) ||
		strings.Contains(document, fmt.Sprintf("record %d of the log", records+1)) {
		t.Error("the render did not read the log as it stood, an earlier restore among its records")
	}
	if now := recordOf(t, p, sessionID); now.ID != ev.ID || now.Owner == ev.Owner {
		t.Errorf("the run that rendered did not take the event over: %+v", now)
	}
}

// TestPipefallsOwnRendererNeverNestsARestore renders a made-up log holding an
// earlier restore with pipefall's own renderer: in its place is one line,
// never its label or what it restored.
func TestPipefallsOwnRendererNeverNestsARestore(t *testing.T) {
	p := fixture.New(t, 0)
	p.Set("PIPEFALL_TEST_STANDIN", "")
	const words = "words restored before, zebra quartz seventeen"
	log := filepath.Join(p.Folder, sessionID+".jsonl")
	fixture.WriteLog(t, log, madeUpSession(p.Project, words)...)

	prepare(t, p, log)
	documents := append(leftBehind(t, p, "*_transcript_all.md"), renderedOf(t, p, sessionID).Transcript)
	if len(documents) != 2 {
		t.Fatalf("the documents: %v", documents)
	}
	for _, path := range documents {
		text := string(must(os.ReadFile(path)))
		if strings.Contains(text, words) {
			t.Errorf("%s holds the earlier restore", filepath.Base(path))
		}
		if n := strings.Count(text, "[inserted by the SessionStart hook] [the session's own record up to this compaction, "+
			"restored here by pipefall in 1 part, 1 line, is not repeated]"); n != 1 {
			t.Errorf("%s stands in for the restore %d times", filepath.Base(path), n)
		}
	}
	whole := string(must(os.ReadFile(documents[0])))
	for _, said := range []string{"seven apples", "three pears", "Ten pieces of fruit"} {
		if strings.Count(whole, said) != 1 {
			t.Errorf("the whole record holds %q %d times", said, strings.Count(whole, said))
		}
	}
	if text := string(must(os.ReadFile(documents[1]))); !strings.Contains(text, log) || !strings.Contains(text, "`"+documents[0]+"`") {
		t.Error("the document does not name the session's own log, or its whole record")
	}
}

// madeUpSession is a session's log as Claude Code writes one: a conversation,
// a compaction, an earlier restore after it, then more conversation.
func madeUpSession(project, words string) []map[string]any {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	parent := ""
	n := 0
	record := func(kind string, fields map[string]any) map[string]any {
		n++
		at = at.Add(time.Minute)
		uuid := fmt.Sprintf("00000000-0000-4000-8000-%012d", n)
		r := map[string]any{"parentUuid": nil, "isSidechain": false, "userType": "external", "cwd": project,
			"sessionId": sessionID, "version": "2.1.0", "gitBranch": "main", "entrypoint": "cli", "type": kind,
			"uuid": uuid, "timestamp": at.Format("2006-01-02T15:04:05.000Z")}
		if parent != "" {
			r["parentUuid"] = parent
		}
		parent = uuid
		for k, v := range fields {
			r[k] = v
		}
		return r
	}
	user := func(text string) map[string]any {
		return record("user", map[string]any{"message": map[string]any{"role": "user", "content": text}})
	}
	reply := func(text string) map[string]any {
		return record("assistant", map[string]any{"requestId": fmt.Sprintf("req_%d", n), "message": map[string]any{
			"id": fmt.Sprintf("msg_%d", n), "type": "message", "role": "assistant", "model": "test-model",
			"content": []any{map[string]any{"type": "text", "text": text}}, "stop_reason": "end_turn", "stop_sequence": nil,
			"usage": map[string]any{"input_tokens": 10, "cache_creation_input_tokens": 0, "cache_read_input_tokens": 40000, "output_tokens": 50}}})
	}
	records := []map[string]any{
		user("Please count the apples in the basket."),
		reply("There are seven apples in the basket."),
		user("And the pears?"),
		reply("There are three pears."),
	}
	records = append(records, record("system", map[string]any{"subtype": "compact_boundary", "content": "Conversation compacted",
		"isMeta": false, "level": "info", "logicalParentUuid": parent, "compactMetadata": map[string]any{"trigger": "manual", "preTokens": 40060}}))
	records = append(records, record("user", map[string]any{"isCompactSummary": true, "isVisibleInTranscriptOnly": true,
		"message": map[string]any{"role": "user", "content": "This session is being continued from a previous conversation. Summary: fruit was counted."}}))
	for _, r := range restoreRecords(words) {
		delete(r, "type")
		delete(r, "entrypoint")
		records = append(records, record("attachment", r))
	}
	return append(records,
		user("How many pieces of fruit in all?"),
		reply("Ten pieces of fruit in all."))
}
