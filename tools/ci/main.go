// Command ci answers what pipefall's CI asks before it tests, so that a run
// tests what it has to and nothing it has tested already.
//
//	go run ./tools/ci changes
//
// says what changed since the last run of the tests that passed on this
// branch: whether any code did, any wording, and any of what decides the
// order of a handover's and a restore's parts, which the tests then repeat.
// It writes code=, wording=, order= and fresh= lines, for $GITHUB_OUTPUT. A
// run that must test everything from scratch (a release's, the weekly one, or
// one asked for so) says so, and so does a run whose base it can't find.
//
//	go run ./tools/ci stamp
//
// sets each tracked file's and folder's time from its content, as git names
// it. Go's test cache knows a file a test opens by its size and its time, and
// a checkout makes every file new, so without this every test that reads a
// file of the module would run again on every run.
package main

import (
	"fmt"
	"io"
	"os"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: go run ./tools/ci changes|stamp")
		return 2
	}
	var err error
	switch args[0] {
	case "changes":
		err = changes(stdout, stderr)
	case "stamp":
		err = stamp(".")
	default:
		fmt.Fprintln(stderr, "usage: go run ./tools/ci changes|stamp")
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "ci:", err)
		return 1
	}
	return 0
}
