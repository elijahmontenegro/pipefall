// Package hooks says which hooks run pipefall, from the binary's own
// constants: the plugin's hooks/hooks.json, the entries pipefall's installed
// program keeps in the user's settings, and the entries an organisation puts
// in its managed settings.
//
// The plugin's file holds one entry, the upkeep at a session's start, which
// installs pipefall's program and its entries in the user's settings. Those
// entries do the work. Nearly all of them fire only where there is work to do: at
// the start of an agent of a charge, through a SubagentStart matcher that names the
// charges exactly, and when a session or an agent, of any kind, compacts. Only
// `tell` runs besides, with every message and before Claude starts an agent of any
// type or messages one, to see whether there is something to say.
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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/parts"
)

// PluginCommand is how the plugin's hooks name the binary.
const PluginCommand = "${CLAUDE_PLUGIN_ROOT}/dist/pipefall"

// The hooks' timeouts, in seconds, as Claude Code takes them.
const (
	// PartTimeout is a part's, of a handover and of a restore alike: package
	// parts says why (times.go).
	PartTimeout = int(parts.Timeout / time.Second)

	// PrepareTimeout is the PreCompact hook's, which renders a session of any
	// size. Claude Code doesn't enforce a timeout on an async hook, so this says
	// what the hook needs, in case it ever does.
	PrepareTimeout = 1500

	// AskTimeout is the other PreCompact hook's, which prints a sentence. Claude Code
	// waits for it, and adds what it prints to the instructions for the summary.
	AskTimeout = 30

	// UpkeepTimeout is the upkeep's, at a session's start: it installs or
	// refreshes pipefall's program, its settings entries and its skills.
	UpkeepTimeout = 60

	// TellTimeout is that of `tell`, which runs with every message, and holds it up until
	// it returns. That takes a tenth of a second, and a second or two more where there is
	// something to say. Past this, Claude Code goes on without it.
	TellTimeout = 10
)

// acts are the calls that `tell` runs before: those by which Claude starts an agent, or
// has one go on.
const acts = "Agent|SendMessage|Workflow"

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
	SubagentStart    []Group `json:"SubagentStart,omitempty"`
	SessionStart     []Group `json:"SessionStart,omitempty"`
	PreCompact       []Group `json:"PreCompact,omitempty"`
	UserPromptSubmit []Group `json:"UserPromptSubmit,omitempty"`
	PreToolUse       []Group `json:"PreToolUse,omitempty"`
}

// Event is one event, by its name, and the entries for it.
type Event struct {
	Name   string
	Groups []Group
}

// Each is the events that have entries, in the order a settings file gets them.
func (e Events) Each() []Event {
	return slices.DeleteFunc([]Event{
		{"SubagentStart", e.SubagentStart},
		{"SessionStart", e.SessionStart},
		{"PreCompact", e.PreCompact},
		{"UserPromptSubmit", e.UserPromptSubmit},
		{"PreToolUse", e.PreToolUse},
	}, func(x Event) bool { return len(x.Groups) == 0 })
}

// Matcher is a SubagentStart matcher that fires for these agent types and no
// other, or "" for none. Claude Code reads a matcher that holds any character
// besides letters, digits, `_`, `-`, spaces, `,` and `|` as a JavaScript
// regular expression, and tests it anywhere in the agent's type. This one is
// anchored at both ends, `^(a|b)$`, so it matches a whole type; each name is
// written with its own regular-expression characters escaped (QuoteMeta
// escapes exactly JavaScript's syntax characters, which every mode takes
// escaped), so a name such as `a.b` matches only itself.
func Matcher(names []string) string {
	names = slices.Compact(slices.Sorted(slices.Values(names)))
	if len(names) == 0 {
		return ""
	}
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = regexp.QuoteMeta(name)
	}
	return "^(" + strings.Join(quoted, "|") + ")$"
}

// Named is the names a matcher Matcher made fires for, and whether it is one.
func Named(matcher string) ([]string, bool) {
	inner, prefixed := strings.CutPrefix(matcher, "^(")
	inner, suffixed := strings.CutSuffix(inner, ")$")
	if !prefixed || !suffixed || inner == "" {
		return nil, false
	}
	var names []string
	var name strings.Builder
	escaped := false
	for _, r := range inner {
		switch {
		case escaped:
			name.WriteRune(r)
			escaped = false
		case r == '\\':
			escaped = true
		case r == '|':
			names = append(names, name.String())
			name.Reset()
		default:
			name.WriteRune(r)
		}
	}
	names = append(names, name.String())
	if escaped || Matcher(names) != matcher {
		return nil, false
	}
	return names, true
}

// For gives the entries pipefall's installed program keeps in the user's
// settings, for a binary run as command:
//   - SubagentStart, for these charges only: parts.Count entries, `handover
//     --part K --parts N`; with no charges, none;
//   - SessionStart after a compaction: parts.Count entries, `restore --part K
//     --parts N`;
//   - PreCompact, every trigger: one async entry, `restore prepare`, and one that
//     Claude Code waits for, `restore ask`;
//   - SessionStart at a session's start: one entry, `upkeep`;
//   - SessionStart as a session is opened again, UserPromptSubmit, and PreToolUse for
//     the calls that start an agent or message one: one entry each, `tell`.
func For(command string, charges []string) Events {
	e := compaction(command)
	if matcher := Matcher(charges); matcher != "" {
		e.SubagentStart = []Group{{Matcher: matcher, Hooks: numbered(command, "handover")}}
	}
	e.SessionStart = append(e.SessionStart, Group{Matcher: "startup", Hooks: []Hook{upkeep(command)}})
	return e.telling(command)
}

