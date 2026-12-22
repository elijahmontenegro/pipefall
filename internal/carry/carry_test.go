package carry

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/parts"
)

func TestMain(m *testing.M) {
	Transcript = fixture.Transcript
	os.Exit(m.Run())
}

// folderOf is the project's folder of renderings.
func folderOf(t *testing.T, p *fixture.Project) string {
	t.Helper()
	folder, err := Renderings(p.Folder, DataRoot(""))
	if err != nil {
		t.Fatal(err)
	}
	return folder
}

// whole is a lineage of the logs at paths, each as far as it goes.
func whole(t *testing.T, paths ...string) (l charge.Lineage) {
	t.Helper()
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		l.Ended = append(l.Ended, charge.Agent{Upto: logs.Upto{Path: p, Size: info.Size()}})
	}
	return l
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
	lineage := whole(t, p.Agent("older", "builder", true, nil, time.Hour), p.Agent("old", "builder", true, nil, 0))
	folder := folderOf(t, p)
	var wg sync.WaitGroup
	texts := make([]string, 8)
	for i := range texts {
		wg.Go(func() {
			text, err := Render(lineage, parts.Count, folder)
			if err != nil {
				t.Error(err)
			}
			texts[i] = text
		})
	}
	wg.Wait()
	// Read exactly as written: the stand-in writes Windows line ends.
	written, _ := os.ReadFile(filepath.Join(folder, Stem(lineage, parts.Count)+".md"))
	for _, text := range texts {
		if text != texts[0] || text != string(written) || !strings.HasSuffix(text, "\r\n") {
			t.Fatal("the renderings differ, or were not read exactly as written")
		}
	}
	if got := p.Renders(); !slices.Equal(got, []string{"agent-older.jsonl agent-old.jsonl parts=" + strconv.Itoa(parts.Count)}) {
		t.Errorf("renders: %v", got)
	}
	if left, _ := filepath.Glob(filepath.Join(folder, "*.lock")); len(left) > 0 {
		t.Errorf("locks left: %v", left)
	}
	if left, _ := filepath.Glob(filepath.Join(folder, "*.making")); len(left) > 0 {
		t.Errorf("half-made files left: %v", left)
	}
}

// TestALockFreedAsItIsTakenRendersNothingAgain: the part that held the lock
// finishes between another's look for the rendering and its try for the
// lock. The other then takes a free lock, and reads the rendering rather
// than make it again (a handover test once caught two renders under load).
func TestALockFreedAsItIsTakenRendersNothingAgain(t *testing.T) {
	p := fixture.New(t, 50)
	p.Setenv()
	lineage := whole(t, p.Agent("old", "builder", true, nil, 0))
	folder := folderOf(t, p)
	finished := false
	beforeLock = func() {
		if !finished {
			finished = true
			os.WriteFile(filepath.Join(folder, Stem(lineage, parts.Count)+".md"), []byte("made by the part before\n"), 0o644)
		}
	}
	t.Cleanup(func() { beforeLock = func() {} })
	text, err := Render(lineage, parts.Count, folder)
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

// TestALineageIsFoundOnceForAStart: the parts of one agent's start all work
// from the lineage the first of them found, though an agent of the charge ends
// while they are starting: parts of two transcripts would make neither.
// Another start finds its own.
func TestALineageIsFoundOnceForAStart(t *testing.T) {
	folder := t.TempDir()
	var asked atomic.Int64
	find := func() charge.Lineage {
		n := asked.Add(1)
		return charge.Lineage{
			Ended:   []charge.Agent{{Upto: logs.Upto{Path: filepath.Join(folder, "s", "subagents", "agent-a.jsonl"), Size: 100 * n}, Ended: time.Date(2026, 3, 1, 9, 0, 0, 5000, time.UTC)}},
			Running: []charge.Agent{{Upto: logs.Upto{Path: "agent-b.jsonl"}}},
		}
	}
	var wg sync.WaitGroup
	found := make([]charge.Lineage, 12)
	for i := range found {
		wg.Go(func() {
			l, err := Lineage(folder, "new", find)
			if err != nil {
				t.Error(err)
			}
			found[i] = l
		})
	}
	wg.Wait()
	for _, l := range found {
		if len(l.Ended) != 1 || l.Ended[0].Size != 100 || l.Ended[0].ID() != "agent-a" || l.Ended[0].Session() != "s" ||
			!l.Ended[0].Ended.Equal(find().Ended[0].Ended) || len(l.Running) != 1 {
			t.Fatalf("a part's lineage: %+v", l)
		}
	}
	before := asked.Load()
	if l, err := Lineage(folder, "newer", find); err != nil || asked.Load() != before+1 || l.Ended[0].Size != 100*(before+1) {
		t.Errorf("another start's lineage: %+v, %v", l, err)
	}
	// One with no agents is a lineage too.
	if l, err := Lineage(folder, "first", func() charge.Lineage { return charge.Lineage{} }); err != nil || len(l.Ended) != 0 {
		t.Errorf("a charge's first agent: %+v, %v", l, err)
	}
}

// TestAFailureToMakeAFileLetsTheNextTry: what can't be made leaves no lock
// and nothing in its place, nor does a panic, which the hook recovers.
func TestAFailureToMakeAFileLetsTheNextTry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "made.txt")
	if _, err := once(path, func(string) error { return errors.New("not today") }); err == nil || err.Error() != "not today" {
		t.Errorf("the failure is not said: %v", err)
	}
	func() {
		defer func() { recover() }()
		once(path, func(string) error { panic("not today either") })
	}()
	if got, err := once(path, func(staging string) error { return os.WriteFile(staging, []byte("made"), 0o644) }); err != nil || got != "made" {
		t.Errorf("after a failure: %q, %v", got, err)
	}
}

