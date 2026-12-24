// Package transcript is the `pipefall transcript` command: it reads the
// command line, finds the logs it names, and lists them, counts their tags,
// or renders them.
package transcript

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/health"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/targs"
)

// Run runs the command with its arguments and gives its exit status: 0 when
// it did what was asked, 1 when what was asked for is not there, 2 when the
// command line cannot be read or Claude Code's projects folder is missing.
func Run(argv []string, stdout, stderr io.Writer) int {
	return execute(charge.Lineage{}, argv, stdout, stderr, nil)
}

// Written is what a render wrote: the document, and the whole record beside
// it.
type Written struct{ Document, Whole string }

// Render renders as `pipefall transcript args...` does, in this process: how
// pipefall's own hooks render, for a handover or a restore. The lineage is the
// work to render: a charge's, or a session's own log alone; with none, args name
// the logs, as a command line does. It gives the files it wrote.
// When it fails, what the command would have said is in the error; a panic is
// an error too, so that a hook lets its lock go, and is noted as the version's
// fault.
func Render(lineage charge.Lineage, args ...string) (w Written, err error) {
	var said bytes.Buffer
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("the transcript panicked: %v\n%s", v, debug.Stack())
			health.Fault(err)
		}
	}()
	if code := execute(lineage, args, io.Discard, &said, &w); code != 0 {
		last := strings.TrimSpace(said.String())
		if len(last) > 2000 {
			last = last[len(last)-2000:]
		}
		return w, fmt.Errorf("the transcript failed (exit %d): %s", code, last)
	}
	return w, nil
}

// execute is Run, on the lineage when one is given, telling w, when given, what
// it wrote.
func execute(lineage charge.Lineage, argv []string, stdout, stderr io.Writer, w *Written) int {
	a, err := targs.Parse(argv)
	var usage *targs.UsageError
	switch {
	case errors.Is(err, targs.ErrHelp):
		fmt.Fprint(stdout, targs.Help)
		return 0
	case errors.As(err, &usage):
		fmt.Fprintf(stderr, "pipefall transcript: %s\nRun 'pipefall transcript --help' for the options.\n", usage.Msg)
		return 2
	case err != nil:
		fmt.Fprintln(stderr, "pipefall transcript:", err)
		return 2
	}
	root := logs.ProjectsRoot()
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		fmt.Fprintf(stderr, "transcript: no Claude projects directory at %s\n  set CLAUDE_CONFIG_DIR if your install lives elsewhere\n", root)
		return 2
	}
	if lineage.Any() {
		list, to, err := sourcesOf(lineage, "")
		if err != nil {
			fmt.Fprintln(stderr, "transcript:", err)
			return 1
		}
		if len(list) == 0 {
			return onlyAtWork(&a, to, stderr, w)
		}
		return renderDocument(&a, list, to, stdout, stderr, w)
	}
	// -l and --tags look in every project unless one is named.
	every := a.AllProjects || a.Project == ""
	switch {
	case a.Tags:
		return Tags(a.Project, every, a.Limit, stdout, stderr)
	case a.List:
		return List(a.Project, every, a.Limit, stdout, stderr)
	}
	project := a.Project
	if project == "" {
		project, _ = os.Getwd()
	}
	paths, err := logs.Locate(a.Sessions, project, a.AllProjects)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	list, to, err := sources(paths)
	if err != nil {
		fmt.Fprintln(stderr, "transcript:", err)
		return 1
	}
	return renderDocument(&a, list, to, stdout, stderr, w)
}

// head is how many of n things a limit keeps: the first limit, or with a
// negative limit all but the last -limit.
func head(n, limit int) int {
	switch {
	case limit < 0:
		return max(0, n+limit)
	case limit > n:
		return n
	}
	return limit
}

func noSessions(stderr io.Writer) int {
	fmt.Fprintf(stderr, "transcript: no sessions under %s\n", logs.ProjectsRoot())
	return 1
}
