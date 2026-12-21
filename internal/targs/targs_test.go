package targs

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func defaults() Args { return Args{Limit: 20, Around: DefaultAround} }

func TestDocumentedUses(t *testing.T) {
	with := func(f func(*Args)) Args {
		a := defaults()
		f(&a)
		return a
	}
	for _, c := range []struct {
		argv []string
		want Args
	}{
		{nil, defaults()},
		{[]string{"abc"}, with(func(a *Args) { a.Sessions = []string{"abc"} })},
		// Sessions before, between and after options.
		{[]string{"a1", "--last", "3", "b2", "-o", "out/", "c3"}, with(func(a *Args) {
			a.Sessions, a.Last, a.Output = []string{"a1", "b2", "c3"}, 3, "out/"
		})},
		{[]string{"--last=2", "-a", "x"}, with(func(a *Args) { a.Last, a.AllProjects, a.Sessions = 2, true, []string{"x"} })},
		{[]string{"-p", "demo", "-l", "--limit", "5"}, with(func(a *Args) { a.Project, a.List, a.Limit = "demo", true, 5 })},
		{[]string{"--project=a=b"}, with(func(a *Args) { a.Project = "a=b" })},
		{[]string{"-o", "-"}, with(func(a *Args) { a.Output = "-" })},
		{[]string{"-n", "my name", "--no-tools", "--verbose"}, with(func(a *Args) { a.Name, a.NoTools, a.Verbose = "my name", true, true })},
		{[]string{"--tags", "-a"}, with(func(a *Args) { a.Tags, a.AllProjects = true, true })},
		{[]string{"--rungs", "2", "--no-summaries", "--around", "0", "--full-commands"}, with(func(a *Args) {
			a.Rungs, a.NoSummaries, a.Around, a.FullCommands = 2, true, 0, true
		})},
		// --cap is the documented name; --around, its older name, is the same.
		{[]string{"--cap", "500"}, with(func(a *Args) { a.Around = 500 })},
		{[]string{"--cap=0", "--around", "40"}, with(func(a *Args) { a.Around = 40 })},
		{[]string{"--last", "-1"}, with(func(a *Args) { a.Last = -1 })},
		// --since-gap alone, with days, and before a session id it leaves alone.
		{[]string{"--since-gap"}, with(func(a *Args) { a.SinceGap, a.SinceGapBare = 7, true })},
		{[]string{"--since-gap", "2.5"}, with(func(a *Args) { a.SinceGap = 2.5 })},
		{[]string{"--since-gap=3"}, with(func(a *Args) { a.SinceGap = 3 })},
		{[]string{"--since-gap", "0f3c9a2e"}, with(func(a *Args) { a.SinceGap, a.SinceGapBare, a.Sessions = 7, true, []string{"0f3c9a2e"} })},
		{[]string{"x", "--since-gap"}, with(func(a *Args) { a.SinceGap, a.SinceGapBare, a.Sessions = 7, true, []string{"x"} })},
		// After --, everything is a session.
		{[]string{"--", "--verbose", "-x"}, with(func(a *Args) { a.Sessions = []string{"--verbose", "-x"} })},
		{[]string{"-"}, with(func(a *Args) { a.Sessions = []string{"-"} })},
		{[]string{"--last", "2", "--last", "4"}, with(func(a *Args) { a.Last = 4 })},
		// Short options grouped as getopt groups them; one that takes a value
		// ends a group, its value attached or next.
		{[]string{"-la"}, with(func(a *Args) { a.List, a.AllProjects = true, true })},
		{[]string{"-lp", "demo"}, with(func(a *Args) { a.List, a.Project = true, "demo" })},
		{[]string{"-lpdemo"}, with(func(a *Args) { a.List, a.Project = true, "demo" })},
		{[]string{"-pdemo.app", "x"}, with(func(a *Args) { a.Project, a.Sessions = "demo.app", []string{"x"} })},
		{[]string{"-p=demo"}, with(func(a *Args) { a.Project = "demo" })},
		{[]string{"-o-"}, with(func(a *Args) { a.Output = "-" })},
		{[]string{"-ano", "out", "s"}, with(func(a *Args) { a.AllProjects, a.Name, a.Sessions = true, "o", []string{"out", "s"} })},
	} {
		got, err := Parse(c.argv)
		if err != nil {
			t.Errorf("%q: %v", c.argv, err)
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q:\n got %+v\nwant %+v", c.argv, got, c.want)
		}
	}
}

func TestRefused(t *testing.T) {
	for argv, msg := range map[string]string{
		"--verb":            "unknown option --verb",
		"-x":                "unknown option -x",
		"-lx":               "unknown option -x",
		"-lp":               "-p needs a value",
		"-lp -a":            "-p needs a value",
		"-p -la":            "-p needs a value",
		"--last":            "--last needs a value",
		"--last x":          `--last: not a whole number: "x"`,
		"--last 1.5":        `--last: not a whole number: "1.5"`,
		"-p --verbose":      "-p needs a value",
		"-o --last=3":       "-o needs a value",
		"--verbose=yes":     "--verbose takes no value",
		"--since-gap=soon":  `--since-gap: not a number of days: "soon"`,
		"--since-gap=-1":    `--since-gap: not a number of days: "-1"`,
		"--limit=":          `--limit: not a whole number: ""`,
		"--around 3000 --x": "unknown option --x",
	} {
		_, err := Parse(strings.Fields(argv))
		var u *UsageError
		if !errors.As(err, &u) || u.Msg != msg {
			t.Errorf("%q: %v, want %q", argv, err, msg)
		}
	}
	for _, argv := range [][]string{{"-h"}, {"--help"}, {"x", "--last", "2", "-h"}, {"-lh"}} {
		if _, err := Parse(argv); err != ErrHelp {
			t.Errorf("%q: %v, want help", argv, err)
		}
	}
}

func TestHelpNamesEveryOption(t *testing.T) {
	var a Args
	for _, o := range options(&a) {
		for _, n := range o.names {
			if !strings.Contains(Help, n) {
				t.Errorf("the help does not name %s", n)
			}
		}
	}
	if !strings.Contains(Help, "--cap N") || strings.Contains(Help, "--around") {
		t.Error("the help names --around, or not --cap")
	}
	// Each option's words are its help string, wrapped.
	flat := strings.Join(strings.Fields(Help), " ")
	for _, words := range []string{
		"rows for --list (default 20)",
		fmt.Sprintf("(default %d; 0 turns it off: the last session and every summary)", DefaultAround),
		"By default the last 10 exchanges keep theirs and earlier calls show `Bash(\U00002026)`",
		"The newest few carry every standing constraint \U00002014 those are restated",
		"--since-gap [DAYS] treat a silence of DAYS or more (default 7) as a session boundary",
		"(default: the most recent session in this project)",
		"-p, --project PATH|NAME project working directory, or a fragment of its name",
	} {
		if !strings.Contains(flat, words) {
			t.Errorf("the help does not say %q", words)
		}
	}
	for _, line := range strings.Split(Help, "\n") {
		if utf8.RuneCountInString(line) > 80 {
			t.Errorf("help line over 80 columns: %q", line)
		}
	}
}
