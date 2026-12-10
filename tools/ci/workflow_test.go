package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func workflow(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

// block is the lines under the line header, as far as they are indented
// further than it.
func block(text, header string) string {
	_, rest, ok := strings.Cut("\n"+text, "\n"+header+"\n")
	if !ok {
		return ""
	}
	indent := len(header) - len(strings.TrimLeft(header, " "))
	var lines []string
	for _, line := range strings.Split(rest, "\n") {
		if strings.TrimSpace(line) != "" && len(line)-len(strings.TrimLeft(line, " ")) <= indent {
			break
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// step is a job's step whose name, or action, says what.
func step(job, what string) string {
	for _, s := range strings.Split(job, "\n      - ")[1:] {
		if strings.HasPrefix(s, "name: "+what+"\n") || strings.HasPrefix(s, "uses: "+what) {
			return s
		}
	}
	return ""
}

func has(t *testing.T, where, text string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Errorf("%s has no %q", where, w)
		}
	}
}

// TestTheTestWorkflowTestsWhatChanged holds test.yml to what CI is for:
// every platform when code changed, from Go's cache; the docs alone when only
// words did; the order's tests where what decides the order did; a newer
// push cancelling the run before it; every week, and for a release,
// everything, fresh.
func TestTheTestWorkflowTestsWhatChanged(t *testing.T) {
	w := workflow(t, "test.yml")
	on := block(w, "on:")
	has(t, "on", on, "  push:\n    branches: [main]\n", "  pull_request:\n", "  workflow_dispatch:\n", "  workflow_call:\n", "  schedule:\n    - cron: ")
	for _, trigger := range []string{"  workflow_dispatch:", "  workflow_call:"} {
		has(t, trigger, block(on, trigger), "fresh:", "type: boolean")
	}
	has(t, "concurrency", block(w, "concurrency:"), "group: test-${{ github.ref }}", "cancel-in-progress: true")

	jobs := block(w, "jobs:")
	changes := block(jobs, "  changes:")
	has(t, "the changes job", changes, "runs-on: ubuntu-26.04", "actions: read", "fetch-depth: 0",
		`run: go run ./tools/ci changes >> "$GITHUB_OUTPUT"`, "FRESH: ${{ inputs.fresh }}", "BASE: ${{ github.event.pull_request.base.sha }}")
	for _, out := range []string{"code", "wording", "order", "fresh"} {
		has(t, "the changes job", changes, out+": ${{ steps.changes.outputs."+out+" }}")
	}

	test := block(jobs, "  test:")
	has(t, "the test job", test, "if: needs.changes.outputs.code == 'true'", "fail-fast: false")
	for _, runner := range []string{"ubuntu-26.04", "ubuntu-26.04-arm", "macos-26", "macos-26-intel", "windows-2025", "windows-11-arm"} {
		has(t, "the test job's matrix", test, "runner: "+runner+"\n")
	}
	cache := step(test, "Go's cache from earlier runs")
	has(t, "the cache step", cache, "if: needs.changes.outputs.fresh != 'true'", "uses: actions/cache@", "path: ${{ steps.go.outputs.cache }}",
		"key: go-${{ runner.os }}-${{ runner.arch }}-${{ steps.go.outputs.version }}-", "restore-keys: go-${{ runner.os }}-${{ runner.arch }}-${{ steps.go.outputs.version }}-")
	has(t, "Go's cache folder", step(test, "Where Go keeps its build and test cache"), "go env GOCACHE", "go env GOVERSION")
	stamp := step(test, "Every file's time from its content")
	has(t, "the stamp step", stamp, "if: needs.changes.outputs.fresh != 'true'", "run: go run ./tools/ci stamp")
	if s, c, g := strings.Index(test, "Every file's time"), strings.Index(test, "Go's cache from earlier"), strings.Index(test, "name: go test\n"); s < 0 || c < 0 || g < s || g < c {
		t.Error("the cache and the stamps don't come before go test")
	}
	order := step(test, "Every part started at once finishes in order, three times over")
	has(t, "the order's step", order, "if: needs.changes.outputs.order == 'true'", "go test -count=3 -run ")
	// The order's step names tests that are there.
	pattern := regexp.MustCompile(`-run "([^"]+)"`).FindStringSubmatch(order)
	if pattern == nil {
		t.Fatal("the order's step names no tests")
	}
	tests := source(t, "internal/handover", "internal/restore")
	for _, name := range strings.Split(pattern[1], "|") {
		if !strings.Contains(tests, "func "+name) {
			t.Errorf("the order's step runs %s, which no test is", name)
		}
	}

	wording := block(jobs, "  wording:")
	has(t, "the wording job", wording, "runs-on: ubuntu-26.04\n", "if: needs.changes.outputs.code != 'true' && needs.changes.outputs.wording == 'true'",
		`go test -run "^TestAReleaseAsTheWorkflowMakesIt$" ./tools/releases`)
	if strings.Contains(wording, "matrix") {
		t.Error("the wording job runs on more than one runner")
	}
	if !strings.Contains(source(t, "tools/releases"), "func TestAReleaseAsTheWorkflowMakesIt(") {
		t.Error("the wording job runs a test of the plugin branch's README that isn't there")
	}
	// Every docs test, and nothing but, by name.
	docs := regexp.MustCompile(`go test -run "\^\(([^)]+)\)\$" \.(?:\n|$)`).FindStringSubmatch(step(wording, "The docs tests"))
	if docs == nil {
		t.Fatal("the wording job doesn't run the docs tests by name")
	}
	named := map[string]bool{}
	for _, name := range strings.Split(docs[1], "|") {
		named[name] = true
	}
	for _, m := range regexp.MustCompile(`(?m)^func (Test\w+)\(`).FindAllStringSubmatch(read(t, "docs_test.go"), -1) {
		if !named[m[1]] {
			t.Errorf("the wording job doesn't run the docs test %s", m[1])
		}
		delete(named, m[1])
	}
	for name := range named {
		t.Errorf("the wording job runs %s, which is no docs test", name)
	}

	// setup-go's own cache needs a go.sum, which there is none of.
	for _, job := range []string{changes, test, wording} {
		if s := step(job, "actions/setup-go@"); !strings.Contains(s, "cache: false") {
			t.Errorf("a job's setup-go keeps its own cache:\n%s", s)
		}
	}
}

// TestEveryActionIsPinnedByCommit: an action's tag can move; its commit
// can't.
func TestEveryActionIsPinnedByCommit(t *testing.T) {
	pinned := regexp.MustCompile(`^[\w.-]+/[\w./-]+@[0-9a-f]{40} # v[0-9.]+$`)
	for _, name := range []string{"test.yml", "release.yml"} {
		for _, line := range strings.Split(workflow(t, name), "\n") {
			_, uses, ok := strings.Cut(line, "uses: ")
			if !ok || strings.HasPrefix(uses, "./") {
				continue
			}
			if !pinned.MatchString(uses) {
				t.Errorf("%s: %q is not pinned by commit", name, uses)
			}
		}
	}
}

func read(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// source is the test files of the module's folders named.
func source(t *testing.T, folders ...string) string {
	t.Helper()
	var all strings.Builder
	for _, folder := range folders {
		found, _ := filepath.Glob(filepath.Join("..", "..", filepath.FromSlash(folder), "*_test.go"))
		for _, path := range found {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			all.Write(data)
		}
	}
	return all.String()
}