// Watched gives the entries of a version on trial, run as command: those of
// For, except that the upkeep entry runs watcher, the version before, which
// judges the new one and hands over to it once it has proven itself.
func Watched(command, watcher string, charges []string) Events {
	e := For(command, charges)
	for i, g := range e.SessionStart {
		if g.Matcher == "startup" {
			e.SessionStart[i].Hooks[0].Command = watcher
		}
	}
	return e
}

// Managed gives the entries an organisation puts in its managed settings,
// which run where the person's own hooks are locked: those of For, for the
// charges named, or every agent start when none are (managed settings reach
// every project, and so every project's charges). They hold no upkeep: an
// update of pipefall's program is judged by the version before it, which
// only the person's own upkeep entry runs, so where that is locked the
// organisation's install keeps the version.
func Managed(command string, charges []string) Events {
	e := compaction(command)
	matcher := Matcher(charges)
	if matcher == "" {
		matcher = "*"
	}
	e.SubagentStart = []Group{{Matcher: matcher, Hooks: numbered(command, "handover")}}
	return e.telling(command)
}

// telling is e with the entries of `tell`: as a session is opened again, with every
// message, and before Claude starts an agent or messages one.
func (e Events) telling(command string) Events {
	tell := Hook{Type: "command", Command: command, Args: []string{"tell"}, Timeout: TellTimeout}
	e.SessionStart = append(e.SessionStart, Group{Matcher: "resume", Hooks: []Hook{tell}})
	e.UserPromptSubmit = []Group{{Hooks: []Hook{tell}}}
	e.PreToolUse = []Group{{Matcher: acts, Hooks: []Hook{tell}}}
	return e
}

// compaction is the entries for a compaction: the restore's parts after it, and
// before it, its preparation, and what is asked of the summary.
func compaction(command string) Events {
	return Events{
		SessionStart: []Group{{Matcher: "compact", Hooks: numbered(command, "restore")}},
		PreCompact: []Group{{Hooks: []Hook{
			{Type: "command", Command: command, Args: []string{"restore", "prepare"}, Timeout: PrepareTimeout, Async: true},
			{Type: "command", Command: command, Args: []string{"restore", "ask"}, Timeout: AskTimeout},
		}}},
	}
}

// PluginEvents is the plugin's own entries: the upkeep at a session's start,
// and nothing else.
func PluginEvents() Events {
	return Events{SessionStart: []Group{{Matcher: "startup", Hooks: []Hook{upkeep(PluginCommand)}}}}
}

func upkeep(command string) Hook {
	return Hook{Type: "command", Command: command, Args: []string{"upkeep"}, Timeout: UpkeepTimeout}
}

// numbered is an event's parts: parts.Count entries running `command name --part
// K --parts N`.
func numbered(command, name string) []Hook {
	hooks := make([]Hook, parts.Count)
	for k := range hooks {
		hooks[k] = Hook{
			Type: "command", Command: command,
			Args:    []string{name, "--part", strconv.Itoa(k + 1), "--parts", strconv.Itoa(parts.Count)},
			Timeout: PartTimeout,
		}
	}
	return hooks
}

// Count is how many entries e holds.
func (e Events) Count() int {
	n := 0
	for _, x := range e.Each() {
		for _, g := range x.Groups {
			n += len(g.Hooks)
		}
	}
	return n
}

// File is a plugin's hooks file.
type File struct {
	Description string `json:"description"`
	Hooks       Events `json:"hooks"`
}

// Description is what the plugin's hooks file says it does.
const Description = "Pipefall's upkeep at a session's start: it installs pipefall's program, " +
	"whose own entries in your settings do the rest."

// Plugin is the plugin's hooks/hooks.json, as it is committed: indented like
// json.MarshalIndent, except that each entry takes one line.
func Plugin() []byte {
	return layout(compact(Description), PluginEvents())
}

// Settings is e as the "hooks" of a settings file, laid out as Plugin lays
// out hooks.json: for `pipefall hooks`.
func Settings(e Events) []byte {
	return layout("", e)
}

// layout writes a JSON object holding a description, unless it is "", and the
// events of e that have entries as "hooks", one entry a line.
func layout(description string, e Events) []byte {
	list := e.Each()
	var b bytes.Buffer
	b.WriteString("{\n")
	if description != "" {
		b.WriteString("  \"description\": " + description + ",\n")
	}
	b.WriteString("  \"hooks\": {\n")
	for i, e := range list {
		b.WriteString("    " + compact(e.Name) + ": [\n")
		for j, g := range e.Groups {
			b.WriteString("      {\n")
			if g.Matcher != "" {
				b.WriteString("        \"matcher\": " + compact(g.Matcher) + ",\n")
			}
			b.WriteString("        \"hooks\": [\n")
			for k, h := range g.Hooks {
				b.WriteString("          " + compact(h) + comma(k, len(g.Hooks)) + "\n")
			}
			b.WriteString("        ]\n      }" + comma(j, len(e.Groups)) + "\n")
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
