package charge

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/parts"
)

func TestMain(m *testing.M) {
	Transcript = fixture.Transcript
	os.Exit(m.Run())
}

func TestFrontmatterReadsTheSimpleLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.md")
	os.WriteFile(path, []byte("---\r\nname: builder\r\ndescription: \"quoted: with a colon\" \r\n"+
		"  indented: no\r\n\tTabbed: no\r\nmemory: 'user'\r\nempty:\r\n: no key\r\n---\r\nafter: no\r\n"), 0o644)
	got := Frontmatter(path)
	want := map[string]string{"name": "builder", "description": "quoted: with a colon", "memory": "user", "empty": ""}
	if len(got) != len(want) {
		t.Fatalf("Frontmatter: %q", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %q, want %q", k, got[k], v)
		}
	}
	os.WriteFile(path, []byte("no frontmatter\n---\nname: x\n"), 0o644)
	if got := Frontmatter(path); len(got) != 0 {
		t.Errorf("a file without frontmatter: %q", got)
	}
}

func TestFindTakesTheFirstDefinitionThatNamesTheType(t *testing.T) {
	p := fixture.New(t, 10)
	p.Setenv()
	p.Define("builder", "pipefall: yes\npipefall-sessions: 0", "")
	p.Define("builder", "pipefall: true", filepath.Join(p.Claude, "agents"))
	p.Define("reviewer", "pipefall: false", "")
	p.Define("reviewer", "pipefall: true", filepath.Join(p.Claude, "agents"))
	p.Define("person", "pipefall: ON\npipefall-sessions: five", filepath.Join(p.Claude, "agents"))
	c := Find("builder", p.Project)
	if c == nil || c.Sessions != 1 || c.Memory != "local" || !strings.HasPrefix(c.Definition, p.Project) {
		t.Errorf("builder: %+v", c)
	}
	if c := Find("reviewer", p.Project); c != nil {
		t.Errorf("the project's definition says no charge, and it decides: %+v", c)
	}
	if c := Find("person", p.Project); c == nil || c.Sessions != Sessions {
		t.Errorf("person: %+v", c)
	}
	if c := Find("Explore", p.Project); c != nil {
		t.Errorf("an agent with no definition: %+v", c)
	}
	if c := Find("", p.Project); c != nil {
		t.Errorf("an agent with no type: %+v", c)
	}
	if got := c.MemoryIndex(p.Project); got != filepath.Join(p.Project, ".claude", "agent-memory-local", "builder", "MEMORY.md") {
		t.Errorf("MemoryIndex: %q", got)
	}
}

func TestPreviousLogIsTheLatestOfTheType(t *testing.T) {
	p := fixture.New(t, 10)
	p.Setenv()
	p.Agent("older", "builder", true, nil, 10*time.Minute)
	old := p.Agent("old", "builder", true, []byte("\x00\x00\x00"), time.Minute)
	p.Agent("other", "reviewer", true, nil, 0)
	unread := p.Agent("unread", "builder", true, []byte("[]"), 2*time.Minute)
	if got := PreviousLog(p.Folder, "builder", "new"); got != old {
		t.Errorf("PreviousLog: %q", got)
	}
	if got := PreviousLog(p.Folder, "builder", "old"); got != unread {
		t.Errorf("the agent starting is never its own predecessor, and a meta file that is not an object is read by the hook's mark: %q", got)
	}
	if got := PreviousLogBefore(p.Folder, "builder", "new", time.Now().Add(-5*time.Minute)); filepath.Base(got) != "agent-older.jsonl" {
		t.Errorf("PreviousLogBefore: %q", got)
	}
	if got := PreviousLog(p.Folder, "nobody", ""); got != "" {
		t.Errorf("a type with no agents: %q", got)
	}
}

// TestDataRootIsTheSharedStateFolder: both registrations keep their state
// in the own copy's folder, whatever CLAUDE_PLUGIN_DATA says; a tool's --data
// still wins.
func TestDataRootIsTheSharedStateFolder(t *testing.T) {
	config := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	t.Setenv("CLAUDE_PLUGIN_DATA", filepath.Join(config, "plugins", "data", "pipefall-pipefall"))
	if got, want := DataRoot(""), filepath.Join(config, "pipefall", "state"); got != want {
		t.Errorf("DataRoot: %q, want %q", got, want)
	}
	if got := DataRoot(filepath.Join(config, "given")); got != filepath.Join(config, "given") {
		t.Errorf("a given folder: %q", got)
	}
}

