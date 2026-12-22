package carry

import (
	"crypto/sha256"
	"errors"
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
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/proc"
	"github.com/elijahmontenegro/pipefall/internal/sent"
	"github.com/elijahmontenegro/pipefall/internal/transcript"
)

// placeOf is the project's place, made.
func placeOf(t *testing.T, p *fixture.Project) string {
	t.Helper()
	if err := os.MkdirAll(p.Place(), 0o755); err != nil {
		t.Fatal(err)
	}
	return p.Place()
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

// TestRenderOnceForEveryoneWhoAsks: many asking at once get one transcript.
func TestRenderOnceForEveryoneWhoAsks(t *testing.T) {
	p := fixture.New(t, 50)
	p.Setenv()
	lineage := whole(t, p.Agent("older", "builder", true, nil, time.Hour), p.Agent("old", "builder", true, nil, 0))
	place := placeOf(t, p)
	var wg sync.WaitGroup
	paths := make([]string, 8)
	for i := range paths {
		wg.Go(func() {
			path, err := Render(lineage, parts.Count, place)
			if err != nil {
				t.Error(err)
			}
			paths[i] = path
		})
	}
	wg.Wait()
	want := filepath.Join(place, Stem(lineage, parts.Count)+".md")
	for _, path := range paths {
		if path != want {
			t.Errorf("a transcript at %s, not %s", path, want)
		}
	}
	// Read exactly as written: the stand-in writes Windows line ends.
	written := must(os.ReadFile(want))
	if content, err := ReadPlaced(want); err != nil || content != string(written) || !strings.HasSuffix(content, "\r\n") {
		t.Errorf("not read exactly as written: %v", err)
	}
	if got := p.Renders(); !slices.Equal(got, []string{"agent-older.jsonl agent-old.jsonl parts=" + strconv.Itoa(parts.Count)}) {
		t.Errorf("renders: %v", got)
	}
	if left := leftBehind(t, p, "*.lock", "*.making", "*.tmp"); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

// TestALockFreedAsItIsTakenRendersNothingAgain: the run that held the lock
// finishes between another's look for the transcript and its try for the lock. The
// other then takes a free lock, and finds the transcript rather than make it again
// (a handover test once caught two renders under load).
func TestALockFreedAsItIsTakenRendersNothingAgain(t *testing.T) {
	p := fixture.New(t, 50)
	p.Setenv()
	lineage := whole(t, p.Agent("old", "builder", true, nil, 0))
	place := placeOf(t, p)
	finished := false
	beforeLock = func() {
		if !finished {
			finished = true
			os.WriteFile(filepath.Join(place, Stem(lineage, parts.Count)+".md"), []byte("made by the run before\n"), 0o644)
		}
	}
	t.Cleanup(func() { beforeLock = func() {} })
	path, err := Render(lineage, parts.Count, place)
	if err != nil || string(must(os.ReadFile(path))) != "made by the run before\n" {
		t.Errorf("%q, %v", path, err)
	}
	if got := p.Renders(); len(got) > 0 {
		t.Errorf("rendered again: %v", got)
	}
	if left := leftBehind(t, p, "*.lock"); len(left) > 0 {
		t.Errorf("locks left: %v", left)
	}
}

// TestARenderThatFailsLetsTheNextTry: a render that fails, or panics, which the
// hook recovers, leaves no lock and no transcript, and the next one makes it.
func TestARenderThatFailsLetsTheNextTry(t *testing.T) {
	p := fixture.New(t, 50)
	p.Setenv()
	lineage := whole(t, p.Agent("old", "builder", true, nil, 0))
	place := placeOf(t, p)
	t.Cleanup(func() { Transcript = fixture.Transcript })
	Transcript = func(charge.Lineage, ...string) (transcript.Written, error) {
		return transcript.Written{}, errors.New("not today")
	}
	if _, err := Render(lineage, parts.Count, place); err == nil || err.Error() != "not today" {
		t.Errorf("the failure is not said: %v", err)
	}
	Transcript = func(charge.Lineage, ...string) (transcript.Written, error) { panic("not today either") }
	func() {
		defer func() { recover() }()
		Render(lineage, parts.Count, place)
	}()
	Transcript = fixture.Transcript
	if path, err := Render(lineage, parts.Count, place); err != nil || !fileExists(path) {
		t.Errorf("after a failure: %q, %v", path, err)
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

// TestALockGivesWayToTheNextOnceItsHolderIsGone: a lock is held while the process
// that took it runs, however long that takes; one whose process died holding it is
// free, and so is one older than any render.
func TestALockGivesWayToTheNextOnceItsHolderIsGone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.lock")
	release, err := hold(path)
	if release == nil || err != nil {
		t.Fatalf("a free lock: %v", err)
	}
	if again, err := hold(path); again != nil || err != nil {
		t.Errorf("a lock that is held was taken: %v", err)
	}
	release()
	for what, make := range map[string]func(){
		"a dead process's": func() { parts.Mark(path, deadProcess(t).String()) },
		"an old one": func() {
			parts.Mark(path, proc.Self().String())
			os.Chtimes(path, time.Now(), time.Now().Add(-lockFor-time.Minute))
		},
		"an old one that names no process": func() {
			os.WriteFile(path, nil, 0o644)
			os.Chtimes(path, time.Now(), time.Now().Add(-lockFor-time.Minute))
		},
	} {
		make()
		if release, _ := hold(path); release != nil {
			t.Errorf("%s: taken before it was free", what)
		}
		if release, err = hold(path); release == nil {
			t.Fatalf("%s: not free: %v", what, err)
		}
		release()
	}
	if _, err := hold(filepath.Join(t.TempDir(), "no", "folder", "x.lock")); err == nil {
		t.Error("a lock that can't be made is not said")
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
	path, err := Render(whole(t, log), parts.Count, placeOf(t, p))
	if err != nil {
		t.Fatal(err)
	}
	text := must(ReadPlaced(path))
	if !strings.HasPrefix(text, "# Context for continuing this work") || !strings.Contains(text, "Weigh the quinces.") ||
		!strings.HasSuffix(text, "\U000025CF Eleven quinces, four kilos.\n") || strings.Contains(text, "Resuming") {
		t.Errorf("the rendering:\n%s", text)
	}
	if records := leftBehind(t, p, "*_transcript_all.md"); len(records) != 1 || !strings.Contains(text, "`"+records[0]+"`") {
		t.Errorf("whole records beside it, which the transcript names: %v", records)
	}
}

// TestATranscriptIsNamedForAllItRenders: a transcript is used again until any log
// of its lineage has grown, not only the newest, until an agent is added to it,
// until pipefall itself changes, or the join it cuts for. What the last agent of it
// was given back when it compacted is another one, though of the same logs.
func TestATranscriptIsNamedForAllItRenders(t *testing.T) {
	p := fixture.New(t, 0)
	p.Setenv()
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
	own := whole(t, older, old)
	own.Own = true
	names["for the last of them"] = Stem(own, parts.Count)
	mine := build
	t.Cleanup(func() { build = mine })
	build = func() []byte { return []byte("another build") }
	names["another build"] = Stem(lineage, parts.Count)
	build = mine
	if learned, err := sent.Learn("\n\n", "a log"); !learned || err != nil {
		t.Fatalf("%v, %v", learned, err)
	}
	names["with another join"] = Stem(lineage, parts.Count)
	seen := map[string]string{}
	for what, n := range names {
		if other, twice := seen[n]; twice {
			t.Errorf("%s and %s have one name: %q", what, other, n)
		}
		seen[n] = what
	}
}

// TestACopyOfPipefallIsTheSameBuild: what a person renders with `pipefall next`,
// through the copy they run by hand, is what the hooks' copy gives the agent. A
// build was once told by its file's time, which no two copies share, and the hook
// rendered again.
func TestACopyOfPipefallIsTheSameBuild(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	content := must(os.ReadFile(self))
	copied := filepath.Join(t.TempDir(), filepath.Base(self))
	if err := os.WriteFile(copied, content, 0o755); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(copied, time.Now(), time.Now().Add(-48*time.Hour))
	sum := sha256.Sum256(content)
	if string(build()) != string(sum[:]) {
		t.Error("a build is not told by what its file holds")
	}
	// The copy names the transcript as this one does: it runs this very test.
	p := fixture.New(t, 0)
	p.Setenv()
	log := p.Agent("old", "builder", true, nil, 0)
	cmd := exec.Command(copied, "-test.run=^TestTheNameACopyGives$", "-test.v")
	cmd.Env = append(os.Environ(), "PIPEFALL_TEST_NAME_OF="+log)
	out, err := cmd.CombinedOutput()
	if want := "names it " + Stem(whole(t, log), parts.Count); err != nil || !strings.Contains(string(out), want) {
		t.Errorf("the copy says %q, %v; %q was wanted", out, err, want)
	}
}

// TestTheNameACopyGives is TestACopyOfPipefallIsTheSameBuild's, run by the copy.
func TestTheNameACopyGives(t *testing.T) {
	if log := os.Getenv("PIPEFALL_TEST_NAME_OF"); log != "" {
		t.Log("names it " + Stem(whole(t, log), parts.Count))
	}
}
