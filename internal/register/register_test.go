package register

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/hooks"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/missing"
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/release"
	"github.com/elijahmontenegro/pipefall/internal/settings"
	"github.com/elijahmontenegro/pipefall/internal/standing"
	"github.com/elijahmontenegro/pipefall/internal/userpath"
)

// memory is a user Path in memory: no test reaches the real one.
type memory struct {
	value string
	kind  uint32
	ok    bool
	sets  int
}

func (m *memory) Get() (string, uint32, bool, error) { return m.value, m.kind, m.ok, nil }
func (m *memory) Set(v string, k uint32) error {
	m.value, m.kind, m.ok = v, k, true
	m.sets++
	return nil
}
func (m *memory) Delete() error { m.value, m.kind, m.ok = "", 0, false; return nil }

// TestMain puts a Path in memory and a Claude home of the tests' own in place
// before any test runs, whatever a test forgets or leaves running.
func TestMain(m *testing.M) {
	UserPath, userpath.Broadcast = &memory{}, func() {}
	home, err := os.MkdirTemp("", "pipefall-register-")
	if err != nil {
		panic(err)
	}
	os.Setenv("CLAUDE_CONFIG_DIR", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

// The person's own settings and another skill of theirs, which pipefall
// must leave as they are.
const theirSettings = "{\n  \"theme\": \"dark\",\n  \"hooks\": {\n    \"Stop\": [{\"hooks\": [{\"type\": \"command\", \"command\": \"notify\"}]}]\n  }\n}\n"

type world struct {
	home, project, managed string
	plugin                 string  // the plugin's binary
	path                   *memory // the user's Path
	link                   string  // where a direct install's link goes
	temp                   string  // where Windows keeps temporary files
}

// thePath is the person's own Path in every test.
const thePath = `C:\Windows;C:\tools`

// setup is a scratch Claude home holding the person's settings and skill,
// with the plugin installed, and a plugin binary of version.
func setup(t *testing.T) *world {
	t.Helper()
	base := t.TempDir()
	w := &world{home: filepath.Join(base, "claude"), project: filepath.Join(base, "project"),
		managed: filepath.Join(base, "managed.json"), plugin: filepath.Join(base, "plugin", "dist", "pipefall.exe"),
		path: &memory{value: thePath, kind: userpath.ExpandString, ok: true},
		link: filepath.Join(base, "home", ".local", "bin", "pipefall"), temp: filepath.Join(base, "temp")}
	t.Setenv("CLAUDE_CONFIG_DIR", w.home)
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	t.Setenv("TMP", w.temp) // an uninstall there moves the program that runs into it
	os.MkdirAll(w.temp, 0o755)
	standing.ManagedFiles = func() []string { return []string{w.managed} }
	selfWas, versionWas, pathWas, linkedWas, linkWas := own.Self, release.Version, UserPath, Linked, LinkPath
	UserPath, Linked, LinkPath = w.path, false, func() (string, error) { return w.link, nil }
	t.Cleanup(func() {
		standing.ManagedFiles, own.Self, release.Version = func() []string { return nil }, selfWas, versionWas
		UserPath, Linked, LinkPath = pathWas, linkedWas, linkWas
	})
	os.MkdirAll(filepath.Join(w.home, "skills", "theirs"), 0o755)
	os.WriteFile(filepath.Join(w.home, "skills", "theirs", "SKILL.md"), []byte("their skill"), 0o644)
	os.WriteFile(filepath.Join(w.home, "settings.json"), []byte(theirSettings), 0o644)
	os.MkdirAll(filepath.Join(w.project, ".claude"), 0o755)
	os.MkdirAll(filepath.Dir(w.plugin), 0o755)
	w.pluginInstalled(t, true)
	return w
}

func (w *world) pluginInstalled(t *testing.T, yes bool) {
	plugins := map[string]any{}
	if yes {
		plugins["pipefall@pipefall"] = []any{map[string]any{"scope": "user", "version": "0.2.0"}}
	}
	data, _ := json.Marshal(map[string]any{"version": 2, "plugins": plugins})
	os.MkdirAll(filepath.Join(w.home, "plugins"), 0o755)
	os.WriteFile(filepath.Join(w.home, "plugins", "installed_plugins.json"), data, 0o644)
}

// binary writes a stand-in binary of a version.
func binary(t *testing.T, dir, version string) string {
	path := filepath.Join(dir, "pipefall-"+version)
	os.MkdirAll(dir, 0o755)
	os.WriteFile(path, []byte("a pipefall binary, version "+version), 0o755)
	return path
}

// installedAs checks that the own copy is version, wholly in place.
func installedAs(t *testing.T, version string) {
	t.Helper()
	rec, ok := own.Read()
	if !ok || rec.Version != version || !own.Same(rec.Binary, own.Binary(version)) {
		t.Fatalf("the record is %+v, want version %s", rec, version)
	}
	if data, err := os.ReadFile(own.Binary(version)); err != nil || !strings.HasSuffix(string(data), version) {
		t.Errorf("the binary of %s: %q %v", version, data, err)
	}
	data, _ := os.ReadFile(own.Settings())
	events := hooks.For(own.Command(own.Binary(version)), KnownCharges(""))
	if err := settings.Check(data, &events, own.Mine); err != nil {
		t.Errorf("the settings entries: %v", err)
	}
	if !strings.Contains(string(data), `"theme": "dark"`) || !strings.Contains(string(data), `"notify"`) {
		t.Error("the person's settings changed")
	}
	skill, err := os.ReadFile(filepath.Join(own.Skills(), "SKILL.md"))
	if err != nil || strings.Contains(string(skill), "${PIPEFALL") || !strings.Contains(string(skill), filepath.ToSlash(own.Stable())) ||
		!strings.Contains(string(skill), "name: pipefall") {
		t.Errorf("the skill: %v", err)
	}
	for _, f := range []string{"templates/charge.md", "docs/case-study.md"} {
		if _, err := os.Stat(filepath.Join(own.Skills(), filepath.FromSlash(f))); err != nil {
			t.Errorf("the skill's %s: %v", f, err)
		}
		if _, err := os.Stat(filepath.Join(own.SkillText(), filepath.FromSlash(f))); err != nil {
			t.Errorf("pipefall's own copy of the skill's %s: %v", f, err)
		}
	}
}

// TestADirectInstallIntoACleanFolder: Claude's home doesn't exist; after
// install and uninstall it doesn't again, and the user's Path is as it was.
func TestADirectInstallIntoACleanFolder(t *testing.T) {
	w := setup(t)
	os.RemoveAll(w.home)
	res, err := Install(binary(t, t.TempDir(), "0.2.0"), "0.2.0", Directly, false)
	if err != nil || !res.Copied || !res.Settings || res.SkillsError != nil {
		t.Fatalf("%+v %v", res, err)
	}
	data, _ := os.ReadFile(own.Settings())
	events := hooks.For(own.Command(own.Binary("0.2.0")), nil)
	if err := settings.Check(data, &events, own.Mine); err != nil {
		t.Fatal(err)
	}
	rec, _ := own.Read()
	if !rec.Direct || rec.Plugin {
		t.Errorf("the record should say installed directly: %+v", rec)
	}
	if _, err := os.Stat(own.Stable()); err != nil {
		t.Error("the copy to run by hand is missing")
	}
	if !userpath.On(w.path.value, own.Dir()) || rec.Made.Path == nil || !strings.Contains(res.Path, "on your Path now") {
		t.Errorf("pipefall's folder should be on the Path, and noted: %q %+v %q", w.path.value, rec.Made.Path, res.Path)
	}
	if !rec.Made.Settings.File || !own.Same(rec.Made.Folders[0], w.home) {
		t.Errorf("the record should say pipefall made the settings file and Claude's home: %+v", rec.Made)
	}
	if err := Uninstall(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(w.home); !os.IsNotExist(err) {
		left, _ := filepath.Glob(filepath.Join(w.home, "*"))
		t.Errorf("the folder pipefall made is still there, holding %v", left)
	}
	if w.path.value != thePath {
		t.Errorf("the Path is %q, not as it was", w.path.value)
	}
}

// TestWhatThePersonHadStaysEvenEmpty: an empty event list and an empty
// skills folder the person had are there after an uninstall.
func TestWhatThePersonHadStaysEvenEmpty(t *testing.T) {
	w := setup(t)
	original := "{\n  \"hooks\": {\n    \"PreCompact\": []\n  }\n}\n"
	os.WriteFile(own.Settings(), []byte(original), 0o644)
	os.RemoveAll(filepath.Join(w.home, "skills", "theirs"))
	if _, err := Install(binary(t, t.TempDir(), "0.2.0"), "0.2.0", ByPlugin, false); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(own.Settings()); string(data) != original {
		t.Errorf("the settings aren't as they were:\n%s", data)
	}
	if entries, err := os.ReadDir(filepath.Join(w.home, "skills")); err != nil || len(entries) != 0 {
		t.Errorf("the person's empty skills folder: %v %v", entries, err)
	}
}

// TestADirectInstallLinksOnMacAndLinux: a link in ~/.local/bin, its folder
// made, and the person told when it isn't on PATH; uninstall takes the link
// and the folder it made, and leaves the one the person had.
func TestADirectInstallLinksOnMacAndLinux(t *testing.T) {
	w := setup(t)
	Linked = true
	os.MkdirAll(filepath.Dir(filepath.Dir(w.link)), 0o755) // ~/.local is the person's
	t.Setenv("PATH", t.TempDir())
	res, err := Install(binary(t, t.TempDir(), "0.2.0"), "0.2.0", Directly, false)
	if err != nil {
		if _, err := os.Readlink(w.link); err != nil && strings.Contains(res.Path, "left as it is") {
			t.Skipf("symbolic links can't be made here: %s", res.Path)
		}
		t.Fatal(err)
	}
	if dest, err := os.Readlink(w.link); err != nil || !own.Same(dest, own.Stable()) {
		t.Fatalf("the link: %q %v (%s)", dest, err, res.Path)
	}
	if !strings.Contains(res.Path, "isn't on your PATH") {
		t.Errorf("the person should be told the link's folder isn't on PATH: %q", res.Path)
	}
	if w.path.sets != 0 {
		t.Error("with a link, the Path changed")
	}
	if err := Uninstall(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Dir(w.link)); !os.IsNotExist(err) {
		t.Errorf("the link's folder pipefall made is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(filepath.Dir(w.link))); err != nil {
		t.Error("the person's ~/.local went")
	}
}

// TestThePluginNeverTouchesThePath: neither the plugin's first run nor its
// refresh changes the Path or links anything.
func TestThePluginNeverTouchesThePath(t *testing.T) {
	for _, linked := range []bool{false, true} {
		w := setup(t)
		Linked = linked
		plugin := binary(t, filepath.Dir(w.plugin), "0.2.0")
		own.Self, release.Version = func() string { return plugin }, "0.2.0"
		upkeep(t, "s1")
		if w.path.sets != 0 || w.path.value != thePath {
			t.Errorf("the plugin changed the Path: %q", w.path.value)
		}
		if _, err := os.Lstat(w.link); !os.IsNotExist(err) {
			t.Error("the plugin made a link")
		}
		if rec, _ := own.Read(); rec.Made.Path != nil || rec.Made.Link != "" {
			t.Errorf("the record notes a Path change: %+v", rec.Made)
		}
	}
}

func TestTheFirstRunRefreshesAnOlderCopyAndNeverDowngrades(t *testing.T) {
	w := setup(t)
	if _, err := Install(binary(t, t.TempDir(), "0.1.9"), "0.1.9", ByPlugin, false); err != nil {
		t.Fatal(err)
	}
	installedAs(t, "0.1.9")
	if _, err := Install(binary(t, t.TempDir(), "0.2.0"), "0.2.0", ByPlugin, false); err != nil {
		t.Fatal(err)
	}
	installedAs(t, "0.2.0")
	if _, err := os.Stat(own.Binary("0.1.9")); err != nil {
		t.Error("the version before stays, to switch back to")
	}
	res, err := Install(binary(t, t.TempDir(), "0.1.0"), "0.1.0", Directly, false)
	if err != nil || res.Kept == "" {
		t.Errorf("an older binary should be kept out: %+v %v", res, err)
	}
	installedAs(t, "0.2.0")
	if rec, _ := own.Read(); !rec.Direct || !rec.Plugin {
		t.Errorf("both ways of installing should be recorded: %+v", rec)
	}
	_ = w
}

// TestUninstallTakesOutExactlyWhatWentIn: run by the installed program, as a person
// runs it; Windows can't delete a program that runs, so there it goes to the
// temporary folder.
func TestUninstallTakesOutExactlyWhatWentIn(t *testing.T) {
	w := setup(t)
	if _, err := Install(binary(t, t.TempDir(), "0.2.0"), "0.2.0", Directly, false); err != nil {
		t.Fatal(err)
	}
	own.Self = func() string { return own.Binary("0.2.0") }
	if err := Uninstall(); err != nil {
		t.Fatal(err)
	}
	if moved, _ := filepath.Glob(filepath.Join(w.temp, "pipefall-removed-*.exe")); len(moved) != 1 && runtime.GOOS == "windows" {
		t.Errorf("the program that ran is not in the temporary folder: %v", moved)
	}
	if data, _ := os.ReadFile(filepath.Join(w.home, "settings.json")); string(data) != theirSettings {
		t.Errorf("the person's settings aren't as they were:\n%s", data)
	}
	if _, err := os.Stat(own.Dir()); !os.IsNotExist(err) {
		t.Errorf("pipefall's folder is still there: %v", err)
	}
	if _, err := os.Stat(own.Skills()); !os.IsNotExist(err) {
		t.Errorf("the skill is still there: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(w.home, "skills", "theirs", "SKILL.md")); string(data) != "their skill" {
		t.Error("the person's own skill changed")
	}
	if backups, _ := filepath.Glob(filepath.Join(w.home, "backups", "pipefall.settings.json.*")); len(backups) != 1 {
		t.Errorf("the settings before the uninstall should be kept once: %v", backups)
	}
}

func upkeep(t *testing.T, session string) string {
	t.Helper()
	var out bytes.Buffer
	event := `{"hook_event_name":"SessionStart","source":"startup","session_id":"` + session + `","cwd":""}`
	if code := Upkeep(strings.NewReader(event), &out); code != 0 {
		t.Fatalf("upkeep exited %d", code)
	}
	return out.String()
}

func TestThePluginsFirstRunInstallsTheOwnCopy(t *testing.T) {
	w := setup(t)
	plugin := binary(t, filepath.Dir(w.plugin), "0.2.0")
	own.Self, release.Version = func() string { return plugin }, "0.2.0"
	if out := upkeep(t, "s1"); out != "" {
		t.Errorf("upkeep said %q", out)
	}
	installedAs(t, "0.2.0")
	if rec, _ := own.Read(); !rec.Plugin || rec.Direct {
		t.Errorf("the record should say the plugin installed it: %+v", rec)
	}
}

func TestTheOwnCopysUpkeep(t *testing.T) {
	w := setup(t)
	if _, err := Install(binary(t, t.TempDir(), "0.2.0"), "0.2.0", ByPlugin, false); err != nil {
		t.Fatal(err)
	}
	own.Self, release.Version = func() string { return own.Binary("0.2.0") }, "0.2.0"

	// A missing skill goes back.
	os.Remove(filepath.Join(own.Skills(), "SKILL.md"))
	upkeep(t, "s1")
	if _, err := os.Stat(filepath.Join(own.Skills(), "SKILL.md")); err != nil {
		t.Error("the skill wasn't put back")
	}

	// Turned off for the project: it stands down, and puts nothing back.
	t.Setenv("CLAUDE_PROJECT_DIR", w.project)
	os.WriteFile(filepath.Join(w.project, ".claude", "settings.local.json"), []byte(`{"enabledPlugins": {"pipefall@pipefall": false}}`), 0o644)
	os.Remove(filepath.Join(own.Skills(), "SKILL.md"))
	upkeep(t, "s2")
	if _, err := os.Stat(filepath.Join(own.Skills(), "SKILL.md")); err == nil {
		t.Error("turned off, it put the skill back")
	}
	os.Remove(filepath.Join(w.project, ".claude", "settings.local.json"))

	// The plugin uninstalled, and pipefall not installed directly: it goes.
	w.pluginInstalled(t, false)
	upkeep(t, "s3")
	if _, err := os.Stat(own.Dir()); !os.IsNotExist(err) {
		t.Error("with the plugin uninstalled, pipefall's folder should go")
	}
	if data, _ := os.ReadFile(filepath.Join(w.home, "settings.json")); string(data) != theirSettings {
		t.Error("the person's settings aren't as they were")
	}
}

// TestTheNextStartTellsOfAPartMissing: a handover whose part 2 printed
// nothing went in without it, as Claude Code recorded; the next session's
// upkeep tells the person in one line, as a message to them and not to the
// model, once.
func TestTheNextStartTellsOfAPartMissing(t *testing.T) {
	w := setup(t)
	if _, err := Install(binary(t, t.TempDir(), "0.2.0"), "0.2.0", ByPlugin, false); err != nil {
		t.Fatal(err)
	}
	own.Self, release.Version = func() string { return own.Binary("0.2.0") }, "0.2.0"
	folder := filepath.Join(w.home, "projects", "a-project")
	transcript := filepath.Join(t.TempDir(), "a-transcript.md")
	text := strings.Repeat("a", parts.Cap-1) + "\n" + strings.Repeat("b", parts.Cap-1) + "\n" + strings.Repeat("c", 10)
	os.WriteFile(transcript, []byte(text), 0o644)
	pieces := parts.Cut(text)
	if err := missing.Note(missing.Noted{Kind: logs.HandoverKind, Name: "new", Key: "new", Folder: folder, Transcript: transcript}); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(folder, "s1", "subagents", "agent-new.jsonl")
	os.MkdirAll(filepath.Dir(log), 0o755)
	records := fixture.Hooked("SubagentStart", "builder",
		[]string{fixture.HandoverCommand(1, 40), fixture.HandoverCommand(3, 40)}, []string{pieces[0], pieces[2]})
	fixture.WriteLog(t, log, records...)

	out := upkeep(t, "s9")
	var said map[string]any
	if err := json.Unmarshal([]byte(out), &said); err != nil {
		t.Fatalf("upkeep printed %q: %v", out, err)
	}
	if message := fmt.Sprint(said["systemMessage"]); !strings.HasPrefix(message, "pipefall: a transcript didn't go in as it should. When agent new (builder) started at ") ||
		!strings.HasSuffix(message, ", part 2 of its transcript didn't go in (the whole transcript is at "+transcript+").") || said["hookSpecificOutput"] != nil {
		t.Errorf("upkeep said %q", out)
	}
	if again := upkeep(t, "s10"); again != "" {
		t.Errorf("told twice: %q", again)
	}
}

// TestAnOlderPluginLeavesTheChecksToTheInstalledVersion: at a session's start Claude Code
// runs the plugin's program and the installed one, in any order. The plugin's can be from
// months ago. It tells nothing of what a newer version put in, and doesn't keep that one
// from telling it, whatever it says of its own.
func TestAnOlderPluginLeavesTheChecksToTheInstalledVersion(t *testing.T) {
	w := setup(t)
	if _, err := Install(binary(t, t.TempDir(), "0.8.0"), "0.8.0", ByPlugin, false); err != nil {
		t.Fatal(err)
	}
	asInstalled("0.8.0")
	folder := filepath.Join(w.home, "projects", "a-project")
	transcript := filepath.Join(t.TempDir(), "a-transcript.md")
	text := strings.Repeat("a", parts.Cap-1) + "\n" + strings.Repeat("b", parts.Cap-1)
	os.WriteFile(transcript, []byte(text), 0o644)
	if err := missing.Note(missing.Noted{Kind: logs.HandoverKind, Name: "new", Key: "new", Folder: folder, Transcript: transcript}); err != nil {
		t.Fatal(err)
	}
	fixture.WriteLog(t, filepath.Join(folder, "s1", "subagents", "agent-new.jsonl"),
		fixture.Hooked("SubagentStart", "builder", []string{fixture.HandoverCommand(1, 40)}, parts.Cut(text)[:1])...)

	plugin := binary(t, filepath.Dir(w.plugin), "0.7.1")
	own.Self, release.Version = func() string { return plugin }, "0.7.1"
	if out := upkeep(t, "s9"); out != "" {
		t.Errorf("the older plugin's program said %q", out)
	}
	// One that has something else to say, or up to 0.7.0 any note to check, has claimed that.
	if mine, err := standing.Claim("upkeep-s9", time.Minute); !mine || err != nil {
		t.Fatalf("the claim: %v, %v", mine, err)
	}
	asInstalled("0.8.0")
	if out := upkeep(t, "s9"); !strings.Contains(out, "part 2 of its transcript didn't go in") {
		t.Errorf("the installed program said %q", out)
	}
}

// beside runs the installed version's upkeep, as Claude Code does at a session's start,
// and gives what waits for its end. The test doesn't end before it.
func beside(t *testing.T) (wait func()) {
	done := make(chan struct{})
	t.Cleanup(func() { <-done })
	go func() {
		defer close(done)
		Upkeep(strings.NewReader(`{"hook_event_name": "SessionStart", "session_id": "s"}`), io.Discard)
	}()
	return func() { <-done }
}

// TestAnUpkeepBesideAnInstallLeavesItsProgram: an install puts a version's program in
// its place, and then writes the record. The upkeep of the version before, which
// Claude Code starts at the same moment as the plugin's, read the record before the
// second step and removed what the first had put there, so that every entry ran a
// program that wasn't there: each time the plugin brought a new version.
func TestAnUpkeepBesideAnInstallLeavesItsProgram(t *testing.T) {
	setup(t)
	if _, err := Install(binary(t, t.TempDir(), "0.7.0"), "0.7.0", ByPlugin, false); err != nil {
		t.Fatal(err)
	}
	asInstalled("0.7.0")
	unlock, err := standing.Lock(installLock())
	if err != nil {
		t.Fatal(err)
	}
	os.Rename(binary(t, filepath.Dir(own.Binary("0.8.0")), "0.8.0"), own.Binary("0.8.0"))
	ended := beside(t)
	time.Sleep(200 * time.Millisecond)
	rec, _ := own.Read()
	rec.Previous, rec.Version, rec.Binary = "0.7.0", "0.8.0", own.Binary("0.8.0")
	own.Write(rec)
	unlock()
	ended()
	for _, v := range []string{"0.7.0", "0.8.0"} {
		if _, err := os.Stat(own.Binary(v)); err != nil {
			t.Errorf("the program of %s is gone", v)
		}
	}
}

// TestWithNoRecordToGoByNoProgramGoes: a record that can't be read, as Windows refuses
// it for a moment while another session's start writes it, was taken for none, and the
// upkeep of the version before then removed the one on trial.
func TestWithNoRecordToGoByNoProgramGoes(t *testing.T) {
	setup(t)
	defer func(was time.Duration) { own.Patience = was }(own.Patience)
	own.Patience = 50 * time.Millisecond
	if _, err := Install(binary(t, t.TempDir(), "0.7.0"), "0.7.0", ByPlugin, false); err != nil {
		t.Fatal(err)
	}
	if err := Switch(binary(t, t.TempDir(), "0.8.0"), "0.8.0", "0.7.0", "", ""); err != nil {
		t.Fatal(err)
	}
	if rec, _ := own.Read(); rec.OnTrial == nil || rec.Previous != "0.7.0" {
		t.Fatalf("0.8.0 should be on trial, watched by 0.7.0: %+v", rec)
	}
	asInstalled("0.7.0")
	record := filepath.Join(own.Dir(), "install.json")
	os.Rename(record, record+".aside")
	os.Mkdir(record, 0o755) // there, and no one can read it
	beside(t)()
	os.Remove(record)
	os.Rename(record+".aside", record)
	for _, v := range []string{"0.7.0", "0.8.0"} {
		if _, err := os.Stat(own.Binary(v)); err != nil {
			t.Errorf("the program of %s is gone", v)
		}
	}
	// With the record read again, what is no longer needed goes.
	os.MkdirAll(filepath.Dir(own.Binary("0.6.5")), 0o755)
	beside(t)()
	if _, err := os.Stat(filepath.Dir(own.Binary("0.6.5"))); !os.IsNotExist(err) {
		t.Error("a version no longer needed stays")
	}
}

func TestInstalledDirectlyItStaysWhenThePluginGoes(t *testing.T) {
	w := setup(t)
	Install(binary(t, t.TempDir(), "0.2.0"), "0.2.0", ByPlugin, false)
	Install(binary(t, t.TempDir(), "0.2.0"), "0.2.0", Directly, false)
	own.Self, release.Version = func() string { return own.Binary("0.2.0") }, "0.2.0"
	w.pluginInstalled(t, false)
	upkeep(t, "s1")
	installedAs(t, "0.2.0")
}

func TestALockedSkillIsSaidOnceWithWhereItsTextIs(t *testing.T) {
	w := setup(t)
	os.WriteFile(w.managed, []byte(`{"strictPluginOnlyCustomization": {"skills": true}}`), 0o644)
	plugin := binary(t, filepath.Dir(w.plugin), "0.2.0")
	own.Self, release.Version = func() string { return plugin }, "0.2.0"
	first := upkeep(t, "s1")
	own.Self = func() string { return own.Binary("0.2.0") }
	second := upkeep(t, "s1")
	said := first + second
	if strings.Count(said, "additionalContext") != 1 || !strings.Contains(said, "strictPluginOnlyCustomization") ||
		!strings.Contains(said, "isn't available here") {
		t.Errorf("the two registrations said %q and %q; one line, once, was wanted", first, second)
	}
}

func TestVersions(t *testing.T) {
	for _, c := range []struct {
		a, b  string
		newer bool
	}{
		{"0.2.0", "0.1.9", true}, {"0.10.0", "0.9.9", true}, {"1.0.0", "1.0.0-rc.1", true},
		{"1.0.0-rc.2", "1.0.0-rc.1", true}, {"0.2.0", "dev", true}, {"dev", "0.0.1", false},
		{"0.2.0", "0.2.0", false}, {"v0.3.0", "0.2.0", true},
	} {
		if Newer(c.a, c.b) != c.newer {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, !c.newer)
		}
	}
}

// TestAPluginLoadedFromAFolderLeavesACopyThatStays: --plugin-dir has no
// install record, so the copy it installs stays until uninstalled by hand.
func TestAPluginLoadedFromAFolderLeavesACopyThatStays(t *testing.T) {
	w := setup(t)
	w.pluginInstalled(t, false)
	t.Setenv("CLAUDE_PLUGIN_DATA", filepath.Join(w.home, "plugins", "data", "pipefall-inline"))
	plugin := binary(t, filepath.Dir(w.plugin), "0.2.0")
	own.Self, release.Version = func() string { return plugin }, "0.2.0"
	upkeep(t, "s1")
	own.Self = func() string { return own.Binary("0.2.0") }
	upkeep(t, "s2")
	installedAs(t, "0.2.0")
	if rec, _ := own.Read(); !rec.Inline || rec.Plugin {
		t.Errorf("the record should say a plugin loaded from a folder installed it: %+v", rec)
	}
}

// TestInstalledForOneProjectTheOwnCopyStaysButActsOnlyThere: in another
// project its upkeep stands down, and removes nothing.
func TestInstalledForOneProjectTheOwnCopyStaysButActsOnlyThere(t *testing.T) {
	w := setup(t)
	if _, err := Install(binary(t, t.TempDir(), "0.2.0"), "0.2.0", ByPlugin, false); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]any{"version": 2, "plugins": map[string]any{
		"pipefall@pipefall": []any{map[string]any{"scope": "local", "projectPath": w.project, "version": "0.2.0"}}}})
	os.WriteFile(filepath.Join(w.home, "plugins", "installed_plugins.json"), data, 0o644)
	own.Self, release.Version = func() string { return own.Binary("0.2.0") }, "0.2.0"
	os.Remove(filepath.Join(own.Skills(), "SKILL.md"))
	t.Setenv("CLAUDE_PROJECT_DIR", filepath.Join(filepath.Dir(w.project), "another"))
	upkeep(t, "s1")
	if _, err := os.Stat(own.Dir()); err != nil {
		t.Fatal("installed for one project, pipefall went when a session started in another")
	}
	if _, err := os.Stat(filepath.Join(own.Skills(), "SKILL.md")); err == nil {
		t.Error("in another project, the own copy's upkeep put the skill back")
	}
	t.Setenv("CLAUDE_PROJECT_DIR", w.project)
	upkeep(t, "s2")
	installedAs(t, "0.2.0")
	var out bytes.Buffer
	Status(filepath.Join(filepath.Dir(w.project), "another"), &out)
	if !strings.Contains(out.String(), "installed only for") {
		t.Errorf("status in another project should say why nothing works there:\n%s", out.String())
	}
}

// TestTheVerdictFollowsWhichHooksRun: status's verdict says which entries
// Claude Code runs under each lock. The plugin's own entry only installs, so
// under a lock on the person's hooks only an organisation's managed entries
// do the work; disableAllHooks in managed settings stops even those.
func TestTheVerdictFollowsWhichHooksRun(t *testing.T) {
	// A scratch Claude folder: the verdict reads pipefall's install record,
	// and this machine's own is no input of the test.
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	for _, c := range []struct {
		name    string
		r       standing.Records
		entries bool
		want    string
	}{
		{"every hook off by the organisation, its entries too",
			standing.Records{AllHooksOff: true, AllHooksOffByOrg: true, ManagedEntries: 81, Installed: true, InstalledFor: true},
			true, "nothing: disableAllHooks in managed settings"},
		{"the person's hooks off, the organisation's entries there",
			standing.Records{AllHooksOff: true, ManagedEntries: 81, Installed: true}, true,
			"the organisation's entries in managed settings"},
		{"the person's hooks off, no entries of the organisation's",
			standing.Records{AllHooksOff: true, Installed: true}, true, "`pipefall hooks --managed` prints them"},
		{"managed hooks only, the plugin turned on by the organisation",
			standing.Records{ManagedHooks: true, EnabledByOrg: true, Installed: true, InstalledFor: true}, true,
			"the plugin's one entry only installs"},
		{"managed hooks only, the organisation's entries there",
			standing.Records{ManagedHooks: true, ManagedEntries: 81, Installed: true, InstalledFor: true}, true,
			"the organisation's entries in managed settings"},
		{"plugins only, the plugin installed",
			standing.Records{PluginsOnly: true, Installed: true, InstalledFor: true}, true,
			"An administrator can run pipefall from managed settings"},
		{"plugins only, the organisation's entries there",
			standing.Records{PluginsOnly: true, ManagedEntries: 81}, false, "the organisation's entries in managed settings"},
		{"no lock, the person's entries and the organisation's",
			standing.Records{ManagedEntries: 81, Installed: true, InstalledFor: true}, true, "the first to claim each event does it"},
		{"no lock, the person's entries",
			standing.Records{Installed: true, InstalledFor: true}, true, "the entries in your settings"},
		{"no lock, the plugin installed, its first start to come",
			standing.Records{Installed: true, InstalledFor: true}, false, "nothing yet: the plugin puts"},
		{"nothing installed", standing.Records{}, false, "nothing: pipefall isn't installed"},
	} {
		if got := verdict(c.r, c.entries); !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want it to say %q", c.name, got, c.want)
		}
	}
}
