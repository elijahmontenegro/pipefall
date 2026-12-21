package charge_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/fixture"
)

func TestFrontmatterReadsTheSimpleLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.md")
	os.WriteFile(path, []byte("---\r\nname: builder\r\ndescription: \"quoted: with a colon\" \r\n"+
		"  indented: no\r\n\tTabbed: no\r\nmemory: 'user'\r\nempty:\r\n: no key\r\n---\r\nafter: no\r\n"), 0o644)
	got := charge.Frontmatter(path)
	want := map[string]string{"name": "builder", "description": "quoted: with a colon", "memory": "user", "empty": ""}
	if len(got) != len(want) {
		t.Fatalf("Frontmatter: %q", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %q, want %q", k, got[k], v)
		}
	}
	os.WriteFile(path, []byte("no frontmatter\n---\nname: x\n"), 0o644)
	if got := charge.Frontmatter(path); len(got) != 0 {
		t.Errorf("a file without frontmatter: %q", got)
	}
}

func TestFindTakesTheFirstDefinitionThatNamesTheType(t *testing.T) {
	p := fixture.New(t, 10)
	p.Setenv()
	p.Define("builder", "pipefall: yes\npipefall-sessions: 0", "")
	p.Define("builder", "pipefall: true", filepath.Join(p.Claude, "agents"))
	p.Define("reviewer", "pipefall: false", "")
	p.Define("reviewer", "pipefall: true", filepath.Join(p.Claude, "agents"))
	p.Define("person", "pipefall: ON\npipefall-sessions: five", filepath.Join(p.Claude, "agents"))
	c := charge.Find("builder", p.Project)
	if c == nil || c.Memory != "local" || !strings.HasPrefix(c.Definition, p.Project) {
		t.Errorf("builder: %+v", c)
	}
	if c := charge.Find("reviewer", p.Project); c != nil {
		t.Errorf("the project's definition says no charge, and it decides: %+v", c)
	}
	if c := charge.Find("person", p.Project); c == nil {
		t.Errorf("person: %+v", c)
	}
	if c := charge.Find("Explore", p.Project); c != nil {
		t.Errorf("an agent with no definition: %+v", c)
	}
	if c := charge.Find("", p.Project); c != nil {
		t.Errorf("an agent with no type: %+v", c)
	}
	// A project that isn't known has no definitions of its own.
	if c := charge.Find("person", ""); c == nil {
		t.Error("a charge of the person's isn't found where the project isn't known")
	}
	if got := c.MemoryIndex(p.Project); got != filepath.Join(p.Project, ".claude", "agent-memory-local", "builder", "MEMORY.md") {
		t.Errorf("MemoryIndex: %q", got)
	}
}
