// Package next says, before an agent of a charge starts, what its handover
// will be: the charge's previous agent (the latest by its log's time), how many
// parts its handover cuts into and how many fit, its lines, the sessions it
// covers, and its last lines, so a wrong or missing handover is seen before an
// agent starts on it.
//
// It renders through the hook's own code into the hook's own folder, so the
// hook reuses the rendering as long as the previous agent's log does not change
// before the start.
package next

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/cli"
	"github.com/elijahmontenegro/pipefall/internal/parts"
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
	rendering, err := charge.Render(log, c.Sessions, folder)
	if err != nil {
		fmt.Fprintf(stderr, "pipefall next: %v\n", err)
		return 1
	}
	stem, err := charge.RenderingStem(log, c.Sessions)
	if err != nil {
		fmt.Fprintf(stderr, "pipefall next: %v\n", err)
		return 1
	}
	pieces := parts.Cut(rendering)
	lines := text.SplitLines(rendering, false)
	fit := ""
	if from, to := parts.Left(len(pieces), parts.Count); from > 0 {
		fit = fmt.Sprintf("  (DOES NOT FIT: parts %d to %d, the oldest after the first, will be left out)", from, to)
	}
	fmt.Fprintf(stdout, "previous agent: %s (session %s)\n", filepath.Base(log), filepath.Base(filepath.Dir(filepath.Dir(log))))
	fmt.Fprintf(stdout, "parts: %d of %d%s, lines: %d, sessions: %d, rendering: %s.md\n",
		len(pieces), parts.Count, fit, len(lines), c.Sessions, stem)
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