// TestRenderOnceForEveryoneWhoAsks: many asking at once get one rendering.
func TestRenderOnceForEveryoneWhoAsks(t *testing.T) {
	p := fixture.New(t, 50)
	p.Setenv()
	log := p.Agent("old", "builder", true, nil, 0)
	folder, err := Renderings(p.Folder, DataRoot(""))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	texts := make([]string, 8)
	for i := range texts {
		wg.Go(func() {
			text, err := Render(log, 3, folder)
			if err != nil {
				t.Error(err)
			}
			texts[i] = text
		})
	}
	wg.Wait()
	for _, text := range texts {
		if text != texts[0] || !strings.HasSuffix(text, "[Claude Resuming...]\n") || strings.Contains(text, "\r") {
			t.Fatal("the renderings differ, or were not read as text")
		}
	}
	if got := p.Renders(); !slices.Equal(got, []string{"agent-old.jsonl last=3 cap=" + strconv.Itoa(Lines)}) {
		t.Errorf("renders: %v", got)
	}
	stem, _ := RenderingStem(log, 3)
	if !strings.HasPrefix(stem, "agent-old-") || !strings.HasSuffix(stem, "-last3") {
		t.Errorf("stem: %q", stem)
	}
	if found, _ := filepath.Glob(filepath.Join(folder, "*.lock")); len(found) > 0 {
		t.Errorf("locks left: %v", found)
	}
}

// TestALockFreedAsItIsTakenRendersNothingAgain: the part that held the lock
// finishes between another's look for the rendering and its try for the
// lock. The other then takes a free lock, and reads the rendering rather
// than make it again (a handover test once caught two renders under load).
func TestALockFreedAsItIsTakenRendersNothingAgain(t *testing.T) {
	p := fixture.New(t, 50)
	p.Setenv()
	log := p.Agent("old", "builder", true, nil, 0)
	folder, err := Renderings(p.Folder, DataRoot(""))
	if err != nil {
		t.Fatal(err)
	}
	stem, err := RenderingStem(log, 3)
	if err != nil {
		t.Fatal(err)
	}
	finished := false
	beforeLock = func() {
		if !finished {
			finished = true
			os.WriteFile(filepath.Join(folder, stem+".md"), []byte("made by the part before\n"), 0o644)
		}
	}
	t.Cleanup(func() { beforeLock = func() {} })
	text, err := Render(log, 3, folder)
	if err != nil || text != "made by the part before\n" {
		t.Errorf("%q, %v", text, err)
	}
	if got := p.Renders(); len(got) > 0 {
		t.Errorf("rendered again: %v", got)
	}
	if found, _ := filepath.Glob(filepath.Join(folder, "*.lock")); len(found) > 0 {
		t.Errorf("locks left: %v", found)
	}
}

// TestTheRendererIsPipefallsOwn renders an agent's log with nothing on the
// path to run: no interpreter, no outside tool. The document holds what the
// agent was asked and said, ends where the next agent resumes, and has the
// whole record beside it.
func TestTheRendererIsPipefallsOwn(t *testing.T) {
	p := fixture.New(t, 0)
	p.Set("PIPEFALL_TEST_STANDIN", "")
	p.Setenv()
	t.Setenv("PATH", "")
	log := p.Agent("old", "builder", false, nil, 0,
		map[string]any{"type": "user", "uuid": "u1", "isSidechain": true, "timestamp": "2026-01-02T10:00:00Z",
			"message": map[string]any{"role": "user", "content": "Weigh the quinces."}},
		map[string]any{"type": "assistant", "uuid": "a1", "parentUuid": "u1", "isSidechain": true, "timestamp": "2026-01-02T10:01:00Z",
			"message": map[string]any{"role": "assistant", "model": "test-model",
				"content": []any{map[string]any{"type": "text", "text": "Eleven quinces, four kilos."}}}})
	folder, err := Renderings(p.Folder, DataRoot(""))
	if err != nil {
		t.Fatal(err)
	}
	text, err := Render(log, 3, folder)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(text, "# Context for continuing this work") || !strings.Contains(text, "Weigh the quinces.") ||
		!strings.Contains(text, "Eleven quinces, four kilos.") || !strings.HasSuffix(text, "[Claude Resuming...]\n") {
		t.Errorf("the rendering:\n%s", text)
	}
	if whole, _ := filepath.Glob(filepath.Join(folder, "*_transcript_all.md")); len(whole) != 1 {
		t.Errorf("whole records beside it: %v", whole)
	}
}

// TestARenderingIsNamedForThisBuild: a rendering is reused until the log or
// pipefall changes, and pipefall is known by its file's time.
func TestARenderingIsNamedForThisBuild(t *testing.T) {
	p := fixture.New(t, 0)
	log := p.Agent("old", "builder", true, nil, 0)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(exe)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := RenderingStem(log, 3)
	if err := os.Chtimes(exe, info.ModTime(), info.ModTime().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chtimes(exe, info.ModTime(), info.ModTime()) })
	after, _ := RenderingStem(log, 3)
	if before == after || !strings.HasSuffix(after, "-last3") {
		t.Errorf("a new build names its renderings anew: %q, %q", before, after)
	}
}

