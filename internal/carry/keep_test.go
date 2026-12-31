package carry

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/parts"
)

// files is every file under a folder, by its path from there, not through links.
func files(t *testing.T, root string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(root, path)
			found = append(found, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(found)
	return found
}

// age makes every file under a folder that old.
func age(t *testing.T, root string, old time.Duration) {
	t.Helper()
	at := time.Now().Add(-old)
	for _, f := range files(t, root) {
		if err := os.Chtimes(filepath.Join(root, f), at, at); err != nil {
			t.Fatal(err)
		}
	}
}

// TestWhatAStartAndACompactionLeaveIsKeptAMonth: everything a start and a restore
// leave in the project's place, the transcripts, the whole records and pipefall's
// own records, goes once it is 30 days old, and not before. errors.log stays.
func TestWhatAStartAndACompactionLeaveIsKeptAMonth(t *testing.T) {
	p := fixture.New(t, 500)
	p.Set("PIPEFALL_TEST_ORDERLOG", "")
	p.Set("PIPEFALL_TEST_WAIT", "2s")
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	log := sessionLog(t, p, "cli")
	start(t, p, "new", "builder", 8)
	launch(t, p, "handover", agentStart(p, "gap", "builder"), 8, without(upTo(8), 2, 5)) // markers stay
	prepare(t, p, log)
	compact(t, p, log, 8)
	p.Settle()
	os.WriteFile(filepath.Join(p.Place(), "errors.log"), []byte("what went wrong\n"), 0o644)
	os.Remove(filepath.Join(p.Place(), "runs.txt")) // the stand-in's own
	before := files(t, p.Place())
	for _, kind := range []string{"-parts8.md", "-parts40.md", "_transcript_all.md", ".event.json", ".rendered.json", ".verdict.json", ".done", ".pid"} {
		if !slices.ContainsFunc(before, func(f string) bool { return strings.HasSuffix(f, kind) }) {
			t.Errorf("no %s among what they left: %q", kind, before)
		}
	}
	age(t, p.Place(), Keep-time.Hour)
	Prune(p.Data, time.Now())
	if after := files(t, p.Place()); !slices.Equal(after, before) {
		t.Errorf("before a month is over, %q are left of %q", after, before)
	}
	age(t, p.Place(), Keep+time.Hour)
	Prune(p.Data, time.Now())
	if after := files(t, p.Place()); !slices.Equal(after, []string{"errors.log"}) {
		t.Errorf("once a month is over, these are left: %q", after)
	}
}

// TestWhatEarlierVersionsLeftGoesToo: up to 0.5 a handover's files were kept for
// good, and a restore's in a folder of their own.
func TestWhatEarlierVersionsLeftGoesToo(t *testing.T) {
	root := t.TempDir()
	const sid, event = "0a1b2c3d-0000-4000-8000-000000000001", "20261207T090000Z-0a0b0c0d"
	older := []string{
		"-work-app/agent-a2b4c6d8e0f1a3b5c-734-1765100000000000000-1765000000000000000-last3.md", // 0.1 to 0.4
		"-work-app/agent-a2b4c6d8e0f1a3b5c-734-1765100000000000000-1765000000000000000-parts40-last3.md",
		"-work-app/agent-a2b4c6d8e0f1a3b5c-734-1765100000000000000-1765000000000000000-last3.lock",
		"-work-app/agent-a2b4c6d8e0f1a3b5c-734-1765100000000000000-1765000000000000000-last3.rendering.md",
		"-work-app/agent-a2b4c6d8e0f1a3b5c-734-1765100000000000000-1765000000000000000-last3-a9.part12.pid",
		"-work-app/did-not-fit.txt",
		"-work-app/plant-the-orchard_agent-a2b4c6d8e0f1a3b5c+2_transcript_all.md",
		"-work-app/a_0a1b2c3d_transcript_all.md",
		"-work-app/agent-a2b4c6d8e0f1a3b5c-0011223344556677-1765000000000000000-parts40.md", // 0.5
		"-work-app/agent-a2b4c6d8e0f1a3b5c-0011223344556677-1765000000000000000-parts40.md.lock",
		"-work-app/agent-a2b4c6d8e0f1a3b5c-0011223344556677-1765000000000000000-parts40.md.making",
		"-work-app/a2b4c6d8e0f1a3b5c.lineage.json",
		"-work-app/a2b4c6d8e0f1a3b5c.lineage.json.making",
		"-work-app/start-a2b4c6d8e0f1a3b5c.part3.pid",
		"-work-app/start-a2b4c6d8e0f1a3b5c.part3.pid.4242.tmp",
		"-work-app/restore/" + sid + ".event.json",
		"-work-app/restore/" + sid + ".event.json.4242.tmp",
		"-work-app/restore/" + sid + "-" + event + ".rendered.json",
		"-work-app/restore/" + sid + "-" + event + ".consumed.json",
		"-work-app/restore/" + sid + "-" + event + ".failed.txt",
		"-work-app/restore/" + sid + "-" + event + ".part7.pid",
		"-work-app/restore/" + sid + "-" + event + ".part7.pid.tmp",
		"-work-app/restore/" + sid + ".late",
		"-work-app/restore/" + sid + ".lock",
		"-work-app/restore/" + sid + "/plant-the-orchard_0a1b2c3d_transcript_parts-40.md",
		"-work-app/restore/" + sid + "/plant-the-orchard_0a1b2c3d_transcript.md",
		"-work-app/restore/" + sid + "/plant-the-orchard_0a1b2c3d_transcript_all.md",
	}
	// Not pipefall's names, not a project's place, or errors.log: they stay,
	// however old they are.
	others := []string{
		"-work-app/errors.log",
		"-work-app/notes.md",
		"-work-app/my transcript.md",
		"-work-app/settings.json",
		"-work-app/notes/plant-the-orchard_0a1b2c3d_transcript_all.md",
		"-work-app/restore/notes.md",
		"-work-app/restore/errors.log",
		"-work-app/restore/" + sid + "/notes.md",
		"claims/agent-a2b4c6d8e0f1a3b5c",
		"claims/upkeep.lock",
		"missing/handover-a2b4c6d8e0f1a3b5c.json",
		"printed/" + sid + ".jsonl",
		"trial/0.5.0/4242-1765000000000000000.ok",
		"update/seen.json",
		"charges.json",
		"errors.log",
		"join.json",
	}
	for _, f := range append(slices.Clone(older), others...) {
		path := filepath.Join(root, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	emptied := filepath.Join(root, "-work-app", "restore", "0a1b2c3d-0000-4000-8000-000000000002")
	os.MkdirAll(emptied, 0o755)
	os.WriteFile(filepath.Join(emptied, "x_0a1b2c3d_transcript_all.md"), nil, 0o644)
	age(t, root, Keep+time.Hour)
	Prune(root, time.Now())
	slices.Sort(others)
	if left := files(t, root); !slices.Equal(left, others) {
		for _, f := range left {
			if !slices.Contains(others, f) {
				t.Errorf("left: %s", f)
			}
		}
		for _, f := range others {
			if !slices.Contains(left, f) {
				t.Errorf("deleted: %s", f)
			}
		}
	}
	if fileExists(emptied) {
		t.Error("a session's folder with nothing left in it stayed")
	}
}

// TestNothingIsDeletedThroughALink: a link in the state folder leads to someone
// else's files, whatever they are called: a project's place that is one, a file
// that is one, a session's folder that is one.
func TestNothingIsDeletedThroughALink(t *testing.T) {
	root, elsewhere := t.TempDir(), t.TempDir()
	const name = "plant-the-orchard_0a1b2c3d_transcript_all.md"
	for _, f := range []string{"place/" + name, "place/restore/" + name, "session/" + name, name} {
		path := filepath.Join(elsewhere, filepath.FromSlash(f))
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	age(t, elsewhere, 2*Keep)
	link := func(to, from string) bool {
		t.Helper()
		os.MkdirAll(filepath.Dir(from), 0o755)
		if err := os.Symlink(to, from); err == nil {
			return true
		}
		info := must(os.Stat(to))
		if runtime.GOOS != "windows" || !info.IsDir() {
			return false
		}
		// A junction, which needs no right that a person may lack.
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", from, to).CombinedOutput(); err != nil {
			t.Fatalf("mklink /J: %v %s", err, out)
		}
		return true
	}
	made := link(filepath.Join(elsewhere, "place"), filepath.Join(root, "-work-linked"))
	made = link(filepath.Join(elsewhere, "session"), filepath.Join(root, "-work-app", "restore", "0a1b2c3d-0000-4000-8000-000000000001")) && made
	if !made {
		t.Skip("no link to a folder can be made here")
	}
	file := link(filepath.Join(elsewhere, name), filepath.Join(root, "-work-app", name))
	Prune(root, time.Now())
	if left := files(t, elsewhere); len(left) != 4 {
		t.Errorf("of the files behind the links, these are left: %q", left)
	}
	links := []string{"-work-linked", "-work-app/restore/0a1b2c3d-0000-4000-8000-000000000001"}
	if file {
		links = append(links, "-work-app/"+name)
	}
	for _, l := range links {
		if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(l))); err != nil {
			t.Errorf("a link itself was taken away: %v", err)
		}
	}
}

// TestEveryRenderPrunes: the run that renders an event takes away what is past its
// time, in every project's place, whichever kind of event it renders.
func TestEveryRenderPrunes(t *testing.T) {
	eachMoment(t, 100, func(t *testing.T, m moment) {
		old := filepath.Join(m.p.Data, "-work-another", "x_0a1b2c3d_transcript_all.md")
		os.MkdirAll(filepath.Dir(old), 0o755)
		os.WriteFile(old, nil, 0o644)
		age(t, filepath.Dir(old), 2*Keep)
		if texts := m.run(t, parts.Count, []int{1, 2, 3}); len(texts) == 0 {
			t.Fatal("nothing went in")
		}
		m.p.Settle()
		if fileExists(old) {
			t.Error("a file two months old is still there")
		}
	})
}

// TestThatASessionRanTwiceIsKeptAMonth: someone can come back to a session after days, and
// Claude is told then that it is over. After a month the mark of it goes with the rest.
func TestThatASessionRanTwiceIsKeptAMonth(t *testing.T) {
	root, now := t.TempDir(), time.Now()
	mark := filepath.Join(root, "-work-app", "0a1b2c3d-0000-4000-8000-000000000001.twice")
	os.MkdirAll(filepath.Dir(mark), 0o755)
	os.WriteFile(mark, []byte("2026-03-01T09:00:00Z\n"), 0o644)
	for _, c := range []struct {
		age   time.Duration
		stays bool
	}{{Keep - 24*time.Hour, true}, {Keep + 24*time.Hour, false}} {
		os.Chtimes(mark, now.Add(-c.age), now.Add(-c.age))
		Prune(root, now)
		if _, err := os.Stat(mark); (err == nil) != c.stays {
			t.Errorf("after %s it is there: %v", c.age, err == nil)
		}
	}
}
