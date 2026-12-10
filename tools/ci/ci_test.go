package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestThePathRule: what a change list has to test, on sample lists.
func TestThePathRule(t *testing.T) {
	for _, c := range []struct {
		name  string
		paths []string
		want  Changed
	}{
		{"nothing", nil, Changed{}},
		{"the README", []string{"README.md"}, Changed{Wording: true}},
		{"every kind of wording", []string{"CONTRIBUTING.md", "docs/transcript.md", "docs/case-study.md", "skill/SKILL.md",
			"skill/transcript/SKILL.md", "templates/charge.md"}, Changed{Wording: true}},
		{"a renderer's file", []string{"internal/render/render.go"}, Changed{Code: true}},
		{"a handover's file", []string{"internal/handover/handover.go"}, Changed{Code: true, Order: true}},
		{"each of the order's folders", []string{"internal/parts/parts.go", "internal/restore/part.go", "internal/standing/claim.go",
			"internal/proc/proc.go", "internal/fixture/fixture.go"}, Changed{Code: true, Order: true}},
		{"the Go release", []string{"go.mod"}, Changed{Code: true, Order: true}},
		{"the test workflow", []string{".github/workflows/test.yml"}, Changed{Code: true, Order: true}},
		{"the release workflow", []string{".github/workflows/release.yml"}, Changed{Code: true}},
		{"an installer", []string{"install.sh"}, Changed{Code: true}},
		{"the licence", []string{"LICENSE"}, Changed{Code: true}},
		{"a folder whose name starts as one of the order's", []string{"internal/partsx/a.go"}, Changed{Code: true}},
		{"a folder whose name starts as docs", []string{"docsx/a.go"}, Changed{Code: true}},
		{"a test of the docs", []string{"docs_test.go"}, Changed{Code: true}},
		{"words and an order's file", []string{"README.md", "internal/parts/parts.go"}, Changed{Code: true, Wording: true, Order: true}},
		{"words and code", []string{"skill/SKILL.md", "internal/next/next.go"}, Changed{Code: true, Wording: true}},
	} {
		if got := classify(c.paths); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// fake stands in for gh and git: each call's answer, by its first
// arguments, and the calls made.
type fake struct {
	answers map[string]string
	fail    map[string]bool
	calls   []string
}

func (f *fake) command(name string, args ...string) (string, error) {
	call := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)
	for prefix, answer := range f.answers {
		if strings.HasPrefix(call, prefix) {
			return answer, nil
		}
	}
	for prefix := range f.fail {
		if strings.HasPrefix(call, prefix) {
			return "", errors.New("it failed")
		}
	}
	return "", nil
}

func with(t *testing.T, f *fake) {
	old := command
	command = f.command
	t.Cleanup(func() { command = old })
}

func TestWhatARunHasToTest(t *testing.T) {
	everything := Changed{Code: true, Wording: true, Order: true}
	for _, c := range []struct {
		name string
		e    event
		f    *fake
		want Changed
	}{
		{"the weekly run", event{name: "schedule", head: "c"}, &fake{}, Changed{Code: true, Wording: true, Order: true, Fresh: true}},
		{"a release's run", event{name: "push", fresh: true, head: "c"}, &fake{}, Changed{Code: true, Wording: true, Order: true, Fresh: true}},
		{"a run asked for", event{name: "workflow_dispatch", head: "c"}, &fake{}, everything},
		{"a push of words", event{name: "push", branch: "main", head: "c"},
			&fake{answers: map[string]string{"gh run list": "a1b2c3\n", "git diff": "README.md\nskill/SKILL.md\n"}}, Changed{Wording: true}},
		{"a push of code and words", event{name: "push", branch: "main", head: "c"},
			&fake{answers: map[string]string{"gh run list": "a1b2c3\n", "git diff": "README.md\ninternal/restore/part.go\n"}}, everything},
		{"a push that changes nothing tested", event{name: "push", branch: "main", head: "c"},
			&fake{answers: map[string]string{"gh run list": "a1b2c3\n", "git diff": ""}}, Changed{}},
		{"no run has passed yet", event{name: "push", branch: "main", head: "c"}, &fake{answers: map[string]string{"gh run list": "\n"}}, everything},
		{"the runs can't be listed", event{name: "push", branch: "main", head: "c"}, &fake{fail: map[string]bool{"gh run list": true}}, everything},
		{"the last that passed isn't in the clone", event{name: "push", branch: "main", head: "c"},
			&fake{answers: map[string]string{"gh run list": "a1b2c3\n"}, fail: map[string]bool{"git cat-file": true}}, everything},
		{"a pull request", event{name: "pull_request", head: "m", base: "b4"},
			&fake{answers: map[string]string{"git diff --name-only --no-renames b4 m": "internal/render/render.go\n"}}, Changed{Code: true}},
		{"a pull request with no base", event{name: "pull_request", head: "m"}, &fake{}, everything},
	} {
		with(t, c.f)
		if got, why := decide(c.e); got != c.want || why == "" {
			t.Errorf("%s: %+v (%s), want %+v; calls %q", c.name, got, why, c.want, c.f.calls)
		}
	}
}

// git runs git in dir and gives its output.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func repository(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git here")
	}
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	git(t, dir, "config", "user.name", "a tester")
	git(t, dir, "config", "user.email", "tester@example.com")
	git(t, dir, "config", "core.autocrlf", "false")
	return dir
}

