// Package next says, before an agent of a charge starts, what its handover
// will be: which of the charge's agents go in, whole; which are at work on a task
// that is left out, for whom, and what they were told; how many parts its transcript
// cuts into, its lines, the sessions it covers, where work was left out to fit the
// parts, and its last lines, so a wrong or missing handover is seen before an agent
// starts on it, and one isn't started on a task that another is on.
//
// It renders as the hook does, into the place the hook does (carry.Render), so an
// agent that starts is given this very transcript, as long as no agent of the
// charge ends, or goes on, before then.
//
// First it brings pipefall's settings entries up to date with the charges
// there are (register.Refresh), as a session's start does: a charge made in
// the middle of a session is named in them before its next agent starts, and
// Claude Code takes changed entries up within the session. Where the entries
// still don't name the charge, it says so: that agent would start with
// nothing.
package next

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/carry"
	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/cli"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/register"
	"github.com/elijahmontenegro/pipefall/internal/render"
	"github.com/elijahmontenegro/pipefall/internal/text"
	"github.com/elijahmontenegro/pipefall/internal/transcript"
)

const usage = `usage: pipefall next CHARGE [--project DIR] [--data DIR]

Before starting an agent of a charge: what its handover will be.

  --project DIR   the project's folder (default: this one)
  --data DIR      the state folder to use (default: pipefall's)
`

// Main runs `pipefall next` and returns its exit status.
func Main(args []string, stdout, stderr io.Writer) int {
	a, err := cli.Parse(args, "project", "data")
	if errors.Is(err, cli.ErrHelp) {
		fmt.Fprint(stdout, usage)
		return 0
	}
	if err == nil && len(a.Positional) != 1 {
		err = errors.New("name one charge")
	}
	if err != nil {
		fmt.Fprintf(stderr, "pipefall next: %v\n\n%s", err, usage)
		return 1
	}
	name := a.Positional[0]
	project := claude.ProjectDir(a.Options["project"])
	c := charge.Find(name, project)
	if c == nil {
		fmt.Fprintf(stderr, "%s takes no charge here: no definition under %s or %s names it with `pipefall: true`\n",
			name, filepath.Join(project, ".claude", "agents"), filepath.Join(claude.Home(), "agents"))
		return 1
	}
	entries(stdout, name, project)
	projectFolder := claude.SessionsFolder(project)
	lineage := charge.LineageOf(projectFolder, name, "", time.Time{})
	if !lineage.Any() {
		fmt.Fprintf(stdout, "no earlier agent of %s in %s: the next one starts with no handover\n", name, project)
		return 0
	}
	place := own.Place(a.Options["data"], projectFolder)
	path, err := "", os.MkdirAll(place, 0o755)
	if err == nil {
		path, err = carry.Render(lineage, parts.Count, place)
	}
	rendering := ""
	if err == nil {
		rendering, err = carry.ReadPlaced(path)
	}
	if err != nil {
		fmt.Fprintf(stderr, "pipefall next: %v\n", err)
		return 1
	}
	held := logs.SessionIDs(rendering)
	fmt.Fprintf(stdout, "agents handed on: %d of the %d with work that has ended, in the order it ended:\n", len(held), len(lineage.Ended))
	for _, agent := range lineage.Ended {
		if !slices.Contains(held, agent.ID()) {
			continue
		}
		how := "ended"
		if atWork(lineage, agent) {
			how = "still at work, as far as its last report,"
		}
		fmt.Fprintf(stdout, "  %s (session %s), %s %s\n", agent.ID(), agent.Session(), how, agent.Ended.UTC().Format("2006-01-02 15:04 UTC"))
	}
	if err := running(stdout, lineage); err != nil {
		fmt.Fprintf(stderr, "pipefall next: %v\n", err)
		return 1
	}
	lines := text.SplitLines(rendering, false)
	fmt.Fprintf(stdout, "parts: %d, lines: %d, transcript: %s.md\n", len(parts.Cut(rendering)), len(lines), claude.Stem(path))
	for number, line := range lines {
		if strings.HasPrefix(line, "# Session:") || strings.HasPrefix(line, render.LeftOut) {
			fmt.Fprintf(stdout, "  line %d: %s\n", number+1, runes(line, 110))
		}
	}
	fmt.Fprintln(stdout, "last lines:")
	for _, line := range lines[max(0, len(lines)-6):] {
		fmt.Fprintf(stdout, "  %s\n", line)
	}
	return 0
}

// running names the charge's agents still at work, with the task each is on, whole. That
// goes to no one until it ends.
func running(stdout io.Writer, lineage charge.Lineage) error {
	for _, agent := range lineage.Running {
		o, err := transcript.OnATask(agent)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "still at work: %s, started by %s, last wrote %s. The task below is taken: it is left out until that agent has reported on it, and the next one is told to leave it alone.\n",
			o.ID, o.By, text.Ago(time.Since(o.Wrote)))
		for _, line := range text.SplitLines(o.Told, false) {
			fmt.Fprintln(stdout, strings.TrimRight("  "+line, " "))
		}
	}
	return nil
}

// atWork reports whether an agent whose work is handed on is still at work.
func atWork(lineage charge.Lineage, agent charge.Agent) bool {
	return slices.ContainsFunc(lineage.Running, func(a charge.Agent) bool { return a.Path == agent.Path })
}

// entries brings the settings entries up to date, and says what they do for
// the charge's agents' starts when that is not plainly that they hand over.
func entries(stdout io.Writer, name, project string) {
	before := register.ReadEntries()
	refreshed := register.Refresh(project)
	after := register.ReadEntries()
	named := after.Every || slices.Contains(after.Charges, name)
	switch {
	case named && !before.Every && !slices.Contains(before.Charges, name):
		fmt.Fprintf(stdout, "hook entries: they name %s now, in %s; Claude Code takes them up in this session\n", name, own.Settings())
	case !named && refreshed != nil:
		fmt.Fprintf(stdout, "hook entries: they don't name %s, so its agents start with nothing; bringing them up to date failed: %v\n", name, refreshed)
	case !named:
		fmt.Fprintf(stdout, "hook entries: they don't name %s, so its agents start with nothing; `pipefall status` says why\n", name)
	}
}

// runes is the first n characters of s.
func runes(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}
