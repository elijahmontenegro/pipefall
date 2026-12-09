package restore

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/proc"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// TestMain lets the test binary stand in for the transcript tool, and run as
// pipefall's restore: `restore prepare` or `restore --part K --parts N`, with
// PIPEFALL_TEST_DEADLINE shortening the deadline.
func TestMain(m *testing.M) {
	charge.Transcript = fixture.Transcript
	if len(os.Args) > 1 && os.Args[1] == "restore" && os.Getenv("PIPEFALL_TEST_ROLE") == "restore" {
		if d, err := time.ParseDuration(os.Getenv("PIPEFALL_TEST_DEADLINE")); err == nil {
			Deadline = d
		}
		os.Exit(Main(os.Args[2:], os.Stdin, os.Stdout))
	}
	os.Exit(m.Run())
}

const sessionID = "0a1b2c3d-0000-4000-8000-000000000001"

// conversation is a session's records: turns of a question and a reply, the
// last reply holding tokens, then Claude Code's own reply at a compaction,
// which reports no usage.
func conversation(entrypoint string, turns int, tokens int64) []map[string]any {
	var records []map[string]any
	for n := range turns {
		records = append(records,
			map[string]any{"type": "user", "entrypoint": entrypoint, "sessionId": sessionID,
				"message": map[string]any{"role": "user", "content": fmt.Sprintf("question %d", n)}},
			map[string]any{"type": "assistant", "entrypoint": entrypoint, "sessionId": sessionID,
				"message": map[string]any{"role": "assistant", "model": "test-model",
					"content": []any{map[string]any{"type": "text", "text": fmt.Sprintf("answer %d", n)}},
					"usage": map[string]any{"input_tokens": 10, "cache_creation_input_tokens": 0,
						"cache_read_input_tokens": tokens - 110, "output_tokens": 100}}})
	}
	return append(records, map[string]any{"type": "assistant", "entrypoint": entrypoint, "sessionId": sessionID,
		"message": map[string]any{"role": "assistant", "model": "<synthetic>", "content": []any{},
			"usage": map[string]any{"input_tokens": 0, "output_tokens": 0}}})
}

// sessionLog writes the session's log: a conversation whose last reply held
// tokens, then the records given.
func sessionLog(t *testing.T, p *fixture.Project, entrypoint string, tokens int64, extra ...map[string]any) string {
	t.Helper()
	log := filepath.Join(p.Folder, sessionID+".jsonl")
	fixture.WriteLog(t, log, append(conversation(entrypoint, 3, tokens), extra...)...)
	return log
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

// command is the binary run as pipefall's restore, in the project's
// environment with env on top.
func command(t *testing.T, p *fixture.Project, event []byte, env []string, args ...string) *exec.Cmd {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, append([]string{"restore"}, args...)...)
	cmd.Env = append(append(p.Environ(), "PIPEFALL_TEST_ROLE=restore"), env...)
	cmd.Stdin = bytes.NewReader(event)
	return cmd
}

// prepare runs the PreCompact hook to its end; it must print nothing.
func prepare(t *testing.T, p *fixture.Project, log string, env ...string) {
	t.Helper()
	cmd := command(t, p, preCompact(log), env, "prepare")
	out, err := cmd.Output()
	if err != nil || len(out) > 0 {
		t.Fatalf("prepare: %v, printed %q", err, out)
	}
}

type finished struct {
	out   string
	ended time.Time
}

// start runs every part of the SessionStart hook at once, as Claude Code does,
// in a random order.
func start(t *testing.T, p *fixture.Project, event []byte, count int, env ...string) map[int]finished {
	t.Helper()
	order := make([]int, count)
	for i := range order {
		order[i] = i + 1
	}
	rand.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
	var mu sync.Mutex
	var wg sync.WaitGroup
	done := map[int]finished{}
	for _, part := range order {
		cmd := command(t, p, event, env, "--part", strconv.Itoa(part), "--parts", strconv.Itoa(count))
		var out, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := cmd.Wait()
			ended := time.Now()
			mu.Lock()
			done[part] = finished{out.String(), ended}
			mu.Unlock()
			if err != nil || stderr.Len() > 0 {
				t.Errorf("part %d: %v %s", part, err, stderr.String())
			}
		}()
	}
	wg.Wait()
	return done
}

