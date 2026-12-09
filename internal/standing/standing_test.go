package standing

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/own"
)

// scratch is a Claude home with pipefall's plugin installed, a project, and
// a managed settings file, all in a scratch folder.
func scratch(t *testing.T) (home, project, managed string) {
	t.Helper()
	base := t.TempDir()
	home, project, managed = filepath.Join(base, "claude"), filepath.Join(base, "project"), filepath.Join(base, "managed-settings.json")
	t.Setenv("CLAUDE_CONFIG_DIR", home)
	ManagedFiles = func() []string { return []string{managed} }
	t.Cleanup(func() { ManagedFiles = func() []string { return nil } })
	os.MkdirAll(filepath.Join(home, "plugins"), 0o755)
	os.MkdirAll(filepath.Join(project, ".claude"), 0o755)
	installed(t, home, true)
	return
}

func installed(t *testing.T, home string, yes bool) {
	plugins := map[string]any{"other@market": []any{map[string]any{"scope": "user", "version": "1"}}}
	if yes {
		plugins["pipefall@pipefall"] = []any{map[string]any{"scope": "user", "version": "0.2.0"}}
	}
	write(t, filepath.Join(home, "plugins", "installed_plugins.json"), map[string]any{"version": 2, "plugins": plugins})
}

func write(t *testing.T, path string, v any) {
	t.Helper()
	data, _ := json.Marshal(v)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestOffMeansOff(t *testing.T) {
	off := map[string]any{"enabledPlugins": map[string]any{"pipefall@pipefall": false}}
	on := map[string]any{"enabledPlugins": map[string]any{"pipefall@pipefall": true}}
	for _, c := range []struct {
		name  string
		files func(home, project, managed string) map[string]any
		why   string // in Off(), or "" when the settings side works
	}{
		{"nothing set", func(h, p, m string) map[string]any { return nil }, ""},
		{"on everywhere", func(h, p, m string) map[string]any { return map[string]any{filepath.Join(h, "settings.json"): on} }, ""},
		{"off for the person", func(h, p, m string) map[string]any { return map[string]any{filepath.Join(h, "settings.json"): off} }, "user settings"},
		{"off for the project", func(h, p, m string) map[string]any {
			return map[string]any{filepath.Join(p, ".claude", "settings.json"): off}
		}, "project settings"},
		{"off locally", func(h, p, m string) map[string]any {
			return map[string]any{filepath.Join(p, ".claude", "settings.local.json"): off}
		}, "local settings"},
		{"blocked by name", func(h, p, m string) map[string]any { return map[string]any{m: off} }, "by name"},
		{"a marketplace block alone", func(h, p, m string) map[string]any {
			return map[string]any{m: map[string]any{"strictKnownMarketplaces": []any{map[string]any{"source": "github", "repo": "acme/plugins"}}}}
		}, ""},
		{"another plugin off", func(h, p, m string) map[string]any {
			return map[string]any{filepath.Join(h, "settings.json"): map[string]any{"enabledPlugins": map[string]any{"pipefall-other@x": false}}}
		}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			home, project, managed := scratch(t)
			for path, v := range c.files(home, project, managed) {
				write(t, path, v)
			}
			why := Read(project).Off()
			if c.why == "" && why != "" || c.why != "" && !strings.Contains(why, c.why) {
				t.Errorf("Off() = %q, want %q", why, c.why)
			}
		})
	}
}

func TestUninstalledIsOffUnlessInstalledDirectly(t *testing.T) {
	home, project, _ := scratch(t)
	installed(t, home, false)
	own.Write(own.Record{Version: "0.2.0", Plugin: true})
	if !strings.Contains(Read(project).Off(), "uninstalled") {
		t.Error("with the plugin uninstalled, the settings side should stand down")
	}
	own.Write(own.Record{Version: "0.2.0", Plugin: true, Direct: true})
	if why := Read(project).Off(); why != "" {
		t.Errorf("installed directly, it should go on: %q", why)
	}
}

func TestLocksAreRead(t *testing.T) {
	_, project, managed := scratch(t)
	write(t, managed, map[string]any{"allowManagedHooksOnly": true, "strictPluginOnlyCustomization": map[string]any{"skills": true},
		"skillOverrides": map[string]any{"pipefall": "hidden"}})
	r := Read(project)
	if len(r.HooksLocked) != 1 || len(r.SkillsLocked) != 1 || len(r.SkillHidden) != 1 {
		t.Errorf("hooks %v, skills %v, hidden %v", r.HooksLocked, r.SkillsLocked, r.SkillHidden)
	}
	if !r.ManagedHooks || r.PluginsOnly || r.AllHooksOff {
		t.Errorf("allowManagedHooksOnly, and strictPluginOnlyCustomization for skills alone: %+v", r)
	}
	write(t, managed, map[string]any{"strictPluginOnlyCustomization": true, "enabledPlugins": map[string]any{"pipefall@pipefall": true}})
	if r := Read(project); len(r.HooksLocked) != 1 || len(r.SkillsLocked) != 1 || !r.EnabledByOrg || !r.PluginsOnly || r.ManagedHooks {
		t.Errorf("strictPluginOnlyCustomization true locks both: %+v", r)
	}
	// disableAllHooks counts from any settings file, the person's own too.
	write(t, managed, map[string]any{})
	write(t, filepath.Join(project, ".claude", "settings.local.json"), map[string]any{"disableAllHooks": true})
	if r := Read(project); !r.AllHooksOff || r.AllHooksOffByOrg || r.ManagedHooks || r.PluginsOnly {
		t.Errorf("disableAllHooks in local settings: %+v", r)
	}
	// In managed settings, it stops the organisation's own hooks too.
	write(t, managed, map[string]any{"disableAllHooks": true})
	if r := Read(project); !r.AllHooksOff || !r.AllHooksOffByOrg {
		t.Errorf("disableAllHooks in managed settings: %+v", r)
	}
}

