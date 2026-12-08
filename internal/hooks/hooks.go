// Package hooks says which hooks run pipefall, from the binary's own
// constants: the plugin's hooks/hooks.json, and the same entries for any
// other registration of the binary.
//
// Every entry is in exec form, `command` plus `args`: Claude Code spawns the
// binary with no shell, on every platform. The plugin names
// ${CLAUDE_PLUGIN_ROOT}/dist/pipefall, which on Mac and Linux is the POSIX
// launcher and on Windows resolves to dist/pipefall.exe.
//
// After changing anything here or in the constants it reads, run
// `go run ./tools/hooksjson`; a test fails until hooks.json matches.
package hooks

import (
	"bytes"
	"encoding/json"
	"strconv"

	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/restore"
)

// PluginCommand is how the plugin's hooks name the binary.
const PluginCommand = "${CLAUDE_PLUGIN_ROOT}/dist/pipefall"

// The hooks' timeouts, in seconds, as Claude Code takes them.
const (
	// HandoverTimeout is one part of a handover's: it waits up to
	// charge.Wait for the rendering, then the parts go in one after another.
	HandoverTimeout = 300

	// RestoreTimeout is one part of a restore's: it waits up to
	// restore.Deadline for the rendering, then its parts go in one after
	// another, AfterExit apart, about 136 s in all for 64 parts.
	RestoreTimeout = 180

	// PrepareTimeout is the PreCompact hook's: the copy of the log, then a
	// render of up to restore.RenderTimeout. Claude Code doesn't enforce a
	// timeout on an async hook, so this says what the hook needs, in case it
	// ever does.
	PrepareTimeout = 1500

	// UpkeepTimeout is the upkeep's, at a session's start: it installs or
	// refreshes the own copy, its settings entries and its skills.
	UpkeepTimeout = 60
)

// Hook is one hook entry.
type Hook struct {
	Type    string   `json:"type"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Timeout int      `json:"timeout"`
	Async   bool     `json:"async,omitempty"`
}

// Group is the entries of one matcher.
type Group struct {
	Matcher string `json:"matcher,omitempty"`
	Hooks   []Hook `json:"hooks"`
}

// Events is pipefall's entries for each event it handles.
type Events struct {
	SubagentStart []Group `json:"SubagentStart"`
	SessionStart  []Group `json:"SessionStart"`
	PreCompact    []Group `json:"PreCompact"`
}

// For gives pipefall's hook entries for a binary run as command:
//   - SubagentStart, every agent: parts.Count entries, `handover --part K
//     --parts N`;
//   - SessionStart after a compaction: restore.Count entries, `restore --part
//     K --parts N`;
//   - PreCompact, every trigger: one async entry, `restore prepare`;
//   - SessionStart at a session's start: one entry, `upkeep`.
func For(command string) Events {
	return Events{
		SubagentStart: []Group{{Matcher: "*", Hooks: numbered(command, "handover", parts.Count, HandoverTimeout)}},
		SessionStart: []Group{
			{Matcher: "compact", Hooks: numbered(command, "restore", restore.Count, RestoreTimeout)},
			{Matcher: "startup", Hooks: []Hook{{Type: "command", Command: command, Args: []string{"upkeep"}, Timeout: UpkeepTimeout}}},
		},
		PreCompact: []Group{{Hooks: []Hook{{
			Type: "command", Command: command, Args: []string{"restore", "prepare"},
			Timeout: PrepareTimeout, Async: true,
		}}}},
	}
}

// Watched gives the entries of a version on trial, run as command: those of
// For, except that the upkeep entry runs watcher, the version before, which
// judges the new one and hands over to it once it has proven itself.
func Watched(command, watcher string) Events {
	e := For(command)
	for i, g := range e.SessionStart {
		if g.Matcher == "startup" {
			e.SessionStart[i].Hooks[0].Command = watcher
		}
	}
	return e
}

// numbered is n entries running `command name --part K --parts n`.
func numbered(command, name string, n, timeout int) []Hook {
	hooks := make([]Hook, n)
	for k := range hooks {
		hooks[k] = Hook{
			Type: "command", Command: command,
			Args:    []string{name, "--part", strconv.Itoa(k + 1), "--parts", strconv.Itoa(n)},
			Timeout: timeout,
		}
	}
	return hooks
}

// File is a plugin's hooks file.
type File struct {
	Description string `json:"description"`
	Hooks       Events `json:"hooks"`
}

// Description is what the plugin's hooks file says it does.
const Description = "Pipefall: a charge's previous agent, put into the next one's context as it starts; " +
	"and a session's own record, put back after it compacts. Both go in parts, in order."

// Plugin is the plugin's hooks/hooks.json, as it is committed: indented like
// json.MarshalIndent, except that each entry takes one line.
func Plugin() []byte {
	events := For(PluginCommand)
	list := []struct {
		name   string
		groups []Group
	}{{"SubagentStart", events.SubagentStart}, {"SessionStart", events.SessionStart}, {"PreCompact", events.PreCompact}}
	var b bytes.Buffer
	b.WriteString("{\n  \"description\": " + compact(Description) + ",\n  \"hooks\": {\n")
	for i, e := range list {
		b.WriteString("    " + compact(e.name) + ": [\n")
		for j, g := range e.groups {
			b.WriteString("      {\n")
			if g.Matcher != "" {
				b.WriteString("        \"matcher\": " + compact(g.Matcher) + ",\n")
			}
			b.WriteString("        \"hooks\": [\n")
			for k, h := range g.Hooks {
				b.WriteString("          " + compact(h) + comma(k, len(g.Hooks)) + "\n")
			}
			b.WriteString("        ]\n      }" + comma(j, len(e.groups)) + "\n")
		}
		b.WriteString("    ]" + comma(i, len(list)) + "\n")
	}
	b.WriteString("  }\n}\n")
	return b.Bytes()
}

// compact is v as compact JSON.
func compact(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err) // fixed types: never
	}
	return string(data)
}

// comma is the comma after item i of n, if one follows it.
func comma(i, n int) string {
	if i < n-1 {
		return ","
	}
	return ""
}
