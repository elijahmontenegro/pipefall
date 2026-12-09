package handover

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
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// TestMain lets the test binary stand in for the transcript tool, and run as
// the hook: as it is, with the wait for the part before taken out (the
// ordering's mutation check), or with a step that panics.
func TestMain(m *testing.M) {
	charge.Transcript = fixture.Transcript
	if wait, err := time.ParseDuration(os.Getenv("PIPEFALL_TEST_WAIT")); err == nil {
		parts.Wait = wait
	}
	// PIPEFALL_TEST_WAIT_PART=K=D shortens Wait for part K alone.
	if part, wait, ok := strings.Cut(os.Getenv("PIPEFALL_TEST_WAIT_PART"), "="); ok {
		if d, err := time.ParseDuration(wait); err == nil && slices.Index(os.Args, part) == slices.Index(os.Args, "--part")+1 {
			parts.Wait = d
		}
	}
	// One part, named by PIPEFALL_TEST_FAIL_PART, fails after its registration
	// has the claim, as a part's own read of the rendering could.
	if fails := os.Getenv("PIPEFALL_TEST_FAIL_PART"); fails != "" && slices.Contains(os.Args, fails) &&
		slices.Index(os.Args, fails) == slices.Index(os.Args, "--part")+1 {
		render = func(string, int, string) (string, error) { return "", errors.New("a part that fails, as asked") }
	}
	switch os.Getenv("PIPEFALL_TEST_ROLE") {
	case "hook":
		os.Exit(Main(os.Args[1:], os.Stdin, os.Stdout))
	case "hook-as": // a part of one registration: its binary is PIPEFALL_TEST_SELF
		own.Self = func() string { return os.Getenv("PIPEFALL_TEST_SELF") }
		os.Exit(Main(os.Args[1:], os.Stdin, os.Stdout))
	case "hook-unordered":
		follow = func(string, string, int) []int { return nil }
		os.Exit(Main(os.Args[1:], os.Stdin, os.Stdout))
	case "hook-panic":
		previousLog = func(string, string, string) string { panic("a step that panics, as asked") }
		os.Exit(Main(os.Args[1:], os.Stdin, os.Stdout))
	}
	os.Exit(m.Run())
}

// finished is one part's run: what it wrote, its exit status, and when it
// ended.
type finished struct {
	out   string
	code  int
	ended time.Time
}