// TestTheOrganisationsEntriesAreRead: pipefall's entries in managed settings
// (those that run handover or restore), and the agent starts they fire for;
// the same in the person's own settings count for nothing here.
func TestTheOrganisationsEntriesAreRead(t *testing.T) {
	_, project, managed := scratch(t)
	entry := func(args ...string) map[string]any {
		return map[string]any{"type": "command", "command": "pipefall", "args": args}
	}
	hooks := map[string]any{
		"SubagentStart": []any{map[string]any{"matcher": "^(builder)$",
			"hooks": []any{entry("handover", "--part", "1", "--parts", "2"), entry("handover", "--part", "2", "--parts", "2")}}},
		"SessionStart": []any{map[string]any{"matcher": "compact", "hooks": []any{entry("restore", "--part", "1", "--parts", "1")}},
			map[string]any{"matcher": "startup", "hooks": []any{entry("upkeep"), map[string]any{"type": "command", "command": "notify"}}}},
		"PreCompact": []any{map[string]any{"hooks": []any{entry("restore", "prepare")}}},
	}
	write(t, filepath.Join(project, ".claude", "settings.json"), map[string]any{"hooks": hooks})
	if r := Read(project); r.ManagedEntries != 0 {
		t.Errorf("the project's own entries were taken for the organisation's: %+v", r)
	}
	write(t, managed, map[string]any{"hooks": hooks})
	if r := Read(project); r.ManagedEntries != 4 || r.ManagedMatcher != "^(builder)$" {
		t.Errorf("the organisation's entries: %d, matcher %q", r.ManagedEntries, r.ManagedMatcher)
	}
}

// TestOneBinaryClaimsAnEvent: the parts of two registrations race for one
// event, and every part of one of them wins.
func TestOneBinaryClaimsAnEvent(t *testing.T) {
	scratch(t)
	plugin, ownCopy := "/plugin/dist/pipefall", own.Binary("0.2.0")
	for round := 0; round < 5; round++ {
		key := "agent-a" + string(rune('0'+round))
		var wg sync.WaitGroup
		results := map[string][]bool{}
		var mu sync.Mutex
		for i := 0; i < 40; i++ {
			for _, self := range []string{plugin, ownCopy} {
				wg.Add(1)
				go func() {
					defer wg.Done()
					mine, err := claimAs(key, time.Hour, self)
					if err != nil {
						t.Error(err)
					}
					mu.Lock()
					results[self] = append(results[self], mine)
					mu.Unlock()
				}()
			}
		}
		wg.Wait()
		count := func(self string) (n int) {
			for _, mine := range results[self] {
				if mine {
					n++
				}
			}
			return
		}
		if a, b := count(plugin), count(ownCopy); !(a == 40 && b == 0 || a == 0 && b == 40) {
			t.Errorf("round %d: the plugin's parts won %d, the own copy's %d; one of them should win all 40", round, a, b)
		}
	}
}

func TestAClaimEndsWithItsWindow(t *testing.T) {
	scratch(t)
	// Wide enough that a busy machine's claims fall well within it.
	const window = 2 * time.Second
	if mine, _ := claimAs("restore-s", window, "/a"); !mine {
		t.Fatal("the first claim should win")
	}
	if mine, _ := claimAs("restore-s", window, "/b"); mine {
		t.Error("another binary within the window should lose")
	}
	time.Sleep(window + 200*time.Millisecond)
	if mine, _ := claimAs("restore-s", window, "/b"); !mine {
		t.Error("after the window, the next event's first claim should win")
	}
}

