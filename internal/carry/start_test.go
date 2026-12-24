package carry

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/made"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/printed"
	"github.com/elijahmontenegro/pipefall/internal/targs"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// An agent of a charge starts, with the charge's work before it in its context.

// start runs every part of the hook at once for an agent starting.
func start(t *testing.T, p *fixture.Project, id, agentType string, count int, env ...string) map[int]finished {
	t.Helper()
	return launch(t, p, "handover", agentStart(p, id, agentType), count, upTo(count), env...)
}

// inserted is what each part of an agent's start put in, for those that did.
func inserted(t *testing.T, done map[int]finished) map[int]string {
	t.Helper()
	return said(t, done, "SubagentStart")
}

// emptyDontWait checks that the parts after the last that inserts, with nothing to
// insert, don't wait their turn.
func emptyDontWait(t *testing.T, p *fixture.Project, name string, last int) {
	t.Helper()
	for part := last + 1; part <= parts.Count; part++ {
		if waited(p, name, part) {
			t.Errorf("part %d, with nothing to insert, waited its turn", part)
		}
	}
}

// renderOf is what the stand-in renderer was asked, as it records it: the logs
// of the lineage, and within how many parts.
func renderOf(logs ...string) string {
	return fmt.Sprintf("%s parts=%d", strings.Join(logs, " "), parts.Count)
}

func TestThePreviousAgentGoesInWholeInOrder(t *testing.T) {
	p := fixture.New(t, 1200)
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	done := start(t, p, "new", "builder", parts.Count)
	texts := inserted(t, done)
	pieces := parts.Cut(p.Rendering())
	if len(pieces) < 10 {
		t.Fatalf("the document should need many parts, it needs %d", len(pieces))
	}
	if got := keys(texts); !slices.Equal(got, upTo(len(pieces))) {
		t.Fatalf("parts inserted: %v; errors.log:\n%s", got, errorsLogged(p))
	}
	exactly(t, p.Rendering(), texts, upTo(len(pieces)))
	if !inOrder(t, p, "new", upTo(len(pieces))) {
		t.Error("each part must finish after the one before it")
	}
	observe(t, p, "new", done, upTo(len(pieces)))
	emptyDontWait(t, p, "new", len(pieces))
	if got := p.Renders(); !slices.Equal(got, []string{renderOf("agent-old.jsonl")}) {
		t.Errorf("rendered once for every part, within the parts: %v", got)
	}
	if !strings.HasSuffix(p.Rendering(), texts[len(pieces)]) {
		t.Error("the last part must end where the transcript does")
	}
	if left := append(leftBehind(t, p, "*.pid"), leftBehind(t, p, "*.lock")...); len(left) > 0 {
		t.Errorf("markers left behind: %v", left)
	}
	// Each part noted what it printed, for pipefall to know its own texts
	// whatever Claude Code records of the hooks.
	p.Setenv()
	var book printed.Book
	for part, text := range texts {
		if found, ok := book.Find([]string{"new"}, "SubagentStart", text, time.Time{}); !ok || found.Part != part || found.Kind != logs.HandoverKind || found.Parts != parts.Count {
			t.Errorf("part %d: pipefall's record has %+v, %v", part, found, ok)
		}
	}
}

// TestTakingTheWaitOutBreaksTheOrder is the ordering's mutation check: without
// the wait for the part before, part 2 goes in before part 1, and the check above
// sees it. Each runs alone, the later one first. Started all at once, how many
// parts went in was the machine's to say: where processes start slowly, the last
// part, not waiting, had marked the event done before another came.
func TestTakingTheWaitOutBreaksTheOrder(t *testing.T) {
	p := fixture.New(t, 1200)
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	for _, part := range []int{2, 1} {
		done := launch(t, p, "handover", agentStart(p, "new", "builder"), parts.Count, []int{part}, "PIPEFALL_TEST_ROLE=hook-unordered")
		if went := keys(inserted(t, done)); !slices.Equal(went, []int{part}) {
			t.Fatalf("part %d, not waiting, should go in: %v did; errors.log:\n%s", part, went, errorsLogged(p))
		}
	}
	if inOrder(t, p, "new", upTo(2)) {
		t.Error("part 2 went in before part 1, and the check doesn't see it")
	}
}