// start runs every part of the hook at once, as Claude Code does, for an agent
// starting: in a random order unless one is given.
func start(t *testing.T, p *fixture.Project, id, agentType string, count int, role string, order []int) map[int]finished {
	t.Helper()
	event, _ := json.Marshal(map[string]string{
		"hook_event_name": "SubagentStart", "agent_type": agentType, "agent_id": id, "session_id": "session-1",
		"cwd": p.Real, "transcript_path": filepath.Join(p.Session, "subagents", "agent-"+id+".jsonl"),
	})
	if order == nil {
		order = make([]int, count)
		for i := range order {
			order[i] = i + 1
		}
		rand.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	done := map[int]finished{}
	for _, part := range order {
		cmd := exec.Command(self, "--part", strconv.Itoa(part), "--parts", strconv.Itoa(count))
		cmd.Env = append(p.Environ(), "PIPEFALL_TEST_ROLE="+role)
		cmd.Stdin = bytes.NewReader(event)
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
			code := 0
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				code = exit.ExitCode()
			} else if err != nil {
				code = -1
			}
			mu.Lock()
			done[part] = finished{out.String(), code, ended}
			mu.Unlock()
			if code != 0 || stderr.Len() > 0 {
				t.Errorf("part %d exited %d: %s", part, code, stderr.String())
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
		if strings.TrimSpace(f.out) == "" {
			continue
		}
		for i := 0; i < len(f.out); i++ {
			if f.out[i] > 0x7e || (f.out[i] < 0x20) {
				t.Fatalf("part %d wrote a byte outside printable ASCII at %d", part, i)
			}
		}
		var out struct {
			HookSpecificOutput struct {
				HookEventName     string `json:"hookEventName"`
				AdditionalContext string `json:"additionalContext"`
			} `json:"hookSpecificOutput"`
		}
		if err := json.Unmarshal([]byte(f.out), &out); err != nil {
			t.Fatalf("part %d: %v", part, err)
		}
		if out.HookSpecificOutput.HookEventName != "SubagentStart" {
			t.Fatalf("part %d: event %q", part, out.HookSpecificOutput.HookEventName)
		}
		texts[part] = out.HookSpecificOutput.AdditionalContext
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

// inOrder reports whether the parts listed went in one after another, as
// their own order notes show (fixture.FollowedInOrder), and logs why not.
func inOrder(t *testing.T, p *fixture.Project, id string, list []int) bool {
	t.Helper()
	err := p.FollowedInOrder(func(key string) bool { return strings.HasSuffix(key, "-"+id) }, list)
	if err != nil {
		t.Log(err)
	}
	return err == nil
}

// observe reports, without failing, where this test, an outside process as
// Claude Code is, learned of the parts listed ending out of order, and how
// late (fixture.Observe): the parts' own notes are what show the order.
func observe(t *testing.T, p *fixture.Project, id string, done map[int]finished, list []int) {
	t.Helper()
	ended := map[int]time.Time{}
	for part, f := range done {
		ended[part] = f.ended
	}
	p.Observe(func(key string) bool { return strings.HasSuffix(key, "-"+id) }, ended, list)
}

// body is a part's text after its label line.
func body(text string) string {
	_, rest, _ := strings.Cut(text, "\n")
	return rest
}

func leftBehind(t *testing.T, p *fixture.Project, pattern string) []string {
	found, err := filepath.Glob(filepath.Join(p.Data, "*", pattern))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestThePreviousAgentGoesInWholeInOrder(t *testing.T) {
	p := fixture.New(t, 1200)
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	done := start(t, p, "new", "builder", parts.Count, "hook", nil)
	texts := inserted(t, done)
	pieces := parts.Cut(p.Rendering())
	if len(pieces) < 10 {
		t.Fatalf("the document should need many parts, it needs %d", len(pieces))
	}
	if got := keys(texts); !slices.Equal(got, upTo(len(pieces))) {
		t.Fatalf("parts inserted: %v; errors.log:\n%s", got, errorsLogged(p))
	}
	var joined strings.Builder
	for _, part := range keys(texts) {
		if want := parts.Label(part, len(pieces)) + "\n" + pieces[part-1]; texts[part] != want {
			t.Errorf("part %d is not the document's piece %d under its label", part, part)
		}
		joined.WriteString(body(texts[part]))
	}
	if !inOrder(t, p, "new", upTo(len(pieces))) {
		t.Error("each part must finish after the one before it")
	}
	observe(t, p, "new", done, upTo(len(pieces)))
	if got := p.Renders(); !slices.Equal(got, []string{"agent-old.jsonl last=3 cap=" + strconv.Itoa(charge.Lines)}) {
		t.Errorf("rendered once for every part: %v", got)
	}
	if !strings.HasSuffix(strings.TrimRightFunc(joined.String(), text.IsSpace), parts.ResumeLine) {
		t.Error("the joined parts must end at the resume line")
	}
	if left := append(leftBehind(t, p, "*.pid"), leftBehind(t, p, "*.lock")...); len(left) > 0 {
		t.Errorf("markers left behind: %v", left)
	}
}

// TestTakingTheWaitOutBreaksTheOrder is the ordering's mutation check: without
// the wait for the part before, the parts no longer finish in order, and the
// check above sees it.
func TestTakingTheWaitOutBreaksTheOrder(t *testing.T) {
	p := fixture.New(t, 4000)
	p.Set("PIPEFALL_TEST_LINE", strings.Repeat("a wider line, ", 10)) // more parts than the budget holds, within the cap
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0, fixture.Usage(800000))
	reverse := upTo(parts.Count)
	slices.Reverse(reverse)
	for try := 1; try <= 3; try++ {
		done := start(t, p, "new-"+strconv.Itoa(try), "builder", parts.Count, "hook-unordered", reverse)
		total := len(inserted(t, done))
		if total < 30 {
			t.Fatalf("the document should need most parts, it needs %d", total)
		}
		if !inOrder(t, p, "new-"+strconv.Itoa(try), upTo(total)) {
			return
		}
	}
	t.Error("with the wait taken out, the parts still finished in order three times: the check cannot see disorder")
}

// without is list with one number taken out.
func without(list []int, n int) []int {
	return slices.DeleteFunc(slices.Clone(list), func(v int) bool { return v == n })
}

// TestAPartThatNeverComesIsShutOutAndSaid: a part that never starts, as one
// Claude Code didn't run or that died first, is waited for until Wait has
// passed. Then the part after it shuts it out and goes in with a note on its
// label that it is missing, and the rest follow in order; the part, starting
// late, says nothing. The part after it once gave up too, silently, and the
// next waited out Wait again: on Windows runners a handover went in as parts
// 1 to 10 and 13.
//
// Only part 4 waits less than Wait, and it starts once part 2 has said its
// piece: so its short wait is only ever for part 3. With a short wait for
// every part, a slow runner's start-up shut out parts that were only late.
func TestAPartThatNeverComesIsShutOutAndSaid(t *testing.T) {
	p := fixture.New(t, 1200)
	p.Set("PIPEFALL_TEST_WAIT_PART", "4=2s")
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	order := without(without(upTo(parts.Count), 3), 4)
	rand.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
	var done map[int]finished
	started := make(chan struct{})
	go func() {
		defer close(started)
		done = start(t, p, "new", "builder", parts.Count, "hook", order)
	}()
	agent := func(key string) bool { return strings.HasSuffix(key, "-new") }
	for deadline := time.Now().Add(2 * time.Minute); !p.Noted(agent, 2, "says"); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("part 2 never said its piece")
		}
	}
	four := start(t, p, "new", "builder", parts.Count, "hook", []int{4})
	<-started
	done[4] = four[4]
	texts := inserted(t, done)
	pieces := parts.Cut(p.Rendering())
	want := without(upTo(len(pieces)), 3)
	if got := keys(texts); !slices.Equal(got, want) {
		t.Fatalf("parts inserted: %v, want %v; errors.log:\n%s", got, want, errorsLogged(p))
	}
	if label, _, _ := strings.Cut(texts[4], "\n"); !strings.Contains(label, "[Part 3, before this one, is missing") {
		t.Errorf("part 4's label doesn't say part 3 is missing: %s", label)
	}
	if !inOrder(t, p, "new", want) {
		t.Error("the parts that went in did not end in order")
	}
	if late := inserted(t, start(t, p, "new", "builder", parts.Count, "hook", []int{3})); len(late) > 0 {
		t.Errorf("part 3, shut out, went in late: %v", keys(late))
	}
}

// TestAPartThatFailsKeepsTheOrder: a part that fails once its registration
// has the claim gives up its place, so the part after it goes on at once,
// with a note on its label that the part is missing, and the rest follow in
// order. The part after it once waited out Wait and gave up too.
func TestAPartThatFailsKeepsTheOrder(t *testing.T) {
	p := fixture.New(t, 1200)
	p.Set("PIPEFALL_TEST_FAIL_PART", "5")
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	began := time.Now()
	done := start(t, p, "new", "builder", parts.Count, "hook", nil)
	took := time.Since(began)
	texts := inserted(t, done)
	want := without(upTo(len(parts.Cut(p.Rendering()))), 5)
	if got := keys(texts); !slices.Equal(got, want) {
		t.Fatalf("parts inserted: %v, want %v; errors.log:\n%s", got, want, errorsLogged(p))
	}
	if label, _, _ := strings.Cut(texts[6], "\n"); !strings.Contains(label, "[Part 5, before this one, is missing") {
		t.Errorf("part 6's label doesn't say part 5 is missing: %s", label)
	}
	if !inOrder(t, p, "new", want) {
		t.Error("the parts that went in did not end in order")
	}
	if took > parts.Wait/2 { // the old way waited out Wait; a busy machine takes some tens of seconds
		t.Errorf("the handover took %s: a part waited for the one that failed", took)
	}
}

func TestAnotherAgentIsLeftAlone(t *testing.T) {
	p := fixture.New(t, 400)
	p.Define("builder", "", "")
	p.Agent("old", "Explore", true, nil, 0)
	if texts := inserted(t, start(t, p, "new", "Explore", 4, "hook", nil)); len(texts) > 0 {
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
	if texts := inserted(t, start(t, p, "new", "builder", 4, "hook", nil)); len(texts) > 0 {
		t.Errorf("inserted %v", keys(texts))
	}
}

func TestAResumedAgentIsGivenNothing(t *testing.T) {
	p := fixture.New(t, 400)
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, time.Minute)
	p.Agent("new", "builder", true, nil, 0)
	if texts := inserted(t, start(t, p, "new", "builder", 4, "hook", nil)); len(texts) > 0 {
		t.Errorf("inserted %v", keys(texts))
	}
}

func TestAChargesFirstAgentIsGivenNothing(t *testing.T) {
	p := fixture.New(t, 400)
	p.Define("builder", "", "")
	if texts := inserted(t, start(t, p, "new", "builder", 4, "hook", nil)); len(texts) > 0 {
		t.Errorf("inserted %v", keys(texts))
	}
}

func TestTheLatestEarlierAgentIsTheOne(t *testing.T) {
	p := fixture.New(t, 400)
	p.Define("builder", "", "")
	p.Agent("older", "builder", true, nil, 10*time.Minute)
	p.Agent("old", "builder", true, nil, time.Minute)
	p.Agent("another", "reviewer", true, nil, 0)
	texts := inserted(t, start(t, p, "new", "builder", parts.Count, "hook", nil))
	if !strings.Contains(texts[1], "agent-old.jsonl") {
		t.Error("the first part is not agent-old's")
	}
}

func TestAMetaFileOfNullBytesDoesNotHideAnAgent(t *testing.T) {
	p := fixture.New(t, 400)
	p.Define("builder", "", "")
	p.Agent("older", "builder", true, nil, 10*time.Minute)
	p.Agent("old", "builder", true, make([]byte, 40), time.Minute)
	texts := inserted(t, start(t, p, "new", "builder", parts.Count, "hook", nil))
	if !strings.Contains(texts[1], "agent-old.jsonl") {
		t.Error("the first part is not agent-old's")
	}
}

// TestWhatDoesNotFitIsSaidAndTheFirstAndNewestGoIn: when the handover has
// more pieces than parts, the first piece goes in, as its preamble says how to
// read the rest and where the whole record is, then the newest, ending where
// the agent resumes. The oldest after the first are left out, and the first
// part says how many and where the whole handover is.
func TestWhatDoesNotFitIsSaidAndTheFirstAndNewestGoIn(t *testing.T) {
	p := fixture.New(t, 400)
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	done := start(t, p, "new", "builder", 2, "hook", nil)
	texts := inserted(t, done)
	pieces := parts.Cut(p.Rendering())
	n := len(pieces)
	if n < 4 {
		t.Fatalf("the document should need more than three parts, it needs %d", n)
	}
	if got := keys(texts); !slices.Equal(got, []int{1, 2}) {
		t.Fatalf("inserted %v", got)
	}
	rendering := leftBehind(t, p, "*-last3.md")
	if len(rendering) != 1 {
		t.Fatalf("renderings: %v", rendering)
	}
	label, rest, _ := strings.Cut(texts[1], "\n")
	note := fmt.Sprintf(" [Parts 2 to %d, the oldest after this one, did not fit: %d of %d left out. They are in %s.]",
		n-1, n-2, n, rendering[0])
	if label != parts.Label(1, n)+note {
		t.Errorf("the first part's label: %q", label)
	}
	if rest != pieces[0] {
		t.Error("the first part is not the first piece")
	}
	if texts[2] != parts.Label(n, n)+"\n"+pieces[n-1] {
		t.Error("the second part is not the newest piece")
	}
	if !strings.HasSuffix(strings.TrimRightFunc(texts[2], text.IsSpace), parts.ResumeLine) {
		t.Error("the last part must end at the resume line")
	}
	if !inOrder(t, p, "new", []int{1, 2}) {
		t.Error("the parts must finish in order")
	}
	written, err := os.ReadFile(filepath.Join(p.Data, filepath.Base(p.Folder), "did-not-fit.txt"))
	if want := "agent-old.jsonl: " + strconv.Itoa(n) + " parts, 2 fit\n"; err != nil || string(written) != want {
		t.Errorf("did-not-fit.txt: %q, %v", written, err)
	}
}

// sized checks a start's parts against a budget of share of what the agent
// before held, or of 200,000 tokens if it held less: the first piece with its
// note, then the newest, as many as fit, ending at the resume line, in order.
// It gives how many went in, and of how many pieces.
func sized(t *testing.T, p *fixture.Project, id string, done map[int]finished, held int64, share float64) (int, int) {
	t.Helper()
	texts := inserted(t, done)
	pieces := parts.Cut(p.Rendering())
	n := len(pieces)
	rendering := leftBehind(t, p, "*-last3.md")
	if len(rendering) != 1 {
		t.Fatalf("renderings: %v", rendering)
	}
	budget := int(float64(max(held, parts.Floor))*share) * parts.CharsPerToken
	k := len(texts)
	if want := parts.Fit(pieces, parts.Count, budget, parts.Label, rendering[0]); k != want || k < 2 {
		t.Fatalf("%d of %d parts went in, the budget gives %d; errors.log:\n%s", k, n, want, errorsLogged(p))
	}
	if got := keys(texts); !slices.Equal(got, upTo(k)) {
		t.Fatalf("parts inserted: %v", got)
	}
	units := 0
	for entry := 1; entry <= k; entry++ {
		number := parts.Piece(entry, n, k)
		want := parts.Label(number, n) + "\n" + pieces[number-1]
		if entry == 1 {
			want = parts.Label(1, n) + parts.Note(n, k, rendering[0]) + "\n" + pieces[0]
		}
		if texts[entry] != want {
			t.Errorf("part %d is not piece %d under its label", entry, number)
		}
		units += parts.Units(texts[entry])
	}
	if units > budget {
		t.Errorf("the parts take %d UTF-16 units, over the budget of %d", units, budget)
	}
	if !strings.HasSuffix(strings.TrimRightFunc(texts[k], text.IsSpace), parts.ResumeLine) {
		t.Error("the last part must end at the resume line")
	}
	if !inOrder(t, p, id, upTo(k)) {
		t.Error("the parts must finish in order")
	}
	// A part with nothing to insert doesn't wait its turn: it ends long
	// before the last part that inserts, which waits for k-1 others.
	if k >= 4 {
		for entry, f := range done {
			if entry > k && !f.ended.Before(done[k].ended) {
				t.Errorf("part %d, with nothing to insert, ended after the last part that inserts", entry)
			}
		}
	}
	return k, n
}

// TestASixtyFourPartHandoverGoesInInOrder: an agent before that held enough
// passes on as many parts as there are entries for, 64: the first, then the
// newest 63, in order. Its transcript has the renderer's cap on its lines,
// long ones, as many as 64 parts can't hold whole.
func TestASixtyFourPartHandoverGoesInInOrder(t *testing.T) {
	p := fixture.New(t, 9000)
	p.Set("PIPEFALL_TEST_LINE", strings.Repeat("a long line, ", 24))
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0, fixture.Usage(900000))
	done := start(t, p, "new", "builder", parts.Count, "hook", nil)
	k, n := sized(t, p, "new", done, 900000, charge.Share)
	if k != parts.Count || parts.Count != 64 || n <= k {
		t.Errorf("%d of %d parts went in; 64, the most there are entries for, was wanted", k, n)
	}
	observe(t, p, "new", done, upTo(k))
	if got := p.Renders(); !slices.Equal(got, []string{"agent-old.jsonl last=3 cap=" + strconv.Itoa(charge.Lines)}) {
		t.Errorf("renders: %v", got)
	}
	if lines := linesIn(t, done); lines > charge.Lines+2 {
		t.Errorf("the parts hold %d lines, past the cap", lines)
	}
}

