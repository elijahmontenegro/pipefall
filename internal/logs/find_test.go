package logs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var base = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

// world is a scratch Claude Code folder and a scratch Downloads.
type world struct {
	t                   *testing.T
	root, work, exports string
}

func newWorld(t *testing.T) *world {
	root := t.TempDir()
	w := &world{t: t, root: root, work: filepath.Join(root, "work"), exports: filepath.Join(root, "downloads")}
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(root, "claude"))
	t.Setenv("CLAUDE_EXPORTS", w.exports)
	for _, d := range []string{ProjectsRoot(), w.work, w.exports} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

// project makes a project's folder under work, and its folder of sessions.
func (w *world) project(name string) (dir, sessions string) {
	dir = filepath.Join(w.work, name)
	sessions = filepath.Join(ProjectsRoot(), EncodeProject(dir))
	for _, d := range []string{dir, sessions} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			w.t.Fatal(err)
		}
	}
	return dir, sessions
}

// log writes a file of records, last written minutes after base.
func (w *world) log(path string, minutes int, records ...string) string {
	if err := os.WriteFile(path, []byte(strings.Join(records, "\n")+"\n"), 0o644); err != nil {
		w.t.Fatal(err)
	}
	at := base.Add(time.Duration(minutes) * time.Minute)
	if err := os.Chtimes(path, at, at); err != nil {
		w.t.Fatal(err)
	}
	return path
}

const (
	cliRecord    = `{"type":"user","uuid":"u1","cwd":"/repo","timestamp":"2026-03-01T12:00:00.000Z","message":{"role":"user","content":"hello"}}`
	exportRecord = `{"uuid":"e1","sender":"human","created_at":"2026-03-01T12:00:00Z","content":[{"type":"text","text":"hi"}]}`
)

func names(logs []Log) string {
	var out []string
	for _, l := range logs {
		out = append(out, l.Stem())
	}
	return strings.Join(out, " ")
}

// Claude Code turns every character of a project's path but letters and
// digits into a hyphen, so a folder named with a dot has a key without one.
// A key that turned only separators and the colon would never find it.
func TestAProjectWhosePathHasADotIsFound(t *testing.T) {
	w := newWorld(t)
	dir, sessions := w.project("pipe.fall_project")
	if key := filepath.Base(sessions); strings.ContainsAny(key, "._") {
		t.Fatalf("the key keeps a dot or an underscore: %s", key)
	}
	want := w.log(filepath.Join(sessions, "aaaa1111-0000.jsonl"), 1, cliRecord)
	got, err := Locate(nil, dir, false)
	if err != nil || len(got) != 1 || got[0] != want {
		t.Fatalf("Locate: %v %v", got, err)
	}
	// Named by a part of its name, written as the folder is named.
	if logs := FindSessions("pipe.fall", false); names(logs) != "aaaa1111-0000" {
		t.Errorf("by a part of its name: %q", names(logs))
	}
}

// A newer claude.ai export does not take over a bare call: with no session
// named, it is the project's newest session. An export is found by its name.
func TestANewerExportDoesNotTakeOverABareCall(t *testing.T) {
	w := newWorld(t)
	dir, sessions := w.project("app")
	want := w.log(filepath.Join(sessions, "bbbb2222.jsonl"), 1, cliRecord)
	export := w.log(filepath.Join(w.exports, "2026-03-01-chat.jsonl"), 9, exportRecord)
	w.log(filepath.Join(w.exports, "notes.jsonl"), 10, cliRecord)
	if got, err := Locate(nil, dir, false); err != nil || got[0] != want {
		t.Errorf("a bare call: %v %v", got, err)
	}
	if got, err := Locate(nil, dir, true); err != nil || got[0] != want {
		t.Errorf("a bare call over every project: %v %v", got, err)
	}
	for _, name := range []string{"2026-03-01-chat", "2026-03-01-CH"} {
		if got, err := Locate([]string{name}, dir, false); err != nil || got[0] != export {
			t.Errorf("named %s: %v %v", name, got, err)
		}
	}
	// The export is listed with the sessions, newest first; the file that is
	// no export is not.
	if logs := FindSessions(dir, false); names(logs) != "2026-03-01-chat bbbb2222" || !logs[0].Export || logs[1].Export {
		t.Errorf("listed: %q", names(logs))
	}
	if logs := FindSessions(dir, false); logs[0].Project() != "downloads" || logs[1].Project() != filepath.Base(sessions) {
		t.Errorf("projects: %s %s", logs[0].Project(), logs[1].Project())
	}
}

