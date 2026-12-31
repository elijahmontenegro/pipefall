package pipefall

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/targs"
	"github.com/elijahmontenegro/pipefall/internal/transcript"
)

// examples are a document's command lines in code blocks that run
// `transcript`, its words after the command.
func examples(t *testing.T, path, command string) [][]string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var found [][]string
	fenced := false
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "```") {
			fenced = !fenced
			continue
		}
		if rest, ok := strings.CutPrefix(line, command); fenced && ok && (rest == "" || strings.HasPrefix(rest, " ")) {
			found = append(found, strings.Fields(rest))
		}
	}
	return found
}

// TestTheDocumentedCommandsParse runs every transcript command the docs show
// through the command's own parser: the page on transcripts and the transcript
// skill show at least five each, and the README any it shows.
func TestTheDocumentedCommandsParse(t *testing.T) {
	for _, doc := range []struct {
		path, command string
		least         int
	}{
		{"docs/transcript.md", "pipefall transcript", 5},
		{"skill/transcript/SKILL.md", `"${PIPEFALL}" transcript`, 5},
		{"README.md", "pipefall transcript", 0},
	} {
		found := examples(t, doc.path, doc.command)
		if len(found) < doc.least {
			t.Errorf("%s shows %d transcript commands", doc.path, len(found))
		}
		for _, args := range found {
			if _, err := targs.Parse(args); err != nil && err != targs.ErrHelp {
				t.Errorf("%s: transcript %q: %v", doc.path, args, err)
			}
		}
	}
}

// TestEveryOptionIsDocumented: each option the command's help names is on the
// page on transcripts, which the README links, and in the transcript skill.
func TestEveryOptionIsDocumented(t *testing.T) {
	options := regexp.MustCompile(`(?m)^  (?:-[a-z], )?(--[a-z-]+)`).FindAllStringSubmatch(targs.Help, -1)
	if len(options) < 15 {
		t.Fatalf("the help names %d options", len(options))
	}
	for _, path := range []string{"docs/transcript.md", "skill/transcript/SKILL.md"} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range options {
			if o[1] == "--help" && path == "skill/transcript/SKILL.md" {
				continue
			}
			if !regexp.MustCompile(`(^|[^a-z-])` + o[1] + `($|[^a-z-])`).Match(data) {
				t.Errorf("%s doesn't name %s", path, o[1])
			}
		}
		if !strings.Contains(string(data), "--around") {
			t.Errorf("%s doesn't say --around is --cap", path)
		}
	}
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(readme), "(docs/transcript.md)") {
		t.Error("the README doesn't link the page on transcripts")
	}
}

// TestTheREADMEQuotesWhatANewAgentIsTold: word for word, of the record, and of another
// agent at work.
func TestTheREADMEQuotesWhatANewAgentIsTold(t *testing.T) {
	data, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	var quoted []string
	for line := range strings.Lines(string(data)) {
		if words, ok := strings.CutPrefix(line, "> "); ok {
			quoted = append(quoted, strings.Fields(words)...)
		}
	}
	told := transcript.ToANewAgent + "\n" + transcript.OfAnother(transcript.AtWork{ID: "agent-a1b2c3", By: `the session "Orchard"`,
		Wrote: time.Date(2026, 3, 2, 10, 44, 0, 0, time.UTC), Told: "\U0000276F Build the export button."})
	if got, want := strings.Join(quoted, " "), strings.Join(strings.Fields(told), " "); got != want {
		t.Errorf("the README quotes\n%s\nwhere a new agent is told\n%s", got, want)
	}
}

// TestNoOutsideRendererIsDocumented: the docs name no outside renderer and
// no Python.
func TestNoOutsideRendererIsDocumented(t *testing.T) {
	for _, path := range []string{"README.md", "CONTRIBUTING.md", "skill/SKILL.md", "skill/transcript/SKILL.md", "docs/transcript.md", "templates/charge.md"} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, word := range []string{"PIPEFALL_TRANSCRIPT", "transcript.py", "Python", "python", ".py`"} {
			if strings.Contains(string(data), word) {
				t.Errorf("%s names %s", path, word)
			}
		}
	}
}

// TestTheToolsCONTRIBUTINGNamesAreThere: each tool CONTRIBUTING.md names is
// in tools/, and each there is named.
func TestTheToolsCONTRIBUTINGNamesAreThere(t *testing.T) {
	contributing, err := os.ReadFile("CONTRIBUTING.md")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir("tools")
	if err != nil {
		t.Fatal(err)
	}
	named := map[string]bool{}
	for _, m := range regexp.MustCompile("`(?:go run \\./)?tools/([a-z]+)").FindAllStringSubmatch(string(contributing), -1) {
		named[m[1]] = true
	}
	for _, e := range entries {
		if e.IsDir() && !named[e.Name()] && !strings.Contains(string(contributing), "`"+e.Name()+"`") {
			t.Errorf("CONTRIBUTING.md doesn't name tools/%s", e.Name())
		}
		delete(named, e.Name())
	}
	for name := range named {
		t.Errorf("CONTRIBUTING.md names tools/%s, which isn't there", name)
	}
}

// TestTheDocsLinksAreThere: every link from the README and CONTRIBUTING.md to
// a file of the repository leads to one.
func TestTheDocsLinksAreThere(t *testing.T) {
	link := regexp.MustCompile(`\]\(([^)#:]+)(?:#[^)]*)?\)`)
	for _, path := range []string{"README.md", "CONTRIBUTING.md"} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		found := link.FindAllStringSubmatch(string(data), -1)
		if path == "README.md" && len(found) < 3 {
			t.Errorf("the README links %d files", len(found))
		}
		for _, m := range found {
			if _, err := os.Stat(filepath.FromSlash(m[1])); err != nil {
				t.Errorf("%s links %s: %v", path, m[1], err)
			}
		}
	}
}

// TestChargeHasOneSenseDefinedBeforeUse: the one-liners a person meets first,
// where nothing can be defined, never say "charge"; the README's first
// "charge" is where it defines one, a long-running agent.
func TestChargeHasOneSenseDefinedBeforeUse(t *testing.T) {
	var lines []string
	for _, path := range []string{".claude-plugin/plugin.json", ".claude-plugin/marketplace.json"} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile(`"description":\s*"([^"]*)"`).FindAllStringSubmatch(string(data), -1) {
			lines = append(lines, path+": "+m[1])
		}
	}
	workflow, err := os.ReadFile(".github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	_, notes, _ := strings.Cut(string(workflow), "name: Publish the GitHub release")
	notes, _, _ = strings.Cut(notes, "} > notes.md")
	for _, line := range strings.Split(notes, "\n") {
		if strings.Contains(line, "echo \"") {
			lines = append(lines, "release notes: "+strings.TrimSpace(line))
		}
	}
	if len(lines) < 5 {
		t.Fatalf("found %d one-liners: %q", len(lines), lines)
	}
	for _, line := range lines {
		if strings.Contains(strings.ToLower(line), "charge") {
			t.Errorf("a one-liner says charge, which it can't define: %s", line)
		}
	}
	data, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := strings.ReplaceAll(string(data), "\r\n", "\n")
	first := strings.Index(strings.ToLower(readme), "charge")
	if definition := "a **charge**: a long-running agent, one role carried by one\n   agent after another."; first < 4 ||
		!strings.HasPrefix(readme[first-4:], definition) {
		t.Errorf("the README's first \"charge\" isn't its definition: %q", readme[max(0, first-40):min(len(readme), first+80)])
	}
}