// linesIn is how many lines the parts of a start inserted, their labels left
// out.
func linesIn(t *testing.T, done map[int]finished) int {
	t.Helper()
	lines := 0
	for _, text := range inserted(t, done) {
		lines += strings.Count(body(text), "\n")
	}
	return lines
}

// TestAHandoverHasTheRenderersCap: the transcript is rendered with the
// renderer's own cap, about 2,000 lines, then fitted to the budget. An agent
// before that held 900,000 tokens has room for more, and passes on the newest
// lines of a longer record, as many as the cap leaves.
func TestAHandoverHasTheRenderersCap(t *testing.T) {
	p := fixture.New(t, 9000)
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0, fixture.Usage(900000))
	done := start(t, p, "new", "builder", parts.Count, "hook", nil)
	k, n := sized(t, p, "new", done, 900000, charge.Share)
	if got := p.Renders(); !slices.Equal(got, []string{"agent-old.jsonl last=3 cap=" + strconv.Itoa(charge.Lines)}) {
		t.Errorf("renders: %v", got)
	}
	if lines := linesIn(t, done); k != n || lines < charge.Lines-100 || lines > charge.Lines+2 {
		t.Errorf("%d of %d parts went in, holding %d lines; all of about %d were wanted", k, n, lines, charge.Lines)
	}
}