// document is a made-up handover of lines lines, cut into pieces.
func document(lines int) []string {
	var b strings.Builder
	b.WriteString("# Context for continuing this work\n")
	for n := range lines {
		fmt.Fprintf(&b, "line %05d of a made-up handover, said in words so the next agent knows it\n", n)
	}
	b.WriteString(parts.ResumeLine + "\n")
	return parts.Cut(b.String())
}

// budgetOf is a charge's budget with the log as it stands.
func budgetOf(t *testing.T, c *Charge, log string) Budget {
	t.Helper()
	info, err := os.Stat(log)
	if err != nil {
		t.Fatal(err)
	}
	return c.Budget(log, info.Size())
}

// TestABiggerPredecessorGetsABiggerHandover: the budget is a quarter of what
// the agent before held when it stopped, or of 200,000 tokens if it held less,
// so an agent that held 800K tokens hands over more than one that held 150K.
func TestABiggerPredecessorGetsABiggerHandover(t *testing.T) {
	p := fixture.New(t, 10)
	p.Setenv()
	p.Define("builder", "", "")
	big := p.Agent("big", "builder", true, nil, 0, fixture.Usage(800000))
	small := p.Agent("small", "builder", true, nil, 0, fixture.Usage(150000))
	c := Find("builder", p.Project)
	pieces := document(3000)
	if len(pieces) < 20 || len(pieces) > parts.Count {
		t.Fatalf("the document should need 20 to %d parts: %d", parts.Count, len(pieces))
	}
	bigBudget, smallBudget := budgetOf(t, c, big), budgetOf(t, c, small)
	if bigBudget.Held != 800000 || bigBudget.Tokens() != 200000 || smallBudget.Held != 150000 || smallBudget.Tokens() != 50000 {
		t.Fatalf("budgets: %+v %d, %+v %d", bigBudget, bigBudget.Tokens(), smallBudget, smallBudget.Tokens())
	}
	bigFits, smallFits := bigBudget.Count(pieces, parts.Count, "a.md"), smallBudget.Count(pieces, parts.Count, "a.md")
	t.Logf("of %d pieces, 800K fits %d and 150K fits %d", len(pieces), bigFits, smallFits)
	if bigFits != len(pieces) || smallFits >= bigFits || smallFits < 2 {
		t.Errorf("of %d pieces, 800K fits %d and 150K fits %d", len(pieces), bigFits, smallFits)
	}
	if want := parts.Fit(pieces, parts.Count, 50000*parts.CharsPerToken, parts.Label, "a.md"); smallFits != want {
		t.Errorf("150K fits %d, a quarter of 200,000 in UTF-16 units %d", smallFits, want)
	}
	if got := smallBudget.Says(c, small); got != "about 50,000 tokens, a quarter of 200,000 tokens, since agent-small.jsonl held 150,000 when it stopped, as its last reply's usage says" {
		t.Errorf("Says: %q", got)
	}
	if got := bigBudget.Says(c, big); got != "about 200,000 tokens, a quarter of the 800,000 tokens agent-big.jsonl held when it stopped, as its last reply's usage says" {
		t.Errorf("Says: %q", got)
	}
}

// TestAnAgentThatHeldLittleHandsOverAQuarterOf200K: an agent that finished
// its task early held little, though the one after it has a window of at
// least 200,000 tokens: a small handover goes in whole.
func TestAnAgentThatHeldLittleHandsOverAQuarterOf200K(t *testing.T) {
	p := fixture.New(t, 10)
	p.Setenv()
	p.Define("builder", "", "")
	c := Find("builder", p.Project)
	pieces := document(700)
	early := budgetOf(t, c, p.Agent("early", "builder", true, nil, 0, fixture.Usage(43043)))
	if early.Held != 43043 || early.Tokens() != 50000 {
		t.Fatalf("budget: %+v, %d tokens", early, early.Tokens())
	}
	if fits := early.Count(pieces, parts.Count, "a.md"); fits != len(pieces) {
		t.Errorf("%d of %d pieces go in", fits, len(pieces))
	}
	// A quarter of what it held alone would leave some out.
	if fits := parts.Fit(pieces, parts.Count, 43043/4*parts.CharsPerToken, parts.Label, "a.md"); fits >= len(pieces) {
		t.Fatalf("the document should need more than a quarter of 43,043 tokens: %d of %d pieces fit it", fits, len(pieces))
	}
	if got := early.Says(c, p.Folder); !strings.HasPrefix(got, "about 50,000 tokens, a quarter of 200,000 tokens, since ") ||
		!strings.Contains(got, " held 43,043 when it stopped") {
		t.Errorf("Says: %q", got)
	}
	// At 200,000 and over, what it held counts.
	if at := budgetOf(t, c, p.Agent("at", "builder", true, nil, 0, fixture.Usage(200000))); at.Tokens() != 50000 ||
		!strings.Contains(at.Says(c, "agent-at.jsonl"), "a quarter of the 200,000 tokens agent-at.jsonl held") {
		t.Errorf("200,000: %d tokens, %q", at.Tokens(), at.Says(c, "agent-at.jsonl"))
	}
}