// TestAPartThatNeverComesIsShutOutAndLogged: a part that never starts, as one
// Claude Code didn't run or that died first, is waited for until parts.Wait has
// passed. Then the part after it shuts it out and goes in, the rest follow in
// order, and the gap goes to errors.log, never into the agent's context; the
// part, starting late, says nothing. The part after it once gave up too,
// silently, and the next waited out Wait again: on Windows runners a
// handover went in as parts 1 to 10 and 13.
//
// Only part 4 waits less than Wait, and it starts once part 2 has said its
// piece: so its short wait is only ever for part 3. With a short wait for
// every part, a slow runner's start-up shut out parts that were only late.
func TestAPartThatNeverComesIsShutOutAndLogged(t *testing.T) {
	p := fixture.New(t, 1200)
	p.Set("PIPEFALL_TEST_WAIT", "4=2s")
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	event := agentStart(p, "new", "builder")
	var done map[int]finished
	started := make(chan struct{})
	go func() {
		defer close(started)
		done = launch(t, p, "handover", event, parts.Count, without(upTo(parts.Count), 3, 4))
	}()
	for deadline := time.Now().Add(2 * time.Minute); !p.Noted(of("new"), 2, "says"); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("part 2 never said its piece")
		}
	}
	four := launch(t, p, "handover", event, parts.Count, []int{4})
	<-started
	done[4] = four[4]
	texts := inserted(t, done)
	pieces := parts.Cut(p.Rendering())
	want := without(upTo(len(pieces)), 3)
	if got := keys(texts); !slices.Equal(got, want) {
		t.Fatalf("parts inserted: %v, want %v; errors.log:\n%s", got, want, errorsLogged(p))
	}
	exactly(t, p.Rendering(), texts, want)
	if !missingLogged(p, "new", 3) {
		t.Errorf("errors.log doesn't say part 3 is missing:\n%s", errorsLogged(p))
	}
	if !inOrder(t, p, "new", want) {
		t.Error("the parts that went in did not end in order")
	}
	if late := inserted(t, launch(t, p, "handover", event, parts.Count, []int{3})); len(late) > 0 {
		t.Errorf("part 3, shut out, went in late: %v", keys(late))
	}
}

// TestAPartThatFailsKeepsTheOrder: a part that fails once it has taken its place,
// as one could that can't read the transcript, ends without its piece, so the part
// after it goes on at once, the rest follow in order, and the gap goes to
// errors.log. The part after it once waited out Wait and gave up too.
func TestAPartThatFailsKeepsTheOrder(t *testing.T) {
	p := fixture.New(t, 1200)
	p.Set("PIPEFALL_TEST_FAIL_PART", "5")
	p.Set("PIPEFALL_TEST_WAIT", "4m") // which a part that waited for part 5 would wait out
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	began := time.Now()
	done := start(t, p, "new", "builder", parts.Count)
	took := time.Since(began)
	texts := inserted(t, done)
	want := without(upTo(len(parts.Cut(p.Rendering()))), 5)
	if got := keys(texts); !slices.Equal(got, want) {
		t.Fatalf("parts inserted: %v, want %v; errors.log:\n%s", got, want, errorsLogged(p))
	}
	exactly(t, p.Rendering(), texts, want)
	if !missingLogged(p, "new", 5) {
		t.Errorf("errors.log doesn't say part 5 is missing:\n%s", errorsLogged(p))
	}
	if !inOrder(t, p, "new", want) {
		t.Error("the parts that went in did not end in order")
	}
	if took > 2*time.Minute { // a busy machine takes some tens of seconds
		t.Errorf("the handover took %s: a part waited for the one that failed", took)
	}
}

func TestAnotherAgentIsLeftAlone(t *testing.T) {
	p := fixture.New(t, 400)
	p.Define("builder", "", "")
	p.Agent("old", "Explore", true, nil, 0)
	if texts := inserted(t, start(t, p, "new", "Explore", 4)); len(texts) > 0 {
		t.Errorf("inserted %v", keys(texts))
	}
	if got := p.Renders(); len(got) > 0 {
		t.Errorf("rendered %v", got)
	}
}

func TestADefinitionWithoutTheChargeIsLeftAlone(t *testing.T) {
	p := fixture.New(t, 400)
	p.Define("builder", "pipefall: false", "")
	p.Agent("old", "builder", true, nil, 0)
	if texts := inserted(t, start(t, p, "new", "builder", 4)); len(texts) > 0 {
		t.Errorf("inserted %v", keys(texts))
	}
}