// TestTheHandoverIsSizedToWhatTheAgentBeforeHeld: the parts that go in fit in
// a quarter of what the agent before held when it stopped, as its last reply's
// usage says: the first piece, then the newest.
func TestTheHandoverIsSizedToWhatTheAgentBeforeHeld(t *testing.T) {
	p := fixture.New(t, 3000)
	p.Set("PIPEFALL_TEST_LINE", strings.Repeat("a wider line, ", 10)) // more parts than the budget holds, within the cap
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0, fixture.Usage(220000))
	if k, n := sized(t, p, "new", start(t, p, "new", "builder", parts.Count, "hook", nil), 220000, charge.Share); k <= 2 || k >= n {
		t.Errorf("%d of %d parts went in: some should be left out", k, n)
	}
	written, err := os.ReadFile(filepath.Join(p.Data, filepath.Base(p.Folder), "did-not-fit.txt"))
	if err != nil || !strings.HasPrefix(string(written), "agent-old.jsonl: ") {
		t.Errorf("did-not-fit.txt: %q, %v", written, err)
	}
	if logged := errorsLogged(p); logged != "" {
		t.Errorf("errors.log:\n%s", logged)
	}
}

// TestASmallHandoverGoesInWholeWhenTheAgentBeforeHeldLittle: an agent that
// finished its task at 43,043 tokens held little, though the one after it has
// a window of at least 200,000: the budget is a quarter of that, and a small
// handover goes in whole, where a quarter of 43,043 would leave most out.
func TestASmallHandoverGoesInWholeWhenTheAgentBeforeHeldLittle(t *testing.T) {
	p := fixture.New(t, 1200)
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0, fixture.Usage(43043))
	k, n := sized(t, p, "new", start(t, p, "new", "builder", parts.Count, "hook", nil), 43043, charge.Share)
	if k != n {
		t.Errorf("%d of %d parts went in", k, n)
	}
	if without := parts.Fit(parts.Cut(p.Rendering()), parts.Count, 43043/4*parts.CharsPerToken, parts.Label, "a.md"); without >= n {
		t.Errorf("a quarter of 43,043 tokens should leave some of %d pieces out: %d fit", n, without)
	}
}