// inserted is each part's additionalContext, for the parts that gave one.
func inserted(t *testing.T, done map[int]finished) map[int]string {
	t.Helper()
	texts := map[int]string{}
	for part, f := range done {
		if f.out == "" {
			continue
		}
		for i := 0; i < len(f.out); i++ {
			if f.out[i] > 0x7e || f.out[i] < 0x20 {
				t.Fatalf("part %d wrote a byte outside printable ASCII at %d", part, i)
			}
		}
		var out map[string]map[string]string
		if err := json.Unmarshal([]byte(f.out), &out); err != nil || len(out) != 1 {
			t.Fatalf("part %d wrote %q: %v", part, f.out, err)
		}
		specific := out["hookSpecificOutput"]
		if specific["hookEventName"] != "SessionStart" || len(specific) != 2 {
			t.Fatalf("part %d: %v", part, specific)
		}
		texts[part] = specific["additionalContext"]
	}
	return texts
}

func keys(m map[int]string) []int {
	var list []int
	for k := range m {
		list = append(list, k)
	}
	slices.Sort(list)
	return list
}

func upTo(n int) []int {
	list := make([]int, n)
	for i := range list {
		list[i] = i + 1
	}
	return list
}

// inOrder reports whether parts 1 to last went in one after another, as
// their own order notes show (fixture.FollowedInOrder), and logs why not.
func inOrder(t *testing.T, p *fixture.Project, last int) bool {
	t.Helper()
	err := p.FollowedInOrder(func(key string) bool { return strings.HasPrefix(key, sessionID+"-") }, upTo(last))
	if err != nil {
		t.Log(err)
	}
	return err == nil
}

// observe reports, without failing, where this test, an outside process as
// Claude Code is, learned of parts 1 to last ending out of order, and how late
// (fixture.Observe): the parts' own notes are what show the order.
func observe(t *testing.T, p *fixture.Project, done map[int]finished, last int) {
	t.Helper()
	ended := map[int]time.Time{}
	for part, f := range done {
		ended[part] = f.ended
	}
	p.Observe(func(key string) bool { return strings.HasPrefix(key, sessionID+"-") }, ended, upTo(last))
}

func folderOf(p *fixture.Project) string {
	return filepath.Join(p.Data, filepath.Base(p.Folder), "restore")
}

func eventOf(t *testing.T, p *fixture.Project) Event {
	t.Helper()
	var ev Event
	if err := readJSON(filepath.Join(folderOf(p), sessionID+".event.json"), &ev); err != nil {
		t.Fatal(err)
	}
	return ev
}

func renderedOf(t *testing.T, p *fixture.Project, ev Event) Rendered {
	t.Helper()
	var rendered Rendered
	if err := readJSON(filepath.Join(folderOf(p), sessionID+"-"+ev.ID+".rendered.json"), &rendered); err != nil {
		t.Fatal(err)
	}
	return rendered
}

