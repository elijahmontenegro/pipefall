package charge

import (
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
			text, err := Render(log, 3, parts.Count, folder)
			if err != nil {
				t.Error(err)
			}
			texts[i] = text
		})
	}
	wg.Wait()
	// Read exactly as written: the stand-in writes Windows line ends.
	written, _ := os.ReadFile(filepath.Join(folder, func() string { s, _ := RenderingStem(log, 3, parts.Count); return s }()+".md"))
	for _, text := range texts {
		if text != texts[0] || text != string(written) || !strings.HasSuffix(text, "[Claude Resuming...]\r\n") {
			t.Fatal("the renderings differ, or were not read exactly as written")
		}
	}
	if got := p.Renders(); !slices.Equal(got, []string{"agent-old.jsonl last=3 cap=" + strconv.Itoa(Lines) + " parts=" + strconv.Itoa(parts.Count)}) {
		t.Errorf("renders: %v", got)
	}
	stem, _ := RenderingStem(log, 3, parts.Count)
	if !strings.HasPrefix(stem, "agent-old-") || !strings.HasSuffix(stem, "-parts40-last3") {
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
	stem, err := RenderingStem(log, 3, parts.Count)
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
	text, err := Render(log, 3, parts.Count, folder)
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
	text, err := Render(log, 3, parts.Count, folder)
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
	before, _ := RenderingStem(log, 3, parts.Count)
	if err := os.Chtimes(exe, info.ModTime(), info.ModTime().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chtimes(exe, info.ModTime(), info.ModTime()) })
	after, _ := RenderingStem(log, 3, parts.Count)
	if before == after || !strings.HasSuffix(after, "-last3") {
		t.Errorf("a new build names its renderings anew: %q, %q", before, after)
	}
}