// TestTheShareIsTheDefinitionsOrAQuarter: pipefall-share takes more or less of
// what the agent before held, or of 200,000 tokens if it held less; a share
// that is not one is the default, said once in errors.log.
func TestTheShareIsTheDefinitionsOrAQuarter(t *testing.T) {
	p := fixture.New(t, 1200)
	p.Agent("old", "builder", true, nil, 0, fixture.Usage(43043))
	p.Define("builder", "pipefall: true\npipefall-share: 1.5", "")
	byDefault, n := sized(t, p, "new", start(t, p, "new", "builder", parts.Count, "hook", nil), 43043, charge.Share)
	logged := errorsLogged(p)
	if strings.Count(logged, "pipefall-share \"1.5\" is not above 0 and at most 1, so the handover takes the default, 0.25") != 1 ||
		!strings.HasPrefix(logged, "new part 1, ") {
		t.Errorf("errors.log:\n%s", logged)
	}
	// A tenth of 200,000 tokens leaves some out, where a tenth of 43,043
	// would leave all but the first and the newest.
	p.Define("builder", "pipefall: true\npipefall-share: 0.1", "")
	if fewer, _ := sized(t, p, "newer", start(t, p, "newer", "builder", parts.Count, "hook", nil), 43043, 0.1); fewer >= byDefault || fewer <= 2 || byDefault != n {
		t.Errorf("of %d pieces, a tenth fits %d parts, a quarter %d", n, fewer, byDefault)
	}
}

