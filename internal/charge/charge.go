// Package charge knows a charge: an agent type whose definition takes one, and
// its lineage, the agents of it that have worked in a project.
//
// A charge is a kind of agent (a builder, a front-end engineer) whose work runs
// longer than one agent's context. Each agent of it starts with the transcript
// of the work before it inserted before its first word. An agent's definition
// takes the charge with one line in its frontmatter, `pipefall: true`; Claude
// Code ignores a key it does not know.
package charge

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// Charge is an agent type that carries a charge, as its definition declares it.
type Charge struct {
	Name       string
	Definition string
	Memory     string
}

// Frontmatter is the simple `key: value` lines of a Markdown file's
// frontmatter.
func Frontmatter(path string) map[string]string {
	fields := map[string]string{}
	content, err := text.ReadFile(path)
	if err != nil || !strings.HasPrefix(content, "---") {
		return fields
	}
	lines := text.SplitLines(content, false)
	for _, line := range lines[1:] {
		if text.TrimSpace(line) == "---" {
			break
		}
		key, value, colon := strings.Cut(line, ":")
		if colon && text.TrimSpace(key) != "" && !strings.HasPrefix(key, " ") && !strings.HasPrefix(key, "\t") {
			fields[text.TrimSpace(key)] = strings.Trim(text.TrimSpace(value), `"'`)
		}
	}
	return fields
}

// ProjectDefinitions is a project's folder of agent definitions.
func ProjectDefinitions(project string) string { return filepath.Join(project, ".claude", "agents") }

// PersonsDefinitions is the person's folder of agent definitions, for every
// project.
func PersonsDefinitions() string { return filepath.Join(claude.Home(), "agents") }

// DefinitionFolders are where agent definitions live, the project's before the
// person's. A project that isn't known ("") has none.
func DefinitionFolders(project string) []string {
	if project == "" {
		return []string{PersonsDefinitions()}
	}
	return []string{ProjectDefinitions(project), PersonsDefinitions()}
}

// definitions are the Markdown files of a folder, in SortPaths' order.
func definitions(folder string) []string {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil
	}
	var paths []string
	for _, entry := range entries {
		if claude.MatchName(entry.Name(), "", ".md") {
			paths = append(paths, filepath.Join(folder, entry.Name()))
		}
	}
	claude.SortPaths(paths)
	return paths
}

// marks reports whether a definition's frontmatter takes a charge.
func marks(fields map[string]string) bool {
	switch strings.ToLower(fields["pipefall"]) {
	case "true", "yes", "on", "1":
		return true
	}
	return false
}

// Marked is the names of the charges a folder of definitions declares, sorted:
// for each name, the first definition that names it decides, as for Find.
func Marked(folder string) []string {
	seen := map[string]bool{}
	var names []string
	for _, path := range definitions(folder) {
		fields := Frontmatter(path)
		name, ok := fields["name"]
		if !ok || name == "" || seen[name] {
			continue
		}
		seen[name] = true
		if marks(fields) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// Find is the charge an agent type carries, or nil when its definition does
// not take one (or it has no definition here, as Claude Code's own agents do
// not). The first definition that names the type decides.
func Find(agentType, project string) *Charge {
	for _, folder := range DefinitionFolders(project) {
		if info, err := os.Stat(folder); err != nil || !info.IsDir() {
			continue
		}
		for _, path := range definitions(folder) {
			fields := Frontmatter(path)
			if name, ok := fields["name"]; !ok || name != agentType {
				continue
			}
			if !marks(fields) {
				return nil
			}
			return &Charge{Name: agentType, Definition: path, Memory: fields["memory"]}
		}
	}
	return nil
}

// MemoryIndex is the index of the memory Claude Code keeps for the charge,
// where its definition asks for one, or "".
func (c *Charge) MemoryIndex(project string) string {
	var folder string
	switch strings.ToLower(c.Memory) {
	case "local":
		folder = filepath.Join(project, ".claude", "agent-memory-local")
	case "project":
		folder = filepath.Join(project, ".claude", "agent-memory")
	case "user":
		folder = filepath.Join(claude.Home(), "agent-memory")
	default:
		return ""
	}
	return filepath.Join(folder, c.Name, "MEMORY.md")
}

// OfType reports whether an agent is of this type: as its meta file says, or,
// when that file cannot be read, as the SubagentStart hook its log records
// near its start says. A restart once left an agent's meta file as nothing but
// null bytes, and the agent was passed over for an older one.
func OfType(meta, log, agentType string) bool {
	if recorded, readable := claude.AgentType(meta); readable {
		return recorded == agentType
	}
	return claude.HookMark(log, agentType)
}