func TestAResumedAgentIsGivenNothing(t *testing.T) {
	p := fixture.New(t, 400)
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, time.Minute)
	p.Agent("new", "builder", true, nil, 0)
	if texts := inserted(t, start(t, p, "new", "builder", 4)); len(texts) > 0 {
		t.Errorf("inserted %v", keys(texts))
	}
}

func TestAChargesFirstAgentIsGivenNothing(t *testing.T) {
	p := fixture.New(t, 400)
	p.Define("builder", "", "")
	if texts := inserted(t, start(t, p, "new", "builder", 4)); len(texts) > 0 {
		t.Errorf("inserted %v", keys(texts))
	}
}

// TestTheChargesAgentsAreHandedOnInTheOrderTheyEnded: what is rendered is the
// charge's lineage, the newest agent last, and no other type's agent.
func TestTheChargesAgentsAreHandedOnInTheOrderTheyEnded(t *testing.T) {
	p := fixture.New(t, 400)
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, time.Minute)
	p.Agent("older", "builder", true, nil, 10*time.Minute)
	p.Agent("another", "reviewer", true, nil, 0)
	texts := inserted(t, start(t, p, "new", "builder", parts.Count))
	if !strings.Contains(texts[1], "agent-old.jsonl") {
		t.Error("the transcript is not named for the newest agent")
	}
	if got := p.Renders(); !slices.Equal(got, []string{renderOf("agent-older.jsonl", "agent-old.jsonl")}) {
		t.Errorf("renders: %v", got)
	}
}

func TestAMetaFileOfNullBytesDoesNotHideAnAgent(t *testing.T) {
	p := fixture.New(t, 400)
	p.Define("builder", "", "")
	p.Agent("older", "builder", true, nil, 10*time.Minute)
	p.Agent("old", "builder", true, make([]byte, 40), time.Minute)
	texts := inserted(t, start(t, p, "new", "builder", parts.Count))
	if !strings.Contains(texts[1], "agent-old.jsonl") {
		t.Error("the first part is not agent-old's")
	}
}

// TestAFortyPartHandoverGoesInInOrder: a transcript as large as there are
// entries for goes in whole, 40 parts in order: the renderer keeps it within
// them, leaving its oldest lines out, marked.
func TestAFortyPartHandoverGoesInInOrder(t *testing.T) {
	p := fixture.New(t, 9000)
	p.Set("PIPEFALL_TEST_LINE", strings.Repeat("a long line, ", 24))
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	done := start(t, p, "new", "builder", parts.Count)
	texts := inserted(t, done)
	if got := keys(texts); !slices.Equal(got, upTo(parts.Count)) || parts.Count != 40 {
		t.Fatalf("parts inserted: %v; errors.log:\n%s", got, errorsLogged(p))
	}
	exactly(t, p.Rendering(), texts, upTo(parts.Count))
	if !strings.Contains(p.Rendering(), "**Left out for length.**") {
		t.Error("the rendering was not kept within its parts")
	}
	if !inOrder(t, p, "new", upTo(parts.Count)) {
		t.Error("the parts must finish in order")
	}
	observe(t, p, "new", done, upTo(parts.Count))
	if got := p.Renders(); !slices.Equal(got, []string{renderOf("agent-old.jsonl")}) {
		t.Errorf("renders: %v", got)
	}
}

// TestAHandoverHasTheRenderersCap: the transcript is rendered with the
// renderer's own cap, about 2,000 lines, and goes in whole.
func TestAHandoverHasTheRenderersCap(t *testing.T) {
	p := fixture.New(t, 9000)
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	done := start(t, p, "new", "builder", parts.Count)
	texts := inserted(t, done)
	pieces := exactly(t, p.Rendering(), texts, keys(texts))
	if got := p.Renders(); !slices.Equal(got, []string{renderOf("agent-old.jsonl")}) {
		t.Errorf("renders: %v", got)
	}
	lines := strings.Count(parts.Join(pieces), "\n")
	if len(texts) != len(pieces) || lines < targs.DefaultAround-100 || lines > targs.DefaultAround+2 {
		t.Errorf("%d of %d parts went in, holding %d lines; all of about %d were wanted", len(texts), len(pieces), lines, targs.DefaultAround)
	}
	emptyDontWait(t, p, "new", len(pieces))
}

