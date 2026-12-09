package hooks

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/restore"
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

// TestEveryEntryRunsTheBinaryInExecForm: the settings entries, for a charge.
func TestEveryEntryRunsTheBinaryInExecForm(t *testing.T) {
	const command = "/home/someone/.claude/pipefall/bin/0.4.0/pipefall"
	data, err := json.Marshal(For(command, []string{"builder"}))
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
	want := map[string]struct {
		matcher string
		count   int
		first   []string
		timeout float64
		async   bool
	}{
		"SubagentStart": {"^(builder)$", 64, []string{"handover", "--part", "1", "--parts", "64"}, HandoverTimeout, false},
		"SessionStart":  {"compact", 64, []string{"restore", "--part", "1", "--parts", "64"}, RestoreTimeout, false},
		"PreCompact":    {"", 1, []string{"restore", "prepare"}, PrepareTimeout, true},
	}
	if len(events) != len(want) {
		t.Errorf("events: %d, want %d", len(events), len(want))
	}
	for event, w := range want {
		groups := events[event]
		if event == "SessionStart" {
			if len(groups) != 2 || groups[1].Matcher == nil || *groups[1].Matcher != "startup" || len(groups[1].Hooks) != 1 ||
				!slices.Equal(argList(groups[1].Hooks[0]["args"]), []string{"upkeep"}) || groups[1].Hooks[0]["command"] != command {
				t.Errorf("SessionStart's second group should be one upkeep entry at startup: %v", groups)
			}
			groups = groups[:1]
		}
		if len(groups) != 1 {
			t.Errorf("%s: %d groups", event, len(groups))
			continue
		}
		g := groups[0]
		matcher := "" // none: every trigger
		if g.Matcher != nil {
			matcher = *g.Matcher
		}
		if matcher != w.matcher {
			t.Errorf("%s: matcher %q, want %q", event, matcher, w.matcher)
		}
		if len(g.Hooks) != w.count {
			t.Errorf("%s: %d entries, want %d", event, len(g.Hooks), w.count)
		}
		for k, h := range g.Hooks {
			if h["type"] != "command" || h["command"] != command || h["timeout"] != w.timeout {
				t.Errorf("%s entry %d: %v", event, k+1, h)
			}
			if async, _ := h["async"].(bool); async != w.async {
				t.Errorf("%s entry %d: async %v", event, k+1, h["async"])
			}
			args := argList(h["args"])
			if k == 0 && !slices.Equal(args, w.first) {
				t.Errorf("%s entry 1: args %v, want %v", event, args, w.first)
			}
			if w.count > 1 && (len(args) != 5 || args[2] != strconv.Itoa(k+1)) {
				t.Errorf("%s entry %d: args %v", event, k+1, args)
			}
		}
	}
	if n := For(command, []string{"builder"}).Count(); n != 130 {
		t.Errorf("%d entries for one charge, want 64 + 64 + 1 + 1", n)
	}
}

// TestWithNoChargesNoAgentStartRunsPipefall: no SubagentStart entry at all.
func TestWithNoChargesNoAgentStartRunsPipefall(t *testing.T) {
	e := For("/p/pipefall", nil)
	if e.SubagentStart != nil || e.Count() != 66 {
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
	if every.Count() != parts.Count+restore.Count+1 || len(every.SessionStart) != 1 || every.SessionStart[0].Matcher != "compact" {
		t.Errorf("managed entries hold the upkeep, or miss a compaction's: %d entries, %+v", every.Count(), every.SessionStart)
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

// TestTheTimeoutsCoverTheWaits: a part's timeout must outlast what it may
// wait for, or Claude Code kills it before it goes in.
func TestTheTimeoutsCoverTheWaits(t *testing.T) {
	seconds := func(n int) time.Duration { return time.Duration(n) * time.Second }
	handover := charge.Wait + time.Duration(parts.Count-1)*parts.AfterExit
	if seconds(HandoverTimeout) < handover+30*time.Second {
		t.Errorf("a handover's parts may take %s, and their timeout is %d s", handover, HandoverTimeout)
	}
	restoring := restore.Deadline + time.Duration(restore.Count-1)*parts.AfterExit
	if seconds(RestoreTimeout) < restoring+30*time.Second {
		t.Errorf("a restore's parts may take %s, and their timeout is %d s", restoring, RestoreTimeout)
	}
	if seconds(PrepareTimeout) < restore.RenderTimeout+60*time.Second {
		t.Errorf("prepare may render for %s, and its timeout is %d s", restore.RenderTimeout, PrepareTimeout)
	}
}