// TestAClaimInForceAnswersWhileItsLockIsHeld: an event's parts don't queue
// for the claim's lock. With the lock held, as the first of 80 parts holds it,
// a part reads the claim in force at once. They once waited for the lock one
// after another, and on a busy machine parts gave up after its 10 seconds and
// left holes in the handover.
func TestAClaimInForceAnswersWhileItsLockIsHeld(t *testing.T) {
	scratch(t)
	if mine, err := claimAs("agent-x", time.Hour, "/a"); !mine || err != nil {
		t.Fatalf("the first claim: %v %v", mine, err)
	}
	if err := os.WriteFile(filepath.Join(claimsDir(), "agent-x.lock"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	mineA, errA := claimAs("agent-x", time.Hour, "/a")
	mineB, errB := claimAs("agent-x", time.Hour, "/b")
	if !mineA || errA != nil || mineB || errB != nil {
		t.Errorf("with the lock held: /a %v %v, /b %v %v; want true for /a and false for /b", mineA, errA, mineB, errB)
	}
	if took := time.Since(began); took > time.Second {
		t.Errorf("the claim in force took %s to read: it waited for the lock", took)
	}
}

// TestAClaimMadeWhileWaitingIsSeen: a part waiting for the lock sees the claim
// the lock's holder puts in place, without waiting for the lock to go.
func TestAClaimMadeWhileWaitingIsSeen(t *testing.T) {
	scratch(t)
	os.MkdirAll(claimsDir(), 0o755)
	lock := filepath.Join(claimsDir(), "agent-y.lock")
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		data, _ := json.Marshal(claim{Binary: "/a", Time: time.Now()})
		os.WriteFile(filepath.Join(claimsDir(), "agent-y.writing"), data, 0o644)
		os.Rename(filepath.Join(claimsDir(), "agent-y.writing"), filepath.Join(claimsDir(), "agent-y"))
	}()
	began := time.Now()
	if mine, err := claimAs("agent-y", time.Hour, "/b"); mine || err != nil {
		t.Errorf("claimAs: %v %v; want false: /a claimed it", mine, err)
	}
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("seeing the claim took %s: it waited for the lock", took)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Error("the lock went: the claim was seen only once it had")
	}
}

// TestServerManagedSettingsAreManaged: the organisation's settings cached
// from the claude.ai console count as managed settings.
func TestServerManagedSettingsAreManaged(t *testing.T) {
	home, project, _ := scratch(t)
	remote := filepath.Join(home, "remote-settings.json")
	write(t, remote, map[string]any{"enabledPlugins": map[string]any{"pipefall@pipefall": false}})
	if why := Read(project).Off(); !strings.Contains(why, "by name") {
		t.Errorf("blocked by name in server-managed settings: Off() = %q", why)
	}
	write(t, remote, map[string]any{"disableBypassPermissionsMode": "disable",
		"strictKnownMarketplaces": []any{map[string]any{"source": "github", "repo": "acme/plugins"}}})
	if r := Read(project); r.Off() != "" || !r.Marketplaces {
		t.Errorf("a marketplace list there stops nothing, and is said: %q %v", r.Off(), r.Marketplaces)
	}
	write(t, remote, map[string]any{"strictPluginOnlyCustomization": true})
	if r := Read(project); len(r.HooksLocked) != 1 || len(r.SkillsLocked) != 1 || !strings.Contains(r.HooksLocked[0], "server-managed") {
		t.Errorf("the locks there: hooks %v, skills %v", r.HooksLocked, r.SkillsLocked)
	}
}

// TestAPluginInstalledForOneProject: where pipefall's only install record
// is for one project, the settings side works there and nowhere else, unless
// pipefall was installed directly too.
func TestAPluginInstalledForOneProject(t *testing.T) {
	home, project, _ := scratch(t)
	other := filepath.Join(filepath.Dir(project), "other")
	for _, scope := range []string{"project", "local"} {
		write(t, filepath.Join(home, "plugins", "installed_plugins.json"), map[string]any{"version": 2, "plugins": map[string]any{
			"pipefall@pipefall": []any{map[string]any{"scope": scope, "projectPath": filepath.ToSlash(project), "version": "0.2.0"}}}})
		own.Write(own.Record{Version: "0.2.0", Plugin: true})
		if why := Read(project).Off(); why != "" {
			t.Errorf("%s scope, in its project: Off() = %q", scope, why)
		}
		for _, elsewhere := range []string{other, ""} {
			if why := Read(elsewhere).Off(); !strings.Contains(why, "installed only for") {
				t.Errorf("%s scope, in %q: Off() = %q", scope, elsewhere, why)
			}
		}
		own.Write(own.Record{Version: "0.2.0", Plugin: true, Direct: true})
		if why := Read(other).Off(); why != "" {
			t.Errorf("%s scope, installed directly too: Off() = %q", scope, why)
		}
	}
	write(t, filepath.Join(home, "plugins", "installed_plugins.json"), map[string]any{"version": 2, "plugins": map[string]any{
		"pipefall@pipefall": []any{map[string]any{"scope": "project", "projectPath": project, "version": "0.2.0"},
			map[string]any{"scope": "user", "version": "0.2.0"}}}})
	own.Write(own.Record{Version: "0.2.0", Plugin: true})
	if why := Read(other).Off(); why != "" {
		t.Errorf("a user-scope record beside it reaches every project: Off() = %q", why)
	}
}