func TestAChargeDefinedForThePersonCountsEverywhere(t *testing.T) {
	p := fixture.New(t, 400)
	p.Define("builder", "", filepath.Join(p.Claude, "agents"))
	p.Agent("old", "builder", true, nil, 0)
	if texts := inserted(t, start(t, p, "new", "builder", parts.Count)); len(texts) == 0 {
		t.Error("nothing inserted")
	}
}

// TestAnOlderSettingInADefinitionIsIgnored: how much a handover holds is the
// transcript's own to settle. A definition that still has the line an earlier
// pipefall read, pipefall-sessions, is a charge as any is, the line ignored,
// and nothing says anything of it.
func TestAnOlderSettingInADefinitionIsIgnored(t *testing.T) {
	p := fixture.New(t, 400)
	p.Define("builder", "pipefall: true\npipefall-sessions: 5", "")
	p.Agent("old", "builder", true, nil, 0)
	if texts := inserted(t, start(t, p, "new", "builder", parts.Count)); len(texts) == 0 {
		t.Error("nothing inserted")
	}
	if got := p.Renders(); !slices.Equal(got, []string{renderOf("agent-old.jsonl")}) {
		t.Errorf("renders: %v", got)
	}
	if logged := errorsLogged(p); logged != "" {
		t.Errorf("errors.log: %s", logged)
	}
}

func TestAStartMadeTwiceRendersOnce(t *testing.T) {
	p := fixture.New(t, 400)
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	start(t, p, "new", "builder", parts.Count)
	start(t, p, "newer", "builder", parts.Count)
	if got := p.Renders(); !slices.Equal(got, []string{renderOf("agent-old.jsonl")}) {
		t.Errorf("renders: %v", got)
	}
}

// TestEveryPartStaysUnderTheCapInUTF16: Claude Code counts a hook's context in
// UTF-16 units, as JavaScript does, so a character beyond U+FFFF counts twice.
// Cut by characters, a part could pass the cap.
func TestEveryPartStaysUnderTheCapInUTF16(t *testing.T) {
	p := fixture.New(t, 600)
	p.Set("PIPEFALL_TEST_LINE", strings.Repeat("\U0001F600", 60)+" said, with é and 漢字")
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	done := start(t, p, "new", "builder", parts.Count)
	texts := inserted(t, done)
	document := p.Rendering()
	pieces := parts.Cut(document)
	if got := keys(texts); !slices.Equal(got, upTo(len(pieces))) {
		t.Fatalf("parts inserted: %v of %d", got, len(pieces))
	}
	exactly(t, p.Rendering(), texts, upTo(len(pieces)))
	for _, part := range keys(texts) {
		if units := parts.Units(texts[part]); units > parts.Cap {
			t.Errorf("part %d is %d UTF-16 units", part, units)
		}
	}
	if !inOrder(t, p, "new", upTo(len(pieces))) {
		t.Error("each part must finish after the one before it")
	}
	over := false
	for _, piece := range codePointPieces(document, parts.Cap) {
		if parts.Units(piece) > parts.Cap {
			over = true
		}
	}
	if !over {
		t.Error("the document should pass the cap when cut by characters")
	}
}

// codePointPieces cuts text by characters: at most size code points a
// piece.
func codePointPieces(s string, size int) []string {
	var pieces []string
	piece := []rune{}
	for _, line := range text.SplitLines(s, true) {
		runes := []rune(line)
		for len(runes) > size {
			if len(piece) > 0 {
				pieces = append(pieces, string(piece))
				piece = []rune{}
			}
			pieces = append(pieces, string(runes[:size]))
			runes = runes[size:]
		}
		if len(piece)+len(runes) > size {
			pieces = append(pieces, string(piece))
			piece = []rune{}
		}
		piece = append(piece, runes...)
	}
	if len(piece) > 0 {
		pieces = append(pieces, string(piece))
	}
	return pieces
}

