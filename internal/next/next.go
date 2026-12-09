// Package next says, before an agent of a charge starts, what its handover
// will be: the charge's previous agent (the latest by its log's time), the
// budget and where it comes from, how many parts its handover cuts into and how
// many go in, its lines, the sessions it covers, and its last lines, so a wrong
// or missing handover is seen before an agent starts on it.
//
// It renders through the hook's own code into the hook's own folder, so the
// hook reuses the rendering as long as the previous agent's log does not change
// before the start.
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

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/cli"
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/register"
	"github.com/elijahmontenegro/pipefall/internal/text"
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
	log := charge.PreviousLog(projectFolder, name, "")
	if log == "" {
		fmt.Fprintf(stdout, "no earlier agent of %s in %s: the next one starts with no handover\n", name, project)
		return 0
	}
	folder, err := charge.Renderings(projectFolder, charge.DataRoot(a.Options["data"]))
	if err != nil {
		fmt.Fprintf(stderr, "pipefall next: %v\n", err)
		return 1
	}
	info, err := os.Stat(log)
	if err != nil {
		fmt.Fprintf(stderr, "pipefall next: %v\n", err)
		return 1
	}
	stem := charge.StemOf(log, info, c.Sessions)
	budget := c.Budget(log, info.Size())
	rendering, err := charge.Render(log, c.Sessions, folder)
	if err != nil {
		fmt.Fprintf(stderr, "pipefall next: %v\n", err)
		return 1
	}
	pieces := parts.Cut(rendering)
	fits := budget.Count(pieces, parts.Count, filepath.Join(folder, stem+".md"))
	lines := text.SplitLines(rendering, false)
	left := ""
	if from, to := parts.Left(len(pieces), fits); from > 0 {
		left = fmt.Sprintf(" (%d to %d, the oldest after the first, are left out)", from, to)
	}
	fmt.Fprintf(stdout, "previous agent: %s (session %s)\n", filepath.Base(log), filepath.Base(filepath.Dir(filepath.Dir(log))))
	fmt.Fprintf(stdout, "budget: %s\n", budget.Says(c, log))
	fmt.Fprintf(stdout, "parts: %d of %d go in%s, lines: %d, sessions: %d, transcript: %s.md\n",
		fits, len(pieces), left, len(lines), c.Sessions, stem)
	for number, line := range lines {
		if strings.HasPrefix(line, "# Session:") {
			fmt.Fprintf(stdout, "  line %d: %s\n", number+1, runes(line, 110))
		}
	}
	fmt.Fprintln(stdout, "last lines:")
	for _, line := range lines[max(0, len(lines)-6):] {
		fmt.Fprintf(stdout, "  %s\n", line)
	}
	return 0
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