func TestAChargeDefinedForThePersonCountsEverywhere(t *testing.T) {
	p := fixture.New(t, 400)
	p.Define("builder", "", filepath.Join(p.Claude, "agents"))
	p.Agent("old", "builder", true, nil, 0)
	if texts := inserted(t, start(t, p, "new", "builder", parts.Count, "hook", nil)); len(texts) == 0 {
		t.Error("nothing inserted")
	}
}

func TestAChargeMayAskForMoreSessions(t *testing.T) {
	p := fixture.New(t, 400)
	p.Define("builder", "pipefall: true\npipefall-sessions: 5", "")
	p.Agent("old", "builder", true, nil, 0)
	start(t, p, "new", "builder", parts.Count, "hook", nil)
	if got := p.Renders(); !slices.Equal(got, []string{"agent-old.jsonl last=5 cap=" + strconv.Itoa(charge.Lines)}) {
		t.Errorf("renders: %v", got)
	}
}

func TestAStartMadeTwiceRendersOnce(t *testing.T) {
	p := fixture.New(t, 400)
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	start(t, p, "new", "builder", parts.Count, "hook", nil)
	start(t, p, "newer", "builder", parts.Count, "hook", nil)
	if got := p.Renders(); !slices.Equal(got, []string{"agent-old.jsonl last=3 cap=" + strconv.Itoa(charge.Lines)}) {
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
	done := start(t, p, "new", "builder", parts.Count, "hook", nil)
	texts := inserted(t, done)
	document := p.Rendering()
	pieces := parts.Cut(document)
	if got := keys(texts); !slices.Equal(got, upTo(len(pieces))) {
		t.Fatalf("parts inserted: %v of %d", got, len(pieces))
	}
	var joined strings.Builder
	for _, part := range keys(texts) {
		if units := parts.Units(texts[part]); units >= parts.Cap {
			t.Errorf("part %d is %d UTF-16 units", part, units)
		}
		joined.WriteString(body(texts[part]))
	}
	if joined.String() != document {
		t.Error("the joined parts are not the document")
	}
	if !inOrder(t, p, "new", upTo(len(pieces))) {
		t.Error("each part must finish after the one before it")
	}
	over := false
	for _, piece := range codePointPieces(document, parts.Size) {
		if parts.Units(parts.Label(len(pieces), len(pieces))+"\n"+piece) >= parts.Cap {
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

func TestAFailingTranscriptToolIsSaidAndLogged(t *testing.T) {
	p := fixture.New(t, 400)
	p.Set("PIPEFALL_TEST_FAIL", "1")
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	texts := inserted(t, start(t, p, "new", "builder", 4, "hook", nil))
	if got := keys(texts); !slices.Equal(got, []int{1}) || !strings.Contains(texts[1], "errors.log") {
		t.Errorf("inserted %v: %q", got, texts[1])
	}
	logged, err := os.ReadFile(filepath.Join(p.Data, filepath.Base(p.Folder), "errors.log"))
	if err != nil {
		t.Fatal(err)
	}
	for part := 1; part <= 4; part++ {
		if !strings.Contains(string(logged), "new part "+strconv.Itoa(part)+",") {
			t.Errorf("errors.log has no entry for part %d", part)
		}
	}
}

// TestTheHookNeverExits2: whatever goes wrong, the hook exits 0 (start checks
// every exit status), writes errors.log, and a charge's first part says so.
func TestTheHookNeverExits2(t *testing.T) {
	p := fixture.New(t, 400)
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	texts := inserted(t, start(t, p, "new", "builder", 4, "hook-panic", nil))
	if got := keys(texts); !slices.Equal(got, []int{1}) || !strings.Contains(texts[1], "could not be made") {
		t.Errorf("inserted %v: %q", got, texts[1])
	}
	logged, err := os.ReadFile(filepath.Join(p.Data, filepath.Base(p.Folder), "errors.log"))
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
	} {
		cmd := exec.Command(self, c.args...)
		cmd.Env = append(p.Environ(), "PIPEFALL_TEST_ROLE=hook")
		cmd.Stdin = strings.NewReader(c.event)
		if err := cmd.Run(); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	logged, _ = os.ReadFile(filepath.Join(p.Data, "errors.log"))
	if got := strings.Count(string(logged), " part "); got < 3 {
		t.Errorf("pipefall's errors.log has %d entries, not 3: %q", got, logged)
	}
}

// TestPipefallsOwnRendererHandsOver: with no stand-in, the previous agent is
// rendered in the hook's own process, and its parts go in whole and in order.
func TestPipefallsOwnRendererHandsOver(t *testing.T) {
	p := fixture.New(t, 0)
	p.Set("PIPEFALL_TEST_STANDIN", "")
	p.Define("builder", "", "")
	var records []map[string]any
	var parent any
	for n := range 60 {
		records = append(records,
			map[string]any{"type": "user", "uuid": fmt.Sprintf("u%d", n), "parentUuid": parent, "isSidechain": true,
				"message": map[string]any{"role": "user", "content": fmt.Sprintf("Weigh crate %d of quinces.", n)}},
			map[string]any{"type": "assistant", "uuid": fmt.Sprintf("a%d", n), "parentUuid": fmt.Sprintf("u%d", n), "isSidechain": true,
				"message": map[string]any{"role": "assistant", "model": "test-model", "content": []any{
					map[string]any{"type": "text", "text": fmt.Sprintf("Crate %d: %s", n, strings.Repeat("eleven quinces, four kilos; ", 20))}}}})
		parent = fmt.Sprintf("a%d", n)
	}
	p.Agent("old", "builder", false, nil, 0, records...)
	done := start(t, p, "new", "builder", parts.Count, "hook", nil)
	texts := inserted(t, done)
	rendering := p.Rendering()
	pieces := parts.Cut(rendering)
	if got := keys(texts); len(pieces) < 3 || !slices.Equal(got, upTo(len(pieces))) {
		t.Fatalf("inserted %v of %d", got, len(pieces))
	}
	for _, part := range keys(texts) {
		if texts[part] != parts.Label(part, len(pieces))+"\n"+pieces[part-1] {
			t.Errorf("part %d differs", part)
		}
	}
	if !inOrder(t, p, "new", upTo(len(pieces))) {
		t.Error("the parts did not end in order")
	}
	if !strings.Contains(rendering, "Weigh crate 59 of quinces.") || !strings.HasSuffix(rendering, parts.ResumeLine+"\n") {
		t.Errorf("the rendering is not the previous agent's, ending where the next resumes: %q", rendering[max(0, len(rendering)-600):])
	}
}