func consumedOf(t *testing.T, p *fixture.Project, ev Event) Consumed {
	t.Helper()
	var c Consumed
	if err := readJSON(filepath.Join(folderOf(p), sessionID+"-"+ev.ID+".consumed.json"), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

// renders are the stand-in's runs for the session's restores.
func renders(t *testing.T, p *fixture.Project) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(folderOf(p), "runs.txt"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return text.SplitLines(string(data), false)
}

// settle waits for the latest event's render to end, so that nothing of the
// test's is still running when it ends.
func settle(t *testing.T, p *fixture.Project) {
	t.Helper()
	var ev Event
	if readJSON(filepath.Join(folderOf(p), sessionID+".event.json"), &ev) != nil {
		return
	}
	if owner, ok := proc.Parse(ev.Owner); ok {
		owner.Wait(60 * time.Second)
	}
}

func leftBehind(t *testing.T, p *fixture.Project, patterns ...string) []string {
	t.Helper()
	var found []string
	for _, pattern := range patterns {
		matches, err := filepath.Glob(filepath.Join(folderOf(p), pattern))
		if err != nil {
			t.Fatal(err)
		}
		found = append(found, matches...)
	}
	return found
}

func endsAtTheResumeLine(s string) bool {
	return strings.HasSuffix(strings.TrimRightFunc(s, text.IsSpace), parts.ResumeLine)
}

func TestPrepareThenEveryPartInOrder(t *testing.T) {
	p := fixture.New(t, 1200)
	log := sessionLog(t, p, "cli", 900000)
	size := int64(len(must(os.ReadFile(log))))
	prepare(t, p, log)

	ev := eventOf(t, p)
	if ev.Size != size || ev.Trigger != "manual" || ev.Log != log {
		t.Errorf("event: %+v", ev)
	}
	rendered := renderedOf(t, p, ev)
	if rendered.Tokens != 900000 {
		t.Errorf("the session held %d tokens, not 900000", rendered.Tokens)
	}
	document := string(must(os.ReadFile(rendered.Document)))
	if !strings.Contains(document, "It is the session log `"+log+"` rendered.") || strings.Contains(document, ".work-") {
		t.Error("the document does not name the session's own log")
	}
	whole := string(must(os.ReadFile(rendered.Whole)))
	if !strings.HasSuffix(rendered.Whole, "_transcript_all.md") || !strings.Contains(whole, "`"+log+"`") {
		t.Errorf("the whole record: %s", rendered.Whole)
	}
	if left := leftBehind(t, p, "*.work-*"); len(left) > 0 {
		t.Errorf("the copy was left: %v", left)
	}
	if got := renders(t, p); !slices.Equal(got, []string{sessionID + ".jsonl restore"}) {
		t.Errorf("renders: %v", got)
	}

	done := start(t, p, sessionStart(log, "compact"), 64)
	texts := inserted(t, done)
	pieces := parts.Cut(document)
	if len(pieces) < 10 {
		t.Fatalf("the document should need many parts, it needs %d", len(pieces))
	}
	if got := keys(texts); !slices.Equal(got, upTo(len(pieces))) {
		t.Fatalf("parts inserted: %v of %d", got, len(pieces))
	}
	var joined strings.Builder
	for _, part := range keys(texts) {
		if texts[part] != Label(part, len(pieces))+"\n"+pieces[part-1] {
			t.Errorf("part %d is not the document's piece %d under its label", part, part)
		}
		_, body, _ := strings.Cut(texts[part], "\n")
		joined.WriteString(body)
	}
	if joined.String() != document || !endsAtTheResumeLine(joined.String()) {
		t.Error("the joined parts are not the document, ending at the resume line")
	}
	if !inOrder(t, p, len(pieces)) {
		t.Error("each part must finish after the one before it")
	}
	observe(t, p, done, len(pieces))
	c := consumedOf(t, p, ev)
	if c.Parts != len(pieces) || c.Pieces != len(pieces) || c.Tokens != 900000 || c.Source != "the last reply before it" {
		t.Errorf("consumed: %+v", c)
	}
	if left := leftBehind(t, p, "*.pid", "*.lock", "*.late", "*.tmp"); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}

	// A part that starts once the restore is done adds nothing, and renders
	// nothing.
	if texts := inserted(t, start(t, p, sessionStart(log, "compact"), 1)); len(texts) > 0 {
		t.Errorf("a late part inserted %v", keys(texts))
	}
	if got := renders(t, p); len(got) != 1 {
		t.Errorf("renders: %v", got)
	}
}

// compacted appends a compaction's boundary to the session's log, as Claude
// Code writes it.
func compacted(t *testing.T, log string) {
	t.Helper()
	f, err := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(`{"type":"system","subtype":"compact_boundary","content":"Conversation compacted",` +
		`"compactMetadata":{"trigger":"auto","preTokens":900000}}` + "\n"); err != nil {
		t.Fatal(err)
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
	log := sessionLog(t, p, "cli", 900000)
	prepare(t, p, log)
	began := time.Now()
	if texts := inserted(t, start(t, p, sessionStart(log, "compact"), 8)); len(texts) == 0 {
		t.Fatal("the restore inserted nothing")
	}
	time.Sleep(time.Until(began.Add(Together + time.Second)))
	if texts := inserted(t, start(t, p, sessionStart(log, "compact"), 8)); len(texts) > 0 {
		t.Errorf("parts started %s after the others inserted %v", time.Since(began).Round(time.Second), keys(texts))
	}
	if got := renders(t, p); len(got) != 1 {
		t.Errorf("renders: %v", got)
	}

	compacted(t, log)
	done := start(t, p, sessionStart(log, "compact"), 8)
	settle(t, p)
	if texts := inserted(t, done); len(texts) == 0 {
		t.Error("the next compaction, with no event of its own, inserted nothing")
	}
	if got, ev := renders(t, p), eventOf(t, p); len(got) != 2 || ev.Trigger != "session-start" {
		t.Errorf("renders: %v, the event's trigger %q", got, ev.Trigger)
	}
}

// TestABoundaryWrittenBeforeTheHooksIsThisCompactions: were Claude Code to
// write a compaction's boundary before its SessionStart hooks, the parts
// would count it when they consume the event, and a late part would find the
// same count; the next compaction's boundary is one more.
func TestABoundaryWrittenBeforeTheHooksIsThisCompactions(t *testing.T) {
	p := fixture.New(t, 400)
	log := sessionLog(t, p, "cli", 900000)
	prepare(t, p, log)
	compacted(t, log)
	if texts := inserted(t, start(t, p, sessionStart(log, "compact"), 8)); len(texts) == 0 {
		t.Fatal("the restore inserted nothing")
	}
	if c := consumedOf(t, p, eventOf(t, p)); c.Boundaries != 1 {
		t.Errorf("consumed counts %d boundaries after the event, not 1", c.Boundaries)
	}
	if texts := inserted(t, start(t, p, sessionStart(log, "compact"), 8)); len(texts) > 0 {
		t.Errorf("a late part inserted %v", keys(texts))
	}
	compacted(t, log)
	done := start(t, p, sessionStart(log, "compact"), 8)
	settle(t, p)
	if texts := inserted(t, done); len(texts) == 0 {
		t.Error("the next compaction inserted nothing")
	}
	if got := renders(t, p); len(got) != 2 {
		t.Errorf("renders: %v", got)
	}
}

// TestWithNoEventOnePartStartsTheRender: when PreCompact did not run, one part
// starts a render, which the others wait for. The record's lines hold
// characters beyond ASCII, which the parts escape.
func TestWithNoEventOnePartStartsTheRender(t *testing.T) {
	p := fixture.New(t, 400)
	p.Set("PIPEFALL_TEST_LINE", strings.Repeat("\U0001F600", 30)+" said, with \U000000E9 and \U00006F22\U00005B57")
	log := sessionLog(t, p, "cli", 900000)
	done := start(t, p, sessionStart(log, "compact"), 64)
	settle(t, p)
	texts := inserted(t, done)
	ev := eventOf(t, p)
	document := string(must(os.ReadFile(renderedOf(t, p, ev).Document)))
	pieces := parts.Cut(document)
	if got := keys(texts); len(pieces) < 3 || !slices.Equal(got, upTo(len(pieces))) {
		t.Fatalf("parts inserted: %v of %d", got, len(pieces))
	}
	for _, part := range keys(texts) {
		if texts[part] != Label(part, len(pieces))+"\n"+pieces[part-1] {
			t.Errorf("part %d differs", part)
		}
	}
	if !inOrder(t, p, len(pieces)) {
		t.Error("each part must finish after the one before it")
	}
	observe(t, p, done, len(pieces))
	if got := renders(t, p); len(got) != 1 || ev.Trigger != "session-start" {
		t.Errorf("renders: %v, trigger %q", got, ev.Trigger)
	}
}

// TestPastTheDeadlineTheFirstPartSaysWhereTheWholeRecordWillBe: the first part
// inserts one line, the others nothing, and the render goes on. The first part
// gives up at its deadline, and every part ends at once after it: none waits
// its turn, nor starts a render of its own. Times are taken from the first
// part's own start, as the consumed record has it, since how long the system
// takes to start sixteen processes on a busy machine is not the hook's.
func TestPastTheDeadlineTheFirstPartSaysWhereTheWholeRecordWillBe(t *testing.T) {
	p := fixture.New(t, 400)
	p.Set("PIPEFALL_TEST_SLEEP", "6s")
	log := sessionLog(t, p, "cli", 900000)
	preparing := command(t, p, preCompact(log), nil, "prepare")
	if err := preparing.Start(); err != nil {
		t.Fatal(err)
	}
	defer preparing.Wait()
	for deadline := time.Now().Add(10 * time.Second); !fileExists(filepath.Join(folderOf(p), sessionID+".event.json")); {
		if time.Now().After(deadline) {
			t.Fatal("prepare recorded no event")
		}
		time.Sleep(20 * time.Millisecond)
	}
	first := eventOf(t, p)
	began := time.Now()
	done := start(t, p, sessionStart(log, "compact"), 16, "PIPEFALL_TEST_DEADLINE=2s")
	texts := inserted(t, done)
	if got := keys(texts); !slices.Equal(got, []int{1}) {
		t.Fatalf("parts inserted: %v", got)
	}
	output := filepath.Join(folderOf(p), sessionID)
	if !strings.HasPrefix(texts[1], Prefix+": not ready in time.]") || !strings.Contains(texts[1], output+": ") ||
		!strings.Contains(texts[1], "_transcript_all.md") {
		t.Errorf("the first part: %q", texts[1])
	}
	c := consumedOf(t, p, first)
	started := time.Unix(0, c.Start)
	late := fmt.Sprintf("(the system started part 1 %s after the parts were launched)", started.Sub(began).Round(time.Millisecond))
	if held := c.At.Sub(started); held > 2*time.Second+1500*time.Millisecond {
		t.Errorf("part 1 gave up %s after it started, with a deadline of 2 s %s; errors.log:\n%s", held, late, errorsOf(p))
	}
	for part, f := range done {
		if took := f.ended.Sub(started); took > 5*time.Second {
			t.Errorf("part %d ended %s after part 1 started %s", part, took, late)
		}
	}
	if now := eventOf(t, p); now.ID != first.ID {
		t.Errorf("a part started a render of its own, %s (%s), beside %s; errors.log:\n%s", now.ID, now.Trigger, first.ID, errorsOf(p))
	}
	if err := preparing.Wait(); err != nil {
		t.Fatal(err)
	}
	ev := eventOf(t, p)
	if rendered := renderedOf(t, p, ev); !strings.HasPrefix(rendered.Whole, output) {
		t.Errorf("the whole record is at %s", rendered.Whole)
	}
	if c := consumedOf(t, p, ev); c.Said != "late" {
		t.Errorf("consumed: %+v", c)
	}
}

// errorsOf is what pipefall wrote to its errors.log files in the project.
func errorsOf(p *fixture.Project) string {
	logs, _ := filepath.Glob(filepath.Join(p.Data, "*", "errors.log"))
	var all []byte
	for _, l := range logs {
		data, _ := os.ReadFile(l)
		all = append(all, data...)
	}
	return string(all)
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// TestWhatIsNotForTheRestoreIsLeftAlone: turned off, a session that is not
// interactive, another start, or an agent.
func TestWhatIsNotForTheRestoreIsLeftAlone(t *testing.T) {
	for _, c := range []struct {
		name, entrypoint, source string
		env                      []string
		agent                    bool
	}{
		{"turned off", "cli", "compact", []string{"PIPEFALL_RESTORE=off"}, false},
		{"turned off in other words", "cli", "compact", []string{"PIPEFALL_RESTORE=False"}, false},
		{"claude -p", "sdk-cli", "compact", nil, false},
		{"the SDK", "sdk-ts", "compact", nil, false},
		{"a session's start", "cli", "startup", nil, false},
		{"an agent", "cli", "compact", nil, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := fixture.New(t, 400)
			log := sessionLog(t, p, c.entrypoint, 900000)
			if c.agent {
				log = filepath.Join(p.Session, "subagents", "agent-a1.jsonl")
				fixture.WriteLog(t, log, conversation("cli", 2, 1000)...)
			}
			if c.source == "compact" {
				prepare(t, p, log, c.env...)
			}
			if texts := inserted(t, start(t, p, sessionStart(log, c.source), 4, c.env...)); len(texts) > 0 {
				t.Errorf("inserted %v", keys(texts))
			}
			if found := leftBehind(t, p, "*"); len(found) > 0 {
				t.Errorf("made %v", found)
			}
		})
	}
}

// TestTheBudgetIsAQuarterOfWhatTheSessionHeld: the first piece and the newest
// go in, as many as fit in a quarter of the tokens the session held, at four
// characters a token, or of 200,000 tokens if it held less: a session
// compacted by hand at 80,000 has room for more than a quarter of that.
func TestTheBudgetIsAQuarterOfWhatTheSessionHeld(t *testing.T) {
	p := fixture.New(t, 4000)
	const held = 80000
	log := sessionLog(t, p, "cli", held)
	prepare(t, p, log)
	ev := eventOf(t, p)
	rendered := renderedOf(t, p, ev)
	pieces := parts.Cut(string(must(os.ReadFile(rendered.Document))))
	total := len(pieces)
	tokens := parts.Floor * CharsPerToken / Share
	k := Fit(pieces, 64, tokens, rendered.Document)
	if k <= 2 || k >= total {
		t.Fatalf("the budget should leave out some of %d pieces, it takes %d", total, k)
	}
	if without := Fit(pieces, 64, held*CharsPerToken/Share, rendered.Document); without >= k {
		t.Fatalf("a quarter of %d tokens should fit fewer than %d pieces: %d", held, k, without)
	}
	done := start(t, p, sessionStart(log, "compact"), 64)
	texts := inserted(t, done)
	if got := keys(texts); !slices.Equal(got, upTo(k)) {
		t.Fatalf("parts inserted: %v, not 1 to %d", got, k)
	}
	if want := Label(1, total) + Note(total, k, rendered.Document) + "\n" + pieces[0]; texts[1] != want {
		t.Errorf("the first part: %q", texts[1][:min(300, len(texts[1]))])
	}
	if !strings.Contains(texts[1], fmt.Sprintf("Parts 2 to %d, the oldest after this one, did not fit: %d of %d left out. They are in %s.",
		total-k+1, total-k, total, rendered.Document)) {
		t.Error("the first part does not say what was left out")
	}
	units := 0
	for entry := 1; entry <= k; entry++ {
		units += parts.Units(texts[entry])
		if entry > 1 {
			if number := total - k + entry; texts[entry] != Label(number, total)+"\n"+pieces[number-1] {
				t.Errorf("part %d is not piece %d", entry, number)
			}
		}
	}
	if units > tokens || units+parts.Units(pieces[total-k])+100 < tokens {
		t.Errorf("the parts take %d units of a budget of %d", units, tokens)
	}
	if !endsAtTheResumeLine(texts[k]) || !inOrder(t, p, k) {
		t.Error("the last part must end at the resume line, and the parts finish in order")
	}
}

// TestRoomIsAQuarterOfWhatTheSessionHeldOr200K: in UTF-16 units, at four a
// token, a quarter of what the session held, or of 200,000 if it held less.
func TestRoomIsAQuarterOfWhatTheSessionHeldOr200K(t *testing.T) {
	for held, room := range map[int64]int{1000: 200000, 80000: 200000, 199999: 200000, 200000: 200000, 300000: 300000, 900000: 900000} {
		if got := Room(held); got != room {
			t.Errorf("Room(%d) = %d, want %d", held, got, room)
		}
	}
}

// TestTheBudgetPrefersThisCompactionsOwnRecord: Claude Code records the
// compaction after SessionStart's hooks run; should it ever record it before,
// its figure counts first.
func TestTheBudgetPrefersThisCompactionsOwnRecord(t *testing.T) {
	p := fixture.New(t, 10)
	log := sessionLog(t, p, "cli", 1000)
	size := int64(len(must(os.ReadFile(log))))
	r := &run{sessionLog: log}
	for _, c := range []struct {
		rendered Rendered
		tokens   int64
		source   string
	}{
		{Rendered{Tokens: 5000, Boundary: 7000}, 5000, "the last reply before it"},
		{Rendered{Boundary: 7000}, 7000, "the compaction before it"},
		{Rendered{}, DefaultTokens, "the default"},
	} {
		if tokens, source := r.budget(Event{Size: size}, c.rendered); tokens != c.tokens || source != c.source {
			t.Errorf("budget: %d from %s, not %d from %s", tokens, source, c.tokens, c.source)
		}
	}
	f, _ := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"type":"system","subtype":"compact_boundary","compactMetadata":{"trigger":"auto","preTokens":123456}}` + "\n")
	f.Close()
	if tokens, source := r.budget(Event{Size: size}, Rendered{Tokens: 5000}); tokens != 123456 || source != "this compaction's record" {
		t.Errorf("budget: %d from %s", tokens, source)
	}
}

func TestFitTakesTheFirstAndTheNewest(t *testing.T) {
	pieces := make([]string, 30)
	for i := range pieces {
		pieces[i] = strings.Repeat("x", 1000) + "\n"
	}
	// Five parts: piece 1 under its label and the note, and pieces 27 to 30
	// under theirs.
	five := parts.Units(Label(1, 30)+Note(30, 5, "doc")) + 4*parts.Units(Label(30, 30)) + 5*(1+1001)
	for _, c := range []struct{ count, budget, want int }{
		{64, 1000000, 30}, // everything fits
		{20, 1000000, 20}, // the parts are fewer than the pieces
		{64, five, 5},
		{64, five - 1, 4},
		{64, 10, 2}, // never fewer than the first and the newest
		{1, 10, 1},
	} {
		if got := Fit(pieces, c.count, c.budget, "doc"); got != c.want {
			t.Errorf("Fit(%d parts, %d units) = %d, not %d", c.count, c.budget, got, c.want)
		}
	}
	if got := Fit(pieces[:1], 64, 10, "doc"); got != 1 {
		t.Errorf("one piece: %d", got)
	}
}

// TestAStaleEventIsIgnored: an event over Stale old whose render has ended,
// or one an earlier compaction's parts consumed, is not waited for: the parts
// render anew.
func TestAStaleEventIsIgnored(t *testing.T) {
	gone := deadProcess(t)
	for _, c := range []struct {
		name     string
		age      time.Duration
		consumed time.Duration // how long ago an earlier compaction's parts started, or 0
	}{
		{"over ten minutes old", 11 * time.Minute, 0},
		{"consumed by an earlier compaction", time.Minute, 5 * time.Minute},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := fixture.New(t, 400)
			log := sessionLog(t, p, "cli", 900000)
			folder := folderOf(p)
			stale := filepath.Join(folder, "stale.md")
			if err := os.MkdirAll(folder, 0o755); err != nil {
				t.Fatal(err)
			}
			os.WriteFile(stale, []byte("# A stale record\n[Claude Resuming...]\n"), 0o644)
			ev := Event{ID: "20260101T000000Z-00000000", Session: sessionID, Log: log, Size: 10, Owner: gone.String(),
				Created: time.Now().Add(-c.age).UTC()}
			writeJSON(filepath.Join(folder, sessionID+".event.json"), ev)
			writeJSON(filepath.Join(folder, sessionID+"-"+ev.ID+".rendered.json"), Rendered{Document: stale, Whole: stale})
			if c.consumed > 0 {
				writeJSON(filepath.Join(folder, sessionID+"-"+ev.ID+".consumed.json"),
					Consumed{Start: time.Now().Add(-c.consumed).UnixNano()})
				compacted(t, log) // the earlier compaction's boundary, after its hooks
			}
			texts := inserted(t, start(t, p, sessionStart(log, "compact"), 64))
			settle(t, p)
			if got := renders(t, p); len(got) != 1 {
				t.Errorf("renders: %v", got)
			}
			if len(texts) == 0 || strings.Contains(texts[1], "A stale record") {
				t.Errorf("inserted %v", keys(texts))
			}
			if fresh := eventOf(t, p); fresh.ID == ev.ID {
				t.Error("the stale event is still the event")
			}
		})
	}
}

// deadProcess is a process that has ended.
func deadProcess(t *testing.T) proc.Process {
	t.Helper()
	self, _ := os.Executable()
	cmd := exec.Command(self, "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	// A start time no process has, so that another process given the id is
	// not taken for it.
	return proc.Process{PID: cmd.ProcessState.Pid(), Start: 1}
}

// restoreRecords are what Claude Code records of an earlier restore: the
// SessionStart hooks' output, and the context they added, with another hook's
// context beside it, and as the model was given it.
func restoreRecords(words string) []map[string]any {
	part := Label(1, 1) + "\n" + words + "\n"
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

// TestMeasureReadsWhatTheSessionHeld: the newest reply's usage, the newest
// compaction's figure and the earlier restores, as far as the event's size;
// a message that quotes a restore's label is not one, and a last line cut
// short is passed over.
func TestMeasureReadsWhatTheSessionHeld(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "session.jsonl")
	records := append(conversation("cli", 2, 5000),
		map[string]any{"type": "system", "subtype": "compact_boundary", "compactMetadata": map[string]any{"preTokens": 7000}},
		map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "it said " + Prefix + ": part 1 of 1]"}})
	records = append(records, restoreRecords("words from before")...)
	var all bytes.Buffer
	for _, r := range records {
		line, _ := json.Marshal(r)
		all.Write(line)
		all.WriteByte('\n')
	}
	whole := int64(all.Len())
	all.WriteString(`{"type":"assistant","message":{"usage":{"input_tokens":`)
	if err := os.WriteFile(log, all.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := Measure(log, int64(all.Len()))
	if err != nil || st.Tokens != 5000 || st.Boundary != 7000 || st.Restores != 1 {
		t.Errorf("the whole log: %+v, %v", st, err)
	}
	last := must(json.Marshal(records[len(records)-1]))
	if st, err = Measure(log, whole-int64(len(last))-1); err != nil || st.Restores != 0 || st.Boundary != 7000 {
		t.Errorf("up to the restore: %+v, %v", st, err)
	}
}

// TestTheRenderReadsTheLogAsFarAsTheEvent: the render reads the log as it
// stood when the event began, though it has grown since, and only whole
// records: here a render a part started, with the size the part saw. An
// earlier restore is read as one.
func TestTheRenderReadsTheLogAsFarAsTheEvent(t *testing.T) {
	p := fixture.New(t, 0)
	log := sessionLog(t, p, "cli", 900000, restoreRecords("words from before")...)
	size := int64(len(must(os.ReadFile(log))))
	f := must(os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0o644))
	f.WriteString(`{"type":"system","subtype":"compact_boundary"}` + "\n" + `{"type":"user","mess`)
	f.Close()
	cmd := command(t, p, nil, nil, "prepare", "--session", sessionID, "--log", log, "--size", strconv.FormatInt(size+10, 10),
		"--trigger", "manual", "--id", "20260102T100000Z-0a0b0c0d")
	if out, err := cmd.Output(); err != nil || len(out) > 0 {
		t.Fatalf("prepare: %v, printed %q", err, out)
	}
	rendered := renderedOf(t, p, eventOf(t, p))
	document := string(must(os.ReadFile(rendered.Document)))
	records := len(conversation("cli", 3, 0)) + 2
	if !strings.Contains(document, fmt.Sprintf("record %d of the log (an earlier restore)\n", records)) ||
		strings.Contains(document, fmt.Sprintf("record %d of the log", records+1)) {
		t.Error("the render did not read the log as it stood, an earlier restore among its records")
	}
	if rendered.Restores != 1 || rendered.Tokens != 900000 {
		t.Errorf("rendered: %+v", rendered)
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
	rendered := renderedOf(t, p, eventOf(t, p))
	if rendered.Restores != 1 {
		t.Errorf("%d earlier restores, not 1", rendered.Restores)
	}
	for _, path := range []string{rendered.Document, rendered.Whole} {
		text := string(must(os.ReadFile(path)))
		if strings.Contains(text, Prefix) || strings.Contains(text, words) {
			t.Errorf("%s holds the earlier restore", filepath.Base(path))
		}
		if n := strings.Count(text, "[inserted by the SessionStart hook] [the session's own record up to this compaction, "+
			"restored here by pipefall in 1 part, 1 line, is not repeated]"); n != 1 {
			t.Errorf("%s stands in for the restore %d times", filepath.Base(path), n)
		}
	}
	whole := string(must(os.ReadFile(rendered.Whole)))
	for _, said := range []string{"seven apples", "three pears", "Ten pieces of fruit"} {
		if strings.Count(whole, said) != 1 {
			t.Errorf("the whole record holds %q %d times", said, strings.Count(whole, said))
		}
	}
	if !strings.Contains(string(must(os.ReadFile(rendered.Document))), log) {
		t.Error("the document does not name the session's own log")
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

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