func TestAProjectWithOnlyAnExportHasNoNewestSession(t *testing.T) {
	w := newWorld(t)
	dir, _ := w.project("empty")
	w.log(filepath.Join(w.exports, "chat.jsonl"), 1, exportRecord)
	_, err := Locate(nil, dir, false)
	var nf *NotFound
	if !errors.As(err, &nf) {
		t.Fatalf("Locate: %v", err)
	}
	want := "transcript: no session matching (most recent) in project " + EncodeProject(dir) + "\n  try --list, or -a to search every project"
	if err.Error() != want {
		t.Errorf("message:\n%s\nwant\n%s", err, want)
	}
	_, err = Locate([]string{"nothing-like-it"}, dir, true)
	if err == nil || err.Error() != "transcript: no session matching nothing-like-it in any project\n  try --list, or -a to search every project" {
		t.Errorf("with -a: %v", err)
	}
}

func TestSessionsAreNewestFirstAndAnIdSearchesEveryProject(t *testing.T) {
	w := newWorld(t)
	dirA, a := w.project("alpha")
	_, b := w.project("beta")
	w.log(filepath.Join(a, "cccc-old.jsonl"), 1, cliRecord)
	w.log(filepath.Join(a, "cccc-new.jsonl"), 5, cliRecord)
	w.log(filepath.Join(b, "dddd-mid.jsonl"), 3, cliRecord)
	// An abandoned fork beside a session, which a prefix must not find.
	w.log(filepath.Join(a, "eeee.orphaned-1-x.jsonl"), 9, cliRecord)
	if got := names(FindSessions("", true)); got != "cccc-new dddd-mid cccc-old" {
		t.Errorf("every project: %q", got)
	}
	if got := names(FindSessions(dirA, false)); got != "cccc-new cccc-old" {
		t.Errorf("one project: %q", got)
	}
	// Named by part of its key, in any case.
	if got := names(FindSessions("ALPH", false)); got != "cccc-new cccc-old" {
		t.Errorf("by a part of its key: %q", got)
	}
	// An id or a prefix is looked for in every project, whatever -p says;
	// an exact id wins over a prefix, and the newest prefix wins.
	for want, ask := range map[string]string{"dddd-mid": "dddd", "cccc-new": "cccc", "cccc-old": " CCCC-OLD "} {
		got, err := Locate([]string{ask}, dirA, false)
		if err != nil || filepath.Base(got[0]) != want+".jsonl" {
			t.Errorf("%q: %v %v", ask, got, err)
		}
	}
	if _, err := Locate([]string{"eeee"}, dirA, true); err == nil {
		t.Error("a prefix found an orphaned fork")
	}
	// Each log once, in the order named.
	got, err := Locate([]string{"cccc-old", "dddd", "cccc-old"}, dirA, false)
	if err != nil || len(got) != 2 || filepath.Base(got[0]) != "cccc-old.jsonl" {
		t.Errorf("several: %v %v", got, err)
	}
}

func TestATieInTimeKeepsTheFoldersOrder(t *testing.T) {
	w := newWorld(t)
	_, a := w.project("ties")
	for _, n := range []string{"f1", "f2", "f3"} {
		w.log(filepath.Join(a, n+".jsonl"), 2, cliRecord)
	}
	var want []string
	for _, n := range listDir(a) {
		want = append(want, strings.TrimSuffix(n, ".jsonl"))
	}
	if got := names(FindSessions("", true)); got != strings.Join(want, " ") {
		t.Errorf("ties: %q, the folder's order %q", got, want)
	}
}

func TestAPathIsTakenAsItIs(t *testing.T) {
	w := newWorld(t)
	path := w.log(filepath.Join(w.root, "elsewhere.jsonl"), 1, cliRecord)
	if got, err := Locate([]string{path}, w.work, false); err != nil || got[0] != path {
		t.Errorf("a path: %v %v", got, err)
	}
	missing := filepath.Join(w.root, "missing.jsonl")
	if _, err := Locate([]string{missing}, w.work, false); err == nil || !strings.Contains(err.Error(), "no session matching "+missing) {
		t.Errorf("a missing path: %v", err)
	}
	if _, err := Locate([]string{w.root + string(filepath.Separator)}, w.work, false); err == nil {
		t.Error("a folder was taken for a log")
	}
}

func TestNoProjectsFolderFindsNothing(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(t.TempDir(), "none"))
	t.Setenv("CLAUDE_EXPORTS", t.TempDir()) // never a person's own exports
	if logs := FindSessions("", true); logs != nil {
		t.Errorf("found %v", logs)
	}
}

func TestIsExport(t *testing.T) {
	w := newWorld(t)
	for body, want := range map[string]bool{
		"\n  \n" + exportRecord:               true,
		exportRecord:                          true,
		"\n" + exportRecord:                   true,
		cliRecord:                             false,
		`{"sender":"human","type":"message"}`: false,
		"not json\n" + exportRecord:           false,
		`["sender"]`:                          false,
	} {
		p := filepath.Join(w.root, "x.jsonl")
		os.WriteFile(p, []byte(body), 0o644)
		if got := IsExport(p); got != want {
			t.Errorf("IsExport(%q) = %v", body, got)
		}
	}
}