// TestTheRendererIsPipefallsOwn renders an agent's log with nothing on the
// path to run: no interpreter, no outside tool. The document holds what the
// agent was asked and said, ends on its last words with nothing after them,
// and has the whole record beside it.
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
	folder := folderOf(t, p)
	text, err := Render(whole(t, log), parts.Count, folder)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(text, "# Context for continuing this work") || !strings.Contains(text, "Weigh the quinces.") ||
		!strings.HasSuffix(text, "\U000025CF Eleven quinces, four kilos.\n") || strings.Contains(text, "Resuming") {
		t.Errorf("the rendering:\n%s", text)
	}
	if whole, _ := filepath.Glob(filepath.Join(folder, "*_transcript_all.md")); len(whole) != 1 {
		t.Errorf("whole records beside it: %v", whole)
	}
}

// TestARenderingIsNamedForAllItRenders: a rendering is reused until any log of
// its lineage has grown, not only the newest, until an agent is added to it,
// or until pipefall changes, which is known by its file's time.
func TestARenderingIsNamedForAllItRenders(t *testing.T) {
	p := fixture.New(t, 0)
	older, old := p.Agent("older", "builder", true, nil, 0), p.Agent("old", "builder", true, nil, 0)
	lineage := whole(t, older, old)
	name := Stem(lineage, parts.Count)
	if !strings.HasPrefix(name, "agent-old-") || !strings.HasSuffix(name, "-parts40") || name != Stem(whole(t, older, old), parts.Count) {
		t.Errorf("the name: %q", name)
	}
	names := map[string]string{"the lineage": name, "without the older": Stem(whole(t, old), parts.Count),
		"with other parts": Stem(lineage, 12)}
	grown := whole(t, older, old)
	grown.Ended[0].Size += 10
	names["the older log grown"] = Stem(grown, parts.Count)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(exe, info.ModTime(), info.ModTime().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chtimes(exe, info.ModTime(), info.ModTime()) })
	names["another build"] = Stem(lineage, parts.Count)
	seen := map[string]string{}
	for what, n := range names {
		if other, twice := seen[n]; twice {
			t.Errorf("%s and %s have one name: %q", what, other, n)
		}
		seen[n] = what
	}
}