// TestADefinitionCanSetTheShare: pipefall-share is a fraction of what the
// agent before held, above 0 and at most 1; anything else is the default, and
// says what is wrong.
func TestADefinitionCanSetTheShare(t *testing.T) {
	p := fixture.New(t, 10)
	p.Setenv()
	small := p.Agent("small", "builder", true, nil, 0, fixture.Usage(150000))
	pieces := document(3000)
	p.Define("builder", "", "")
	byDefault := budgetOf(t, Find("builder", p.Project), small).Count(pieces, parts.Count, "a.md")
	p.Define("builder", "pipefall: true\npipefall-share: 0.4", "")
	c := Find("builder", p.Project)
	b := budgetOf(t, c, small)
	// The share is of 200,000 tokens, as the agent held less.
	if c.Share != 0.4 || !c.ShareSet || c.ShareError != "" || b.Tokens() != 80000 {
		t.Fatalf("0.4: %+v, %d tokens", c, b.Tokens())
	}
	if fits := b.Count(pieces, parts.Count, "a.md"); fits <= byDefault {
		t.Errorf("0.4 fits %d parts, a quarter %d", fits, byDefault)
	}
	if got := b.Says(c, small); !strings.HasPrefix(got, "about 80,000 tokens, 0.4 (pipefall-share in "+c.Definition+") of 200,000 tokens, since agent-small.jsonl held 150,000") {
		t.Errorf("Says: %q", got)
	}
	for value, share := range map[string]float64{"1": 1, ".05": 0.05, " 0.5": 0.5, "'0.3'": 0.3} {
		p.Define("builder", "pipefall: true\npipefall-share: "+value, "")
		if c := Find("builder", p.Project); c.Share != share || !c.ShareSet || c.ShareError != "" {
			t.Errorf("%q: %+v", value, c)
		}
	}
	for _, value := range []string{"0", "1.5", "-0.25", "a third", "40%", "NaN", "Inf", ""} {
		p.Define("builder", "pipefall: true\npipefall-share: "+value, "")
		c := Find("builder", p.Project)
		if c.Share != Share || c.ShareSet || !strings.Contains(c.ShareError, "pipefall-share \""+value+"\" is not above 0 and at most 1") {
			t.Errorf("%q: %+v", value, c)
			continue
		}
		if got := budgetOf(t, c, small).Says(c, small); !strings.HasPrefix(got, "about 50,000 tokens, a quarter, the default (in "+c.Definition+", "+c.ShareError+") of 200,000 tokens") {
			t.Errorf("%q: Says %q", value, got)
		}
	}
}

// TestWithNoUsageTheBudgetIsAShareOfTheFloor: where the agent before's log
// records no usage, it counts as holding less than the floor: the smallest
// context window, whose share fits any agent.
func TestWithNoUsageTheBudgetIsAShareOfTheFloor(t *testing.T) {
	p := fixture.New(t, 10)
	p.Setenv()
	p.Define("builder", "", "")
	synthetic := map[string]any{"type": "assistant", "message": map[string]any{"model": "<synthetic>", "content": []any{},
		"usage": map[string]any{"input_tokens": 0, "cache_read_input_tokens": 0, "cache_creation_input_tokens": 0, "output_tokens": 0}}}
	log := p.Agent("quiet", "builder", true, nil, 0, synthetic)
	c := Find("builder", p.Project)
	b := budgetOf(t, c, log)
	if b.Held != 0 || b.Tokens() != parts.Floor/4 {
		t.Fatalf("budget: %+v, %d tokens", b, b.Tokens())
	}
	for _, lines := range []int{300, 5000} {
		pieces := document(lines)
		want := parts.Fit(pieces, parts.Count, parts.Floor/4*parts.CharsPerToken, parts.Label, "a.md")
		if got := b.Count(pieces, parts.Count, "a.md"); got != want || lines == 5000 && got >= len(pieces) {
			t.Errorf("%d pieces: %d go in, want %d, fewer than all", len(pieces), got, want)
		}
	}
	if got := b.Says(c, log); got != "about 50,000 tokens, a quarter of 200,000 tokens, since no reply in agent-quiet.jsonl records its usage" {
		t.Errorf("Says: %q", got)
	}
}
