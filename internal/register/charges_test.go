package register

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/hooks"
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/release"
	"github.com/elijahmontenegro/pipefall/internal/restore"
	"github.com/elijahmontenegro/pipefall/internal/settings"
)

// define writes a made-up subagent's definition into a folder of definitions,
// a charge or not.
func define(t *testing.T, folder, name string, isCharge bool) {
	t.Helper()
	body := "---\nname: " + name + "\ndescription: a made-up agent\n"
	if isCharge {
		body += "pipefall: true\n"
	}
	body += "---\nYou are a made-up agent.\n"
	os.MkdirAll(folder, 0o755)
	if err := os.WriteFile(filepath.Join(folder, name+".md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// firing is how many of pipefall's entries in the user's settings Claude Code
// runs at the start of an agent of this type, by its matching rule.
func firing(t *testing.T, agentType string) int {
	t.Helper()
	data, _ := os.ReadFile(own.Settings())
	var file struct {
		Hooks map[string][]hooks.Group `json:"hooks"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, g := range file.Hooks["SubagentStart"] {
		if fixture.Fires(g.Matcher, agentType) {
			for _, h := range g.Hooks {
				if own.Mine(h.Command) {
					n++
				}
			}
		}
	}
	return n
}

// asInstalled is the own copy of version, run by its settings entries.
func asInstalled(version string) {
	own.Self, release.Version = func() string { return own.Binary(version) }, version
}

// TestOnlyTheChargesAgentStartsRunPipefall: the plugin's first run puts in
// entries that fire for the project's charge and the person's, and for no
// other agent: Claude Code's own, or a subagent that isn't a charge.
func TestOnlyTheChargesAgentStartsRunPipefall(t *testing.T) {
	w := setup(t)
	t.Setenv("CLAUDE_PROJECT_DIR", w.project)
	define(t, charge.ProjectDefinitions(w.project), "builder", true)
	define(t, charge.ProjectDefinitions(w.project), "helper", false)
	define(t, charge.PersonsDefinitions(), "reviewer", true)
	plugin := binary(t, filepath.Dir(w.plugin), "0.4.0")
	own.Self, release.Version = func() string { return plugin }, "0.4.0"
	upkeep(t, "s1")
	installedAs(t, "0.4.0")
	for _, agentType := range []string{"Explore", "general-purpose", "Plan", "statusline-setup", "helper", "build", "Builder"} {
		if n := firing(t, agentType); n != 0 {
			t.Errorf("an agent of type %s starts %d pipefall processes", agentType, n)
		}
	}
	for _, agentType := range []string{"builder", "reviewer"} {
		if n := firing(t, agentType); n != parts.Count {
			t.Errorf("an agent of the charge %s starts %d pipefall processes, want %d", agentType, n, parts.Count)
		}
	}
	if e := ReadEntries(); e.Total != 2*parts.Count+2 || e.Every || !slices.Equal(e.Charges, []string{"builder", "reviewer"}) {
		t.Errorf("the entries: %+v", e)
	}
}

// TestWithNoChargesThereIsNoSubagentStartEntry: and so no agent's start runs
// pipefall at all.
func TestWithNoChargesThereIsNoSubagentStartEntry(t *testing.T) {
	w := setup(t)
	t.Setenv("CLAUDE_PROJECT_DIR", w.project)
	define(t, charge.ProjectDefinitions(w.project), "helper", false)
	plugin := binary(t, filepath.Dir(w.plugin), "0.4.0")
	own.Self, release.Version = func() string { return plugin }, "0.4.0"
	upkeep(t, "s1")
	installedAs(t, "0.4.0")
	if e := ReadEntries(); e.Count["SubagentStart"] != 0 || e.Total != restore.Count+2 {
		t.Errorf("with no charges: %+v", e)
	}
	if n := firing(t, "helper"); n != 0 {
		t.Errorf("a start runs %d pipefall processes", n)
	}
}

// TestANewChargeJoinsAndARemovedOneLeaves: each session's upkeep brings the
// entries up to date with the charges there are, and writes nothing when
// they are.
func TestANewChargeJoinsAndARemovedOneLeaves(t *testing.T) {
	w := setup(t)
	t.Setenv("CLAUDE_PROJECT_DIR", w.project)
	agents := charge.ProjectDefinitions(w.project)
	define(t, agents, "builder", true)
	plugin := binary(t, filepath.Dir(w.plugin), "0.4.0")
	own.Self, release.Version = func() string { return plugin }, "0.4.0"
	upkeep(t, "s1")
	asInstalled("0.4.0")

	before, _ := os.ReadFile(own.Settings())
	backups, _ := filepath.Glob(filepath.Join(own.Backups(), "*"))
	upkeep(t, "s2")
	if after, _ := os.ReadFile(own.Settings()); !bytes.Equal(after, before) {
		t.Error("with the same charges, the settings were written again")
	}
	if again, _ := filepath.Glob(filepath.Join(own.Backups(), "*")); len(again) != len(backups) {
		t.Errorf("with the same charges, a backup was made: %d then %d", len(backups), len(again))
	}

	define(t, agents, "planner", true)
	upkeep(t, "s3")
	if firing(t, "planner") != parts.Count || firing(t, "builder") != parts.Count {
		t.Errorf("a new charge should join the old: %+v", ReadEntries())
	}

	define(t, agents, "builder", false)
	upkeep(t, "s4")
	if firing(t, "builder") != 0 || firing(t, "planner") != parts.Count {
		t.Errorf("a definition no longer marked should leave: %+v", ReadEntries())
	}

	// Another project's charge stays while that project marks it, and leaves
	// with the project.
	other := filepath.Join(filepath.Dir(w.project), "other")
	define(t, charge.ProjectDefinitions(other), "scribe", true)
	if err := Refresh(other); err != nil {
		t.Fatal(err)
	}
	upkeep(t, "s5")
	if firing(t, "scribe") != parts.Count {
		t.Errorf("another project's charge should stay: %+v", ReadEntries())
	}
	os.RemoveAll(other)
	os.Remove(filepath.Join(agents, "planner.md"))
	upkeep(t, "s6")
	if e := ReadEntries(); e.Count["SubagentStart"] != 0 || len(e.Charges) != 0 {
		t.Errorf("with no charges left, the SubagentStart entries should go: %+v", e)
	}
	if data, _ := os.ReadFile(chargesFile()); strings.Contains(string(data), "other") || strings.Contains(string(data), "planner") {
		t.Errorf("the record of charges keeps what is gone: %s", data)
	}
	installedAs(t, "0.4.0")
}

// TestAChargeMadeMidSessionIsNamedBeforeItsNextAgent: Refresh, as `pipefall
// next` runs it, names a charge made since the session started.
func TestAChargeMadeMidSessionIsNamedBeforeItsNextAgent(t *testing.T) {
	w := setup(t)
	t.Setenv("CLAUDE_PROJECT_DIR", w.project)
	if _, err := Install(binary(t, t.TempDir(), "0.4.0"), "0.4.0", ByPlugin, false); err != nil {
		t.Fatal(err)
	}
	asInstalled("0.4.0")
	define(t, charge.ProjectDefinitions(w.project), "builder", true)
	if firing(t, "builder") != 0 {
		t.Fatal("named before anything looked")
	}
	if err := Refresh(w.project); err != nil {
		t.Fatal(err)
	}
	if n := firing(t, "builder"); n != parts.Count {
		t.Errorf("after Refresh, a builder's start runs %d processes", n)
	}

	// Another version than the entries' records the charge, and leaves the
	// entries to the version that lays them out.
	define(t, charge.ProjectDefinitions(w.project), "planner", true)
	release.Version = "0.3.9"
	if err := Refresh(w.project); err != nil {
		t.Fatal(err)
	}
	if firing(t, "planner") != 0 {
		t.Error("a version the entries don't run rewrote them")
	}
	if known := KnownCharges(""); !slices.Equal(known, []string{"builder", "planner"}) {
		t.Errorf("the record should hold the new charge all the same: %v", known)
	}
}

// oldLayout is the entries pipefall 0.3 kept in the user's settings: every
// agent's start (40 parts), and the restore's.
func oldLayout(command string) hooks.Events {
	numbered := func(name string, n, timeout int) []hooks.Hook {
		var list []hooks.Hook
		for k := 1; k <= n; k++ {
			list = append(list, hooks.Hook{Type: "command", Command: command,
				Args: []string{name, "--part", strconv.Itoa(k), "--parts", strconv.Itoa(n)}, Timeout: timeout})
		}
		return list
	}
	return hooks.Events{
		SubagentStart: []hooks.Group{{Matcher: "*", Hooks: numbered("handover", 40, 300)}},
		SessionStart: []hooks.Group{{Matcher: "compact", Hooks: numbered("restore", 64, 180)},
			{Matcher: "startup", Hooks: []hooks.Hook{{Type: "command", Command: command, Args: []string{"upkeep"}, Timeout: 60}}}},
		PreCompact: []hooks.Group{{Hooks: []hooks.Hook{{Type: "command", Command: command,
			Args: []string{"restore", "prepare"}, Timeout: 1500, Async: true}}}},
	}
}

// withOldLayout is pipefall 0.3.0 installed by its plugin, with the entries it
// laid out.
func withOldLayout(t *testing.T) {
	t.Helper()
	if _, err := Install(binary(t, t.TempDir(), "0.3.0"), "0.3.0", ByPlugin, false); err != nil {
		t.Fatal(err)
	}
	old := oldLayout(own.Command(own.Binary("0.3.0")))
	if _, _, err := settings.Update(own.Settings(), &old, own.Mine, own.Backups(), settings.Made{}); err != nil {
		t.Fatal(err)
	}
	if e := ReadEntries(); e.Total != 106 || !e.Every {
		t.Fatalf("the old layout: %+v", e)
	}
}

// TestThePluginsUpdateReplacesTheOldLayout: the plugin updated to this
// version puts the new entries in place of the 106 old ones, whole, and keeps
// the person's own.
func TestThePluginsUpdateReplacesTheOldLayout(t *testing.T) {
	w := setup(t)
	t.Setenv("CLAUDE_PROJECT_DIR", w.project)
	define(t, charge.ProjectDefinitions(w.project), "builder", true)
	withOldLayout(t)
	plugin := binary(t, filepath.Dir(w.plugin), "0.4.0")
	own.Self, release.Version = func() string { return plugin }, "0.4.0"
	upkeep(t, "s1")
	installedAs(t, "0.4.0")
	if e := ReadEntries(); e.Total != 130 || e.Every || !slices.Equal(e.Charges, []string{"builder"}) {
		t.Errorf("after the plugin's update: %+v", e)
	}
	if firing(t, "Explore") != 0 || firing(t, "builder") != parts.Count {
		t.Errorf("an Explore start runs %d processes, a builder's %d", firing(t, "Explore"), firing(t, "builder"))
	}
}

// TestAnUpdateOfTheProgramReplacesTheOldLayout: pipefall's program updated
// by its own updater (switch) lays the entries out anew, on trial and once
// proven, naming the charges of the projects Claude Code lists, as 0.3 kept
// no record of them and its upkeep runs through the trial; the 0.3 plugin's
// upkeep, still installed, puts nothing back.
func TestAnUpdateOfTheProgramReplacesTheOldLayout(t *testing.T) {
	w := setup(t)
	t.Setenv("CLAUDE_PROJECT_DIR", w.project)
	define(t, charge.ProjectDefinitions(w.project), "builder", true)
	withOldLayout(t)
	config, _ := json.Marshal(map[string]any{"projects": map[string]any{
		filepath.ToSlash(w.project): map[string]any{}, filepath.Join(w.home, "gone"): map[string]any{}}})
	os.WriteFile(claude.Config(), config, 0o644)
	asInstalled("0.4.0")
	self := binary(t, t.TempDir(), "0.4.0")
	if err := Switch(self, "0.4.0", "0.3.0", "", ""); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(own.Settings())
	trial := hooks.Watched(own.Command(own.Binary("0.4.0")), own.Command(own.Binary("0.3.0")), []string{"builder"})
	if err := settings.Check(data, &trial, own.Mine); err != nil {
		t.Fatalf("on trial: %v", err)
	}
	// The 0.3 plugin's upkeep at the next start keeps out of a newer copy.
	plugin := binary(t, filepath.Dir(w.plugin), "0.3.0")
	own.Self, release.Version = func() string { return plugin }, "0.3.0"
	upkeep(t, "s1")
	if data, _ := os.ReadFile(own.Settings()); settings.Check(data, &trial, own.Mine) != nil {
		t.Error("the old plugin's upkeep changed the entries")
	}
	asInstalled("0.4.0")
	if err := Switch(own.Binary("0.4.0"), "0.4.0", "", "", ""); err != nil {
		t.Fatal(err)
	}
	installedAs(t, "0.4.0")
	if firing(t, "Explore") != 0 {
		t.Error("after the update, an Explore start runs pipefall")
	}
}

// TestTheOwnUpkeepReplacesALayoutItDidntWrite: whatever laid out the entries
// before, the current version's upkeep puts its own in their place.
func TestTheOwnUpkeepReplacesALayoutItDidntWrite(t *testing.T) {
	w := setup(t)
	t.Setenv("CLAUDE_PROJECT_DIR", w.project)
	define(t, charge.ProjectDefinitions(w.project), "builder", true)
	if _, err := Install(binary(t, t.TempDir(), "0.4.0"), "0.4.0", ByPlugin, false); err != nil {
		t.Fatal(err)
	}
	old := oldLayout(own.Command(own.Binary("0.4.0")))
	settings.Update(own.Settings(), &old, own.Mine, own.Backups(), settings.Made{})
	asInstalled("0.4.0")
	upkeep(t, "s1")
	installedAs(t, "0.4.0")
	if e := ReadEntries(); e.Every || e.Total != 130 {
		t.Errorf("after the upkeep: %+v", e)
	}
}

// TestStatusSaysWhatTheEntriesName: which charges' starts run pipefall, how
// many entries there are, charges not named yet, and an organisation's.
func TestStatusSaysWhatTheEntriesName(t *testing.T) {
	w := setup(t)
	t.Setenv("CLAUDE_PROJECT_DIR", w.project)
	define(t, charge.ProjectDefinitions(w.project), "builder", true)
	plugin := binary(t, filepath.Dir(w.plugin), "0.4.0")
	own.Self, release.Version = func() string { return plugin }, "0.4.0"
	upkeep(t, "s1")
	status := func() string {
		var out bytes.Buffer
		Status(w.project, &out)
		return out.String()
	}
	for _, want := range []string{": 130 (SubagentStart 64, SessionStart 65, PreCompact 1)",
		"agent starts: only the charges' run pipefall: builder",
		"does the work here: the entries in your settings"} {
		if out := status(); !strings.Contains(out, want) {
			t.Errorf("status should say %q:\n%s", want, out)
		}
	}
	define(t, charge.ProjectDefinitions(w.project), "planner", true)
	if out := status(); !strings.Contains(out, "charges there are now: builder, planner; the entries name them at the next") {
		t.Errorf("status should say a charge isn't named yet:\n%s", out)
	}
	managed, _ := json.Marshal(map[string]any{"allowManagedHooksOnly": true, "hooks": hooks.Managed("pipefall", nil)})
	os.WriteFile(w.managed, managed, 0o644)
	for _, want := range []string{"managed entries: 129, put there by the organisation; agent starts: every one runs pipefall",
		"does the work here: the organisation's entries in managed settings"} {
		if out := status(); !strings.Contains(out, want) {
			t.Errorf("status should say %q:\n%s", want, out)
		}
	}
}
