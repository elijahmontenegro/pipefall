package pipefall

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/targs"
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
