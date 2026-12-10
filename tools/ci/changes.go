package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// orderPaths are what decides the order in which a handover's and a
// restore's parts go in, and the tests that hold it: a change to any of them
// repeats the tests of the order. go.mod names the Go release, and the test
// workflow the step itself.
var orderPaths = []string{
	"internal/parts/", "internal/handover/", "internal/restore/", "internal/standing/",
	"internal/proc/", "internal/fixture/", "go.mod", ".github/workflows/test.yml",
}

// wordingPaths are what only words are in: what no code of pipefall's reads
// but the docs tests, and the plugin branch's README test, which they run.
var wordingPaths = []string{"docs/", "skill/", "templates/"}

// Changed is what a run has to test.
type Changed struct {
	// Code: any file that is not only words changed; the tests run on
	// every platform. Wording: any file of words changed. Order: any of
	// orderPaths changed; the tests of the order run again, repeated.
	// Fresh: everything runs from scratch, with no cache of an earlier
	// run's builds or results.
	Code, Wording, Order, Fresh bool
}

func under(path string, prefixes []string) bool {
	for _, p := range prefixes {
		if path == p || strings.HasSuffix(p, "/") && strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

// classify is what a change to paths, with forward slashes from the
// repository's root, has to test.
func classify(paths []string) Changed {
	var c Changed
	for _, p := range paths {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		if strings.HasSuffix(p, ".md") || under(p, wordingPaths) {
			c.Wording = true
		} else {
			c.Code = true
		}
		if under(p, orderPaths) {
			c.Order = true
		}
	}
	return c
}

// event is what GitHub says of a run, as its environment holds it.
type event struct {
	name   string // GITHUB_EVENT_NAME
	fresh  bool   // FRESH=true: the run was asked to test everything from scratch
	branch string // GITHUB_REF_NAME
	head   string // GITHUB_SHA
	base   string // BASE: a pull request's base commit
}

// command runs a program and gives its standard output. Tests replace it.
var command = func(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).Output()
	return string(out), err
}

func changes(stdout, stderr io.Writer) error {
	e := event{name: os.Getenv("GITHUB_EVENT_NAME"), fresh: os.Getenv("FRESH") == "true",
		branch: os.Getenv("GITHUB_REF_NAME"), head: os.Getenv("GITHUB_SHA"), base: os.Getenv("BASE")}
	c, why := decide(e)
	fmt.Fprintln(stderr, why)
	fmt.Fprintf(stdout, "code=%v\nwording=%v\norder=%v\nfresh=%v\n", c.Code, c.Wording, c.Order, c.Fresh)
	return nil
}

// decide is what the run e has to test, and why.
//
// A push is compared with the last commit on its branch whose tests passed,
// not with the commit before the push: a push of several commits is
// compared whole, and a push whose run was cancelled by the next, or failed,
// is tested by the next. A commit whose run passed had everything it changed
// tested, against a commit whose run passed before it; so what is unchanged
// since one has been tested. A pull request is compared with its base. A
// run that names no base it can find tests everything.
func decide(e event) (Changed, string) {
	everything := Changed{Code: true, Wording: true, Order: true}
	switch {
	case e.fresh || e.name == "schedule":
		everything.Fresh = true
		return everything, "a fresh run: everything, from scratch"
	case e.name == "workflow_dispatch":
		return everything, "a run asked for: everything"
	case e.head == "":
		return everything, "no commit named: everything"
	}
	base, what := e.base, "the pull request's base"
	if e.name == "push" {
		out, err := command("gh", "run", "list", "--workflow", "test.yml", "--branch", e.branch,
			"--status", "success", "--limit", "1", "--json", "headSha", "--jq", ".[0].headSha // empty")
		if err != nil {
			return everything, fmt.Sprintf("the runs that passed on %s can't be listed (%v): everything", e.branch, err)
		}
		base, what = strings.TrimSpace(out), "the last commit whose tests passed on "+e.branch
	}
	if base == "" {
		return everything, fmt.Sprintf("no %s: everything", what)
	}
	if _, err := command("git", "cat-file", "-e", base+"^{commit}"); err != nil {
		return everything, fmt.Sprintf("%s, %s, isn't in this clone: everything", what, short(base))
	}
	out, err := command("git", "diff", "--name-only", "--no-renames", base, e.head)
	if err != nil {
		return everything, fmt.Sprintf("git can't compare %s with %s (%v): everything", short(base), short(e.head), err)
	}
	paths := strings.Split(strings.TrimSpace(out), "\n")
	if strings.TrimSpace(out) == "" {
		paths = nil
	}
	c := classify(paths)
	return c, fmt.Sprintf("since %s, %s: %d files changed; code %v, wording %v, the order's %v",
		what, short(base), len(paths), c.Code, c.Wording, c.Order)
}

func short(sha string) string { return sha[:min(12, len(sha))] }
