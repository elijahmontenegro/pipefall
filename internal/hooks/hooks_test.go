package hooks

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/parts"
)

func TestTheCommittedHooksJSONIsWhatTheConstantsGive(t *testing.T) {
	committed, err := os.ReadFile(filepath.Join("..", "..", "hooks", "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	committed = bytes.ReplaceAll(committed, []byte("\r\n"), []byte("\n"))
	if !bytes.Equal(committed, Plugin()) {
		t.Fatal("hooks/hooks.json differs from what the binary's constants give: run `go run ./tools/hooksjson`")
	}
}

func TestTheFileReadsBackAsTheEntries(t *testing.T) {
	var file File
	if err := json.Unmarshal(Plugin(), &file); err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(File{Description: Description, Hooks: PluginEvents()})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := json.Marshal(file); !bytes.Equal(got, want) {
		t.Errorf("hooks.json reads back as\n%s\nwant\n%s", got, want)
	}
}

// TestThePluginHoldsOnlyTheUpkeep: the plugin's own file runs pipefall once,
// at a session's start, to install its program; no agent's start and no
// compaction runs the plugin's binary.
func TestThePluginHoldsOnlyTheUpkeep(t *testing.T) {
	var file struct {
		Hooks map[string][]struct {
			Matcher string           `json:"matcher"`
			Hooks   []map[string]any `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(Plugin(), &file); err != nil {
		t.Fatal(err)
	}
	groups := file.Hooks["SessionStart"]
	if len(file.Hooks) != 1 || len(groups) != 1 || groups[0].Matcher != "startup" || len(groups[0].Hooks) != 1 {
		t.Fatalf("the plugin's hooks are %+v; one upkeep entry at startup was wanted", file.Hooks)
	}
	h := groups[0].Hooks[0]
	if h["command"] != PluginCommand || !slices.Equal(argList(h["args"]), []string{"upkeep"}) || h["timeout"] != float64(UpkeepTimeout) {
		t.Errorf("the upkeep entry: %v", h)
	}
}

func argList(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, x := range list {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}

// entry is one hook entry as a settings file has it.
type entry struct {
	event, matcher, args string
	timeout              float64
	async                bool
}

// entries reads e as Claude Code would, from its JSON: every entry in exec form, running
// command.
func entries(t *testing.T, e Events, command string) []entry {
	t.Helper()
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	var events map[string][]struct {
		Matcher *string          `json:"matcher"`
		Hooks   []map[string]any `json:"hooks"`
	}
	if err := json.Unmarshal(data, &events); err != nil {
		t.Fatal(err)
	}
	var list []entry
	for _, name := range slices.Sorted(maps.Keys(events)) {
		for _, g := range events[name] {
			matcher := "" // none: every one
			if g.Matcher != nil {
				matcher = *g.Matcher
			}
			for _, h := range g.Hooks {
				if h["type"] != "command" || h["command"] != command {
					t.Errorf("%s runs %v", name, h)
				}
				timeout, _ := h["timeout"].(float64)
				async, _ := h["async"].(bool)
				list = append(list, entry{name, matcher, strings.Join(argList(h["args"]), " "), timeout, async})
			}
		}
	}
	return list
}

// TestEveryEntryRunsTheBinaryInExecForm: the settings entries for a charge, all of them.
func TestEveryEntryRunsTheBinaryInExecForm(t *testing.T) {
	const command = "/home/someone/.claude/pipefall/bin/0.4.0/pipefall"
	parts := func(event, matcher, name string) (list []entry) {
		for k := range 40 {
			list = append(list, entry{event, matcher, fmt.Sprintf("%s --part %d --parts 40", name, k+1), 180, false})
		}
		return list
	}
	want := slices.Concat(
		[]entry{
			{"PreCompact", "", "restore prepare", PrepareTimeout, true},
			{"PreCompact", "", "restore ask", AskTimeout, false}, // waited for, or what it prints is lost
			{"PreToolUse", "Agent|SendMessage|Workflow", "tell", 10, false},
		},
		parts("SessionStart", "compact", "restore"),
		[]entry{{"SessionStart", "startup", "upkeep", 60, false}, {"SessionStart", "resume", "tell", 10, false}},
		parts("SubagentStart", "^(builder)$", "handover"),
		[]entry{{"UserPromptSubmit", "", "tell", 10, false}},
	)
	e := For(command, []string{"builder"})
	if got := entries(t, e, command); !slices.Equal(got, want) {
		t.Errorf("the entries are\n%v\nnot\n%v", got, want)
	}
	if n := e.Count(); n != 86 || n != len(want) {
		t.Errorf("%d entries for one charge, want 40 + 40 + 2 + 1 + 3", n)
	}
	// Claude Code's own names for the calls that start an agent or message one.
	for call, fires := range map[string]bool{"Agent": true, "SendMessage": true, "Workflow": true, "Bash": false, "AgentOutput": false, "": false} {
		if fixture.Fires(e.PreToolUse[0].Matcher, call) != fires {
			t.Errorf("before a call of %q it runs: %v", call, !fires)
		}
	}
}

// TestWithNoChargesNothingWaitsForAHandover: no SubagentStart entry at all.
func TestWithNoChargesNothingWaitsForAHandover(t *testing.T) {
	e := For("/p/pipefall", nil)
	if e.SubagentStart != nil || e.Count() != 46 {
		t.Errorf("with no charges: %d entries, SubagentStart %+v", e.Count(), e.SubagentStart)
	}
	if w := Watched("/p/new", "/p/old", nil); w.SubagentStart != nil || w.SessionStart[1].Hooks[0].Command != "/p/old" {
		t.Errorf("a version on trial, with no charges: %+v", w)
	}
}

// TestFiresIsClaudeCodesRule holds the tests' stand-in for Claude Code's
// matching to the examples its hooks reference gives.
func TestFiresIsClaudeCodesRule(t *testing.T) {
	for _, c := range []struct {
		matcher, value string
		fires          bool
	}{
		{"*", "Explore", true}, {"", "Explore", true},
		{"Bash", "Bash", true}, {"Bash", "BashOutput", false},
		{"Edit|Write", "Write", true}, {"Edit|Write", "NotebookEdit", false},
		{"Edit, Write", "Write", true}, {"Edit, Write", "Edit", true},
		{"^Notebook", "NotebookEdit", true}, {"^Notebook", "Edit", false},
		{"mcp__memory__.*", "mcp__memory__create_entities", true},
		{"mcp__memory", "mcp__memory__create_entities", false},
		{"Edit.*", "NotebookEdit", true}, {"^Edit$", "NotebookEdit", false}, {"^Edit$", "Edit", true},
		{"^my-plugin:reviewer$", "my-plugin:reviewer", true}, {"^my-plugin:reviewer$", "other:reviewer", false},
	} {
		if got := fixture.Fires(c.matcher, c.value); got != c.fires {
			t.Errorf("%q for %q: %v, the reference says %v", c.matcher, c.value, got, c.fires)
		}
	}
}

// TestTheMatcherFiresForTheChargesExactly: each charge's name, regular
// expression characters and all, matches only itself; Claude Code's own
// agents and near names don't.
func TestTheMatcherFiresForTheChargesExactly(t *testing.T) {
	names := []string{"builder", "front-end", "a.b", "c+d", "(e)", "f|g", "h^i$", `j\k`, "my-plugin:reviewer",
		"w x", "[y]", "{z}", "q?", "r*", "s,t"}
	m := Matcher(names)
	if m == "" || fixture.Fires(m, "") {
		t.Fatalf("the matcher %q", m)
	}
	for _, name := range names {
		if !fixture.Fires(m, name) {
			t.Errorf("%q doesn't fire for %q", m, name)
		}
	}
	for _, other := range []string{"Explore", "general-purpose", "Plan", "web-fetch", "statusline-setup", "", "aXb", "cd",
		"ccd", "e", "f", "g", "hi", "j", `j\\k`, "k", "y", "z", "q", "rrr", "r", "w", "s", "t", "builder2", "xbuilder",
		"Builder", "builder ", " builder", "front", "my-plugin:reviewerX", "x:my-plugin:reviewer"} {
		if fixture.Fires(m, other) {
			t.Errorf("%q fires for %q", m, other)
		}
	}
	if got, ok := Named(m); !ok || !slices.Equal(got, slices.Sorted(slices.Values(names))) {
		t.Errorf("Named(%q) = %q, %v", m, got, ok)
	}
	for _, foreign := range []string{"*", "", "builder", "^builder$", "^(builder)", "^(a.b)$", `^(a\.b|)$`} {
		if names, ok := Named(foreign); ok {
			t.Errorf("Named(%q) takes it for pipefall's, naming %q", foreign, names)
		}
	}
	if Matcher(nil) != "" || Matcher([]string{"b", "a", "b"}) != "^(a|b)$" {
		t.Errorf("Matcher of none, or of a name twice: %q %q", Matcher(nil), Matcher([]string{"b", "a", "b"}))
	}
}

// TestManagedEntries: every agent's start unless charges are named, the
// command as given, and no upkeep.
func TestManagedEntries(t *testing.T) {
	every := Managed("pipefall", nil)
	if len(every.SubagentStart) != 1 || every.SubagentStart[0].Matcher != "*" || len(every.SubagentStart[0].Hooks) != parts.Count {
		t.Errorf("with no charges named: %+v", every.SubagentStart)
	}
	if every.Count() != 85 || slices.ContainsFunc(every.SessionStart, func(g Group) bool { return g.Matcher == "startup" }) {
		t.Errorf("managed entries hold the upkeep, or miss some: %d entries, %+v", every.Count(), every.SessionStart)
	}
	mine := entries(t, For("pipefall", nil), "pipefall")
	for _, e := range entries(t, every, "pipefall") {
		if e.event != "SubagentStart" && !slices.Contains(mine, e) {
			t.Errorf("the organisation's entries hold one that a person's don't: %v", e)
		}
	}
	named := Managed("/opt/pipefall/pipefall", []string{"reviewer", "builder"})
	if named.SubagentStart[0].Matcher != "^(builder|reviewer)$" || named.PreCompact[0].Hooks[0].Command != "/opt/pipefall/pipefall" {
		t.Errorf("with charges named: %+v", named.SubagentStart[0].Matcher)
	}
	var back struct {
		Hooks Events `json:"hooks"`
	}
	if err := json.Unmarshal(Settings(named), &back); err != nil {
		t.Fatal(err)
	}
	if a, b := compact(back.Hooks), compact(named); a != b {
		t.Errorf("the printed entries read back as\n%s\nwant\n%s", a, b)
	}
}

// TestTheTimesAreOneSet: a part's timeout outlasts what it may wait for, with half
// a minute over for a machine slow to start it, or Claude Code would stop it before
// it goes in; and both hooks' parts have the same.
func TestTheTimesAreOneSet(t *testing.T) {
	needed := parts.Deadline + parts.Wait + time.Duration(parts.Count-1)*parts.AfterExit
	if timeout := time.Duration(PartTimeout) * time.Second; timeout < needed+30*time.Second {
		t.Errorf("a part may take %s, and its timeout is %s", needed, timeout)
	}
	if parts.Wait < 16*time.Second { // parts have started 8 s apart on a loaded machine
		t.Errorf("a part that starts %s after another is shut out", parts.Wait)
	}
	e := For("/p/pipefall", []string{"builder"})
	for _, h := range append(e.SubagentStart[0].Hooks, e.SessionStart[0].Hooks...) {
		if h.Timeout != PartTimeout {
			t.Errorf("%q has a timeout of %d s", h.Args, h.Timeout)
		}
	}
}