func commit(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "a change")
	return git(t, dir, "rev-parse", "HEAD")
}

// TestAPushOfSeveralCommitsIsComparedWhole: the last commit whose tests
// passed, then one that changes a handover's file, whose run is cancelled by
// the next push, of words only: the next run tests the handover's change,
// with the order, though its own push changed only words.
func TestAPushOfSeveralCommitsIsComparedWhole(t *testing.T) {
	dir := repository(t)
	passed := commit(t, dir, map[string]string{"go.mod": "module x\n", "README.md": "one\n", "internal/handover/handover.go": "package handover\n"})
	commit(t, dir, map[string]string{"internal/handover/handover.go": "package handover // changed\n"})
	head := commit(t, dir, map[string]string{"README.md": "two\n"})
	real := command
	with(t, &fake{})
	command = func(name string, args ...string) (string, error) {
		if name == "gh" {
			return passed + "\n", nil
		}
		return real(name, append([]string{"-C", dir}, args...)...)
	}
	got, why := decide(event{name: "push", branch: "main", head: head})
	if want := (Changed{Code: true, Wording: true, Order: true}); got != want {
		t.Errorf("%+v (%s), want %+v", got, why, want)
	}
	if !strings.Contains(why, "2 files changed") {
		t.Errorf("why: %s", why)
	}
}

// TestEachFileHasTheTimeItsContentGives: stamped, every tracked file and
// folder has the time its object id gives, whenever it was checked out; a
// file whose content changed gets another, and so do the folders it is in;
// an untracked file is left as it is.
func TestEachFileHasTheTimeItsContentGives(t *testing.T) {
	dir := repository(t)
	commit(t, dir, map[string]string{"a.txt": "a\n", "sub/b.md": "b\n", "sub/deep/c.go": "package deep\n"})
	os.WriteFile(filepath.Join(dir, "untracked.txt"), []byte("u"), 0o644)
	times := func() map[string]time.Time {
		got := map[string]time.Time{}
		for _, name := range []string{".", "a.txt", "sub", "sub/b.md", "sub/deep", "sub/deep/c.go", "untracked.txt"} {
			info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name)))
			if err != nil {
				t.Fatal(err)
			}
			got[name] = info.ModTime()
		}
		return got
	}
	if err := stamp(filepath.Join(dir, "sub")); err != nil {
		t.Fatal(err)
	}
	first := times()
	for name, oid := range map[string]string{"a.txt": git(t, dir, "rev-parse", "HEAD:a.txt"), "sub": git(t, dir, "rev-parse", "HEAD:sub"),
		".": git(t, dir, "rev-parse", "HEAD^{tree}")} {
		if want, _ := timeOf(oid); !first[name].Equal(want) {
			t.Errorf("%s: %v, want %v", name, first[name], want)
		}
	}
	if first["untracked.txt"].Before(time.Now().Add(-time.Hour)) {
		t.Error("an untracked file was stamped")
	}
	// Checked out again later, the same content has the same time.
	future := time.Now().Add(time.Hour)
	os.Chtimes(filepath.Join(dir, "a.txt"), future, future)
	if err := stamp(dir); err != nil {
		t.Fatal(err)
	}
	if again := times(); !again["a.txt"].Equal(first["a.txt"]) {
		t.Errorf("the same content got another time: %v, %v", again["a.txt"], first["a.txt"])
	}
	commit(t, dir, map[string]string{"sub/deep/c.go": "package deep // changed\n"})
	if err := stamp(dir); err != nil {
		t.Fatal(err)
	}
	changed := times()
	for name, moved := range map[string]bool{"a.txt": false, "sub/b.md": false, "sub/deep/c.go": true, "sub/deep": true, "sub": true, ".": true} {
		if (!changed[name].Equal(first[name])) != moved {
			t.Errorf("%s: moved %v, want %v", name, !changed[name].Equal(first[name]), moved)
		}
	}
	for name, at := range changed {
		if name != "untracked.txt" && !at.Before(epoch.Add(9*365*24*time.Hour)) {
			t.Errorf("%s: %v is not long past", name, at)
		}
	}
}

func TestTheCommandSaysHowToUseIt(t *testing.T) {
	var out, errs strings.Builder
	if code := run(nil, &out, &errs); code != 2 || !strings.Contains(errs.String(), "usage") {
		t.Errorf("exit %d: %q", code, errs.String())
	}
}