// TestAFailingTranscriptToolIsSaidAndLogged: the render that fails says why in
// errors.log, once, as it is one for all the parts; the first part says in one line
// that there is no transcript, and the others say nothing.
func TestAFailingTranscriptToolIsSaidAndLogged(t *testing.T) {
	p := fixture.New(t, 400)
	p.Set("PIPEFALL_TEST_FAIL", "1")
	p.Define("builder", "", "")
	old := p.Agent("old", "builder", true, nil, 0)
	texts := inserted(t, start(t, p, "new", "builder", 4))
	if got := keys(texts); !slices.Equal(got, []int{1}) || !strings.HasPrefix(texts[1], parts.Failed+" The reason is in ") ||
		!strings.Contains(texts[1], filepath.Join(p.Place(), "errors.log")) || !strings.Contains(texts[1], old) {
		t.Errorf("inserted %v: %q", got, texts[1])
	}
	logged := errorsLogged(p)
	if strings.Count(logged, "the stand-in fails, as asked") != 1 || !strings.HasPrefix(logged, "new render, ") {
		t.Errorf("errors.log: %q", logged)
	}
	if v := verdictOf(t, p, "new"); v.Is != Failed {
		t.Errorf("the verdict: %+v", v)
	}
}

// TestTheHookNeverExits2: whatever goes wrong, the hook exits 0 (launch checks
// every exit status), writes errors.log, and a charge's first part says so.
func TestTheHookNeverExits2(t *testing.T) {
	p := fixture.New(t, 400)
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	texts := inserted(t, start(t, p, "new", "builder", 4, "PIPEFALL_TEST_ROLE=hook-panic"))
	if got := keys(texts); !slices.Equal(got, []int{1}) || !strings.Contains(texts[1], "could not be made") {
		t.Errorf("inserted %v: %q", got, texts[1])
	}
	logged, err := os.ReadFile(filepath.Join(p.Place(), "errors.log"))
	if err != nil || !strings.Contains(string(logged), "panic: a step that panics, as asked") {
		t.Errorf("errors.log: %q, %v", logged, err)
	}

	self, _ := os.Executable()
	for _, c := range []struct {
		name  string
		args  []string
		event string
	}{
		{"arguments it cannot read", []string{"--part", "x", "--parts", "4"}, "{}"},
		{"a part beyond the parts", []string{"--part", "5", "--parts", "4"}, "{}"},
		{"an event that is not JSON", []string{"--part", "1", "--parts", "4"}, "not json"},
		{"a charge's event with no transcript_path", []string{"--part", "1", "--parts", "4"},
			`{"hook_event_name":"SubagentStart","agent_type":"builder","agent_id":"x"}`},
		{"an event to render that isn't there", []string{"prepare", "--event", filepath.Join(p.Place(), "none.event.json")}, ""},
	} {
		cmd := exec.Command(self, append([]string{"handover"}, c.args...)...)
		cmd.Env = append(p.Environ(), "PIPEFALL_TEST_ROLE=hook")
		cmd.Stdin = strings.NewReader(c.event)
		if err := cmd.Run(); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	logged, _ = os.ReadFile(filepath.Join(p.Data, "errors.log"))
	if got := strings.Count(string(logged), "\n\n"); got != 5 {
		t.Errorf("pipefall's errors.log has %d entries, not 5: %q", got, logged)
	}
}

// crates is a made-up agent's log of n exchanges, each reply long.
func crates(n int) []map[string]any {
	var records []map[string]any
	var parent any
	for k := range n {
		records = append(records,
			map[string]any{"type": "user", "uuid": fmt.Sprintf("u%d", k), "parentUuid": parent, "isSidechain": true,
				"message": map[string]any{"role": "user", "content": fmt.Sprintf("Weigh crate %d of quinces.", k)}},
			map[string]any{"type": "assistant", "uuid": fmt.Sprintf("a%d", k), "parentUuid": fmt.Sprintf("u%d", k), "isSidechain": true,
				"message": map[string]any{"role": "assistant", "model": "test-model", "content": []any{
					map[string]any{"type": "text", "text": fmt.Sprintf("Crate %d: %s", k, strings.Repeat("eleven quinces, four kilos; ", 20))}}}})
		parent = fmt.Sprintf("a%d", k)
	}
	return records
}

// TestPipefallsOwnRendererHandsOver: with no stand-in, the previous agent is
// rendered in the hook's own process, and its parts go in whole and in order,
// the rendering byte for byte.
func TestPipefallsOwnRendererHandsOver(t *testing.T) {
	p := fixture.New(t, 0)
	p.Set("PIPEFALL_TEST_STANDIN", "")
	p.Define("builder", "", "")
	p.Agent("old", "builder", false, nil, 0, crates(60)...)
	done := start(t, p, "new", "builder", parts.Count)
	texts := inserted(t, done)
	rendering := p.Rendering()
	pieces := parts.Cut(rendering)
	if got := keys(texts); len(pieces) < 3 || !slices.Equal(got, upTo(len(pieces))) {
		t.Fatalf("inserted %v of %d", got, len(pieces))
	}
	exactly(t, p.Rendering(), texts, upTo(len(pieces)))
	if !inOrder(t, p, "new", upTo(len(pieces))) {
		t.Error("the parts did not end in order")
	}
	body := strings.TrimSuffix(rendering, "\n")
	if last := body[strings.LastIndex(body, "\n")+1:]; !strings.Contains(rendering, "Weigh crate 59 of quinces.") ||
		!strings.HasPrefix(last, "\U000025CF Crate 59: eleven quinces") || strings.Contains(rendering, "Resuming") {
		t.Errorf("the rendering is not the previous agent's, ending on its last words: %q", rendering[max(0, len(rendering)-600):])
	}
}

// TestAgentsSideBySideAreAllHandedOn: with no stand-in, six agents of a charge
// started at once, each handed the one before them, and one that outlived a
// later one, are all in what the next agent is given, each once, in the order
// they ended. Of an agent still at work, the task it has finished is, and at the end
// the next is told which it is on; once it ends, it is there whole, for the agent after,
// who is told of no one.
func TestAgentsSideBySideAreAllHandedOn(t *testing.T) {
	p := fixture.New(t, 0)
	p.Set("PIPEFALL_TEST_STANDIN", "")
	p.Define("builder", "", "")
	p.Live("s1")
	clock := func(hour, minute int) time.Time { return time.Date(2026, 3, 1, hour, minute, 0, 0, time.UTC) }
	builder := func(session, id string, at time.Time) *made.Log {
		return made.Agent(t, p.Folder, session, id, "builder", p.Real).At(at)
	}
	builder("s1", "zero", clock(9, 0)).Asked("Build zero.").HandedBack("Zero is built.")
	handed := "# Context for continuing this work\n\nmade up\n\n# Session: Build zero.\n- session: `agent-zero`\n\n\U000025CF Handed on.\n"
	want := []string{"agent-zero"}
	for i, id := range []string{"cc", "aa", "ff", "bb", "ee", "dd"} {
		builder([]string{"s1", "s2"}[i%2], id, clock(10, 0)).Inserted("SubagentStart", "handover", handed).
			Asked("Build " + id + ".").At(clock(11, 5*i)).HandedBack("Report of " + id + ".")
		want = append(want, "agent-"+id)
	}
	long := builder("s2", "long", clock(10, 0)).Inserted("SubagentStart", "handover", handed).Asked("Build long.").Said("Half of long.")
	busy := builder("s1", "busy", clock(10, 0)).Inserted("SubagentStart", "handover", handed).Asked("Build busy.").HandedBack("The walls of busy.").
		At(clock(10, 30)).Asked("Build its roof.").Said("Half of the roof.")
	want = slices.Insert(want, 1, "agent-busy") // as far as its report, before the others'
	long.At(clock(12, 0)).HandedBack("Report of long.")
	want = append(want, "agent-long")

	given := func(id string) string {
		texts := inserted(t, start(t, p, id, "builder", 8))
		var all []string
		for _, part := range keys(texts) {
			all = append(all, texts[part])
		}
		return parts.Join(all)
	}
	doc := given("new")
	if got := logs.SessionIDs(doc); !slices.Equal(got, want) {
		t.Errorf("the next agent is handed %v, want %v; errors.log:\n%s", got, want, errorsLogged(p))
	}
	for _, id := range []string{"cc", "aa", "ff", "bb", "ee", "dd", "long"} {
		if n := strings.Count(doc, "Report of "+id+"."); n != 1 {
			t.Errorf("the report of %s is there %d times", id, n)
		}
	}
	if strings.Contains(doc, "Half of the roof.") || strings.Contains(doc, "Handed on.") {
		t.Error("the unfinished task of an agent still running, or a handover, was handed on")
	}
	record, note, _ := strings.Cut(doc, atWork)
	if !strings.HasSuffix(record, "Report of long.") || !strings.HasPrefix(note, ", `agent-busy`, is at work right now, on this task:**\n\n\U0000276F Build its roof.\n\n") ||
		strings.Count(record, "The walls of busy.") != 1 || strings.Contains(record, "Build its roof.") {
		t.Errorf("of the one at work, the next is told %q, after %q", note, record[max(0, len(record)-300):])
	}
	busy.At(clock(13, 0)).HandedBack("Report of busy.")
	doc = given("newer")
	if got := logs.SessionIDs(doc); !slices.Equal(got, append(slices.Delete(want, 1, 2), "agent-busy")) || !strings.Contains(doc, "Half of the roof.") ||
		!strings.HasSuffix(doc, "Report of busy.\n") {
		t.Errorf("once it ended: %v; errors.log:\n%s", got, errorsLogged(p))
	}
}

// atWork opens what a transcript says at its end of another agent at work.
const atWork = "\n\n**Another agent of your charge"

// TestASecondAgentWhileTheFirstIsAtWork: with no stand-in, a charge whose first agent is
// on its first task has nothing to hand on, and the second is told of the first, as the
// parts put it in; the third, of what the first is on by then.
func TestASecondAgentWhileTheFirstIsAtWork(t *testing.T) {
	p := fixture.New(t, 0)
	p.Set("PIPEFALL_TEST_STANDIN", "")
	p.Define("builder", "", "")
	p.Live("s1")
	first := made.Agent(t, p.Folder, "s1", "first", "builder", p.Real).Asked("Build the walls.").Said("Half of the walls.")
	tellsOf(t, p, "second", "\n\n\U0000276F Build the walls.\n\n**That")
	first.Asked("Of brick, please.").Said("Half of the walls, of brick.")
	tellsOf(t, p, "third", "\n\n\U0000276F Build the walls.\n\n\U0000276F Of brick, please.\n\n**That")
	if logged := errorsLogged(p); logged != "" {
		t.Errorf("errors.log: %s", logged)
	}
}

// tellsOf checks that an agent that starts is given nothing but what the charge's first
// agent is on, whole, as its transcript has it.
func tellsOf(t *testing.T, p *fixture.Project, id, task string) {
	t.Helper()
	texts := inserted(t, start(t, p, id, "builder", 8))
	doc := string(must(os.ReadFile(renderedOf(t, p, id).Transcript)))
	exactly(t, doc, texts, upTo(1))
	if !strings.HasPrefix(doc, logs.PreambleHeads[0]+atWork+", `agent-first`, is at work right now, on this task:**"+task) || strings.Contains(doc, "Half of") {
		t.Errorf("%s is given:\n%s", id, doc)
	}
}

// TestADozenSideBySideGoInWholeForEachThatStartsAfterThem: with no stand-in, a
// dozen agents started together come to more than the size, and all their work
// goes in, whole, for the next agent; and for another that starts while that one
// is at work, which has nothing to hand on yet. Once it has ended, the agent
// after is given what it did, and fills up with the newest of the dozen.
func TestADozenSideBySideGoInWholeForEachThatStartsAfterThem(t *testing.T) {
	p := fixture.New(t, 0)
	p.Set("PIPEFALL_TEST_STANDIN", "")
	p.Define("builder", "", "")
	p.Live("s1")
	clock := func(hour, minute int) time.Time { return time.Date(2026, 3, 1, hour, minute, 0, 0, time.UTC) }
	builder := func(id string, at time.Time) *made.Log {
		return made.Agent(t, p.Folder, "s1", id, "builder", p.Real).At(at)
	}
	// given is what an agent starting now is handed: the parts that go in,
	// which joined are one of the transcripts rendered, byte for byte.
	given := func(id string, entries int) string {
		t.Helper()
		texts := inserted(t, start(t, p, id, "builder", entries))
		var in []string
		for _, part := range keys(texts) {
			in = append(in, texts[part])
		}
		doc := parts.Join(in)
		for _, path := range leftBehind(t, p, "*-parts*.md") {
			if data, err := os.ReadFile(path); err == nil && string(data) == doc {
				return doc
			}
		}
		t.Fatalf("what %s is given, in %d parts, is no transcript rendered; errors.log:\n%s", id, len(in), errorsLogged(p))
		return ""
	}
	whole := func(doc string, turns int, ids ...string) {
		t.Helper()
		for _, id := range ids {
			if n := strings.Count(doc, "Counted "+id+" "); n != turns {
				t.Errorf("%d of the %d turns of %s went in", n, turns, id)
			}
		}
	}
	builder("zero", clock(8, 0)).Turns(5, "zero").HandedBack("Zero is built.")
	var dozen, all []string
	for i := range 12 {
		id := fmt.Sprintf("d%02d", i+1)
		builder(id, clock(9, 0)).Turns(65, id).At(clock(11, i)).HandedBack(id + " is built.")
		dozen, all = append(dozen, id), append(all, "agent-"+id)
	}
	doc := given("next", 12)
	if got := logs.SessionIDs(doc); !slices.Equal(got, all) || strings.Count(doc, "\n") < targs.DefaultAround+300 {
		t.Errorf("the next agent is handed %v, %d lines", got, strings.Count(doc, "\n"))
	}
	whole(doc, 65, dozen...)
	next := builder("next", clock(12, 0)).Asked("Build next.").Turns(20, "next")
	// With another count of entries, the transcript is made again, not reused.
	if doc := given("beside", 13); !slices.Equal(logs.SessionIDs(doc), all) {
		t.Errorf("the one beside it is handed %v", logs.SessionIDs(doc))
	} else {
		whole(doc, 65, dozen...)
	}
	next.At(clock(13, 0)).HandedBack("Next is built.")
	doc = given("after", 12)
	got := logs.SessionIDs(doc)
	if n := len(got) - 1; n < 8 || n > 11 || !slices.Equal(got, append(slices.Clone(all[12-n:]), "agent-next")) || !strings.HasSuffix(doc, "Next is built.\n") {
		t.Errorf("the one after is handed %v", got)
	}
	whole(doc, 20, "next")

	// Too much for the entries there are: every agent is named, the oldest
	// turns are left out where they were, and the rest still goes in exactly.
	wide := strings.Repeat("a wide line, ", 80)
	for i := range 6 {
		id := fmt.Sprintf("w%02d", i+1)
		l := builder(id, clock(14, 0))
		l.Many(20, func(k int) {
			l.Asked(fmt.Sprintf("Count %s %d.", id, k+1)).Said(fmt.Sprintf("Counted %s %d: %s", id, k+1, wide))
		})
		l.At(clock(15, i)).HandedBack(id + " is built.")
	}
	doc = given("crowded", 8)
	if got := logs.SessionIDs(doc); !slices.Equal(got, []string{"agent-w01", "agent-w02", "agent-w03", "agent-w04", "agent-w05", "agent-w06"}) ||
		len(parts.Cut(doc)) != 8 || !strings.Contains(doc, "**Left out for length.** The ") || !strings.Contains(doc, ", all of agent-w01's record, ") {
		t.Errorf("in 8 entries: %v, %d parts", got, len(parts.Cut(doc)))
	}
	whole(doc, 0, "w01")
	whole(doc, 20, "w05", "w06")
}

// TestAWordForWordStretchIsKeptWithinTheEntries: a previous agent that never
// compacted is word for word, which the cap can't shorten. The renderer keeps
// it within the hook's entries by leaving out its oldest turns, marked; every
// part goes in, and the parts are the rendering byte for byte. pipefall drops
// no part.
func TestAWordForWordStretchIsKeptWithinTheEntries(t *testing.T) {
	p := fixture.New(t, 0)
	p.Set("PIPEFALL_TEST_STANDIN", "")
	p.Define("builder", "", "")
	p.Agent("old", "builder", false, nil, 0, crates(400)...)
	done := start(t, p, "new", "builder", 5)
	texts := inserted(t, done)
	rendering := p.Rendering()
	if got := keys(texts); !slices.Equal(got, upTo(5)) {
		t.Fatalf("inserted %v; errors.log:\n%s", got, errorsLogged(p))
	}
	exactly(t, p.Rendering(), texts, upTo(5))
	if !strings.Contains(rendering, "**Left out for length.**") || strings.Contains(rendering, "Crate 0: ") ||
		!strings.Contains(rendering, "Weigh crate 399 of quinces.") {
		t.Error("the oldest turns were not left out, marked, or the newest went")
	}
	if !inOrder(t, p, "new", upTo(5)) {
		t.Error("the parts did not end in order")
	}
}
