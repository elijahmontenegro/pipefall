package settings

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/hooks"
)

const ownBin = "/home/someone/.claude/pipefall/bin/0.2.0/pipefall"

func mine(command string) bool {
	return strings.HasPrefix(command, "/home/someone/.claude/pipefall/bin/")
}

func want() *hooks.Events {
	e := hooks.For(ownBin, []string{"builder"})
	return &e
}

// userFile is a person's settings, with their own hooks, laid out their way.
const userFile = `{
    "model": "opus",
    "hooks": {
        "SessionStart": [
            {"matcher": "startup", "hooks": [{"type": "command", "command": "echo hello"}]}
        ],
        "Stop": [ { "hooks": [ { "type": "command", "command": "notify" } ] } ]
    },
    "theme": "dark"
}
`

// made is what pipefall created in each file, kept as install.json keeps it.
var made = map[string]Made{}

func update(t *testing.T, path string, w *hooks.Events) bool {
	t.Helper()
	changed, created, err := Update(path, w, mine, filepath.Join(filepath.Dir(path), "backups"), made[path])
	if err != nil {
		t.Fatal(err)
	}
	if w != nil {
		made[path] = made[path].Merge(created)
	} else if changed {
		delete(made, path)
	}
	return changed
}

func TestPutInAndTakenOutTheFileIsAsItWas(t *testing.T) {
	for name, original := range map[string]string{
		"indented":   userFile,
		"crlf":       strings.ReplaceAll(userFile, "\n", "\r\n"),
		"one line":   `{"model":"opus","hooks":{"Stop":[{"hooks":[{"type":"command","command":"notify"}]}]}}`,
		"no hooks":   "{\n  \"model\": \"opus\"\n}\n",
		"empty":      "{}",
		"tabs":       "{\n\t\"hooks\": {\n\t\t\"PreCompact\": [{\"hooks\": [{\"type\": \"command\", \"command\": \"x\"}]}]\n\t}\n}\n",
		"other keys": "{\"a\": 1, \"b\": [1, 2], \"c\": {\"d\": null}}\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			os.WriteFile(path, []byte(original), 0o644)
			if !update(t, path, want()) {
				t.Fatal("nothing was written")
			}
			written, _ := os.ReadFile(path)
			if err := Check(written, want(), mine); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(original, "\r\n") && strings.Count(string(written), "\n") != strings.Count(string(written), "\r\n") {
				t.Error("a CRLF file got bare LF lines")
			}
			if update(t, path, want()) {
				t.Error("writing the same entries again changed the file")
			}
			if !update(t, path, nil) {
				t.Fatal("taking them out wrote nothing")
			}
			if got, _ := os.ReadFile(path); string(got) != original {
				t.Errorf("after taking them out, the file differs from the original %s", differ(string(got), original))
			}
		})
	}
}

func TestOnlyPipefallsEntriesGo(t *testing.T) {
	// A group the person made that holds one of pipefall's entries beside
	// their own keeps their entry.
	mixed := `{"hooks": {"SubagentStart": [{"matcher": "*", "hooks": [
  {"type": "command", "command": "mine-too"},
  {"type": "command", "command": "` + ownBin + `", "args": ["handover"]},
  {"type": "command", "command": "after"}
]}]}}
`
	path := filepath.Join(t.TempDir(), "settings.json")
	os.WriteFile(path, []byte(mixed), 0o644)
	update(t, path, nil)
	got, _ := os.ReadFile(path)
	if strings.Contains(string(got), ownBin) || !strings.Contains(string(got), "mine-too") || !strings.Contains(string(got), `"after"`) {
		t.Errorf("only pipefall's entry should have gone:\n%s", got)
	}
	update(t, path, want())
	got, _ = os.ReadFile(path)
	if err := Check(got, want(), mine); err != nil {
		t.Error(err)
	}
	if !strings.Contains(string(got), "mine-too") {
		t.Error("the person's entry went")
	}
}

func TestAMissingFileIsMadeAndGoesAgain(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "claude", "settings.json")
	if changed, _, err := Update(path, nil, mine, t.TempDir(), Made{}); err != nil || changed {
		t.Errorf("taking nothing out of no file: %v %v", changed, err)
	}
	update(t, path, want())
	if m := made[path]; !m.File || !m.Hooks || len(m.Events) != len(want().Each()) {
		t.Errorf("pipefall made the file, its hooks and a list for each event, and says %+v", m)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Check(got, want(), mine); err != nil {
		t.Error(err)
	}
	update(t, path, nil)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the file pipefall made should go when nothing else is in it: %v", err)
	}
	if backups, _ := filepath.Glob(filepath.Join(dir, "claude", "backups", "*")); len(backups) != 0 {
		t.Errorf("a file of only pipefall's entries needs no backup: %v", backups)
	}

	// A file pipefall made that the person has since written in stays.
	update(t, path, want())
	data, _ := os.ReadFile(path)
	os.WriteFile(path, bytes.Replace(data, []byte("{"), []byte(`{"model": "opus",`), 1), 0o644)
	update(t, path, nil)
	if got, _ := os.ReadFile(path); string(got) != "{\"model\": \"opus\"\n}\n" {
		t.Errorf("the person's setting should stay alone in the file: %q", got)
	}
}

// TestWhatAPersonHadStaysEvenEmpty: a list or a hooks object the person had,
// empty, is as it was after pipefall's entries come and go.
func TestWhatAPersonHadStaysEvenEmpty(t *testing.T) {
	for name, original := range map[string]string{
		"empty list":         `{"hooks": {"PreCompact": []}}`,
		"empty list, lines":  "{\n  \"hooks\": {\n    \"SubagentStart\": [],\n    \"Stop\": []\n  }\n}\n",
		"empty hooks":        `{"hooks": {}}`,
		"empty hooks, lines": "{\n  \"model\": \"opus\",\n  \"hooks\": {}\n}\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			os.WriteFile(path, []byte(original), 0o644)
			update(t, path, want())
			if m := made[path]; m.File || m.Hooks {
				t.Errorf("pipefall didn't make the file or its hooks, but says %+v", m)
			}
			update(t, path, nil)
			if got, _ := os.ReadFile(path); string(got) != original {
				t.Errorf("after taking them out, the file differs from the original %s", differ(string(got), original))
			}
		})
	}
}

// TestALaterVersionKeepsWhatTheFirstMade: moving the entries to another
// binary creates nothing new, and the lists the first install made go at the
// end all the same; one the person has since used stays.
func TestALaterVersionKeepsWhatTheFirstMade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	os.WriteFile(path, []byte(userFile), 0o644)
	update(t, path, want())
	first := made[path]
	later := hooks.For("/home/someone/.claude/pipefall/bin/0.3.0/pipefall", []string{"builder"})
	if !update(t, path, &later) {
		t.Fatal("moving to another binary wrote nothing")
	}
	if m := made[path]; len(m.Events) != len(first.Events) || m.Hooks != first.Hooks {
		t.Errorf("the later version created %+v, after %+v", m, first)
	}
	got, _ := os.ReadFile(path)
	if err := Check(got, &later, mine); err != nil {
		t.Fatal(err)
	}
	// The person puts an entry of theirs in a list pipefall made.
	got = bytes.Replace(got, []byte(`"PreCompact": [`), []byte(`"PreCompact": [{"hooks": [{"type": "command", "command": "theirs"}]},`), 1)
	os.WriteFile(path, got, 0o644)
	update(t, path, nil)
	got, _ = os.ReadFile(path)
	if strings.Contains(string(got), "pipefall/bin") || !strings.Contains(string(got), `"theirs"`) ||
		strings.Contains(string(got), "SubagentStart") {
		t.Errorf("only the person's entry should be left of pipefall's lists:\n%s", got)
	}
}

func TestAnotherWriterMeanwhileIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	os.WriteFile(path, []byte(userFile), 0o644)
	writes := 0
	beforeRename = func(p string) {
		if writes < 2 { // another program writes between pipefall's read and its rename, twice
			writes++
			data, _ := os.ReadFile(p)
			before := map[int]string{1: `"theme": "dark"`, 2: `"theme": "light!"`}[writes]
			os.WriteFile(p, bytes.Replace(data, []byte(before), []byte(`"theme": "light`+strings.Repeat("!", writes)+`"`), 1), 0o644)
		}
	}
	defer func() { beforeRename = func(string) {} }()
	update(t, path, want())
	got, _ := os.ReadFile(path)
	if err := Check(got, want(), mine); err != nil {
		t.Error(err)
	}
	if !strings.Contains(string(got), `"theme": "light!!"`) {
		t.Errorf("the other program's change was lost: the theme is not light!! (%d bytes)", len(got))
	}
	if writes != 2 {
		t.Errorf("the other program wrote %d times", writes)
	}
}

func TestBackupsAreKeptAndOnlyTheirOwnArePruned(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	backups := filepath.Join(dir, "backups")
	os.MkdirAll(backups, 0o755)
	os.WriteFile(filepath.Join(backups, "settings.json.someone-elses"), []byte("x"), 0o644)
	for i := 0; i < Keep+3; i++ {
		os.WriteFile(path, []byte(`{"n": `+strings.Repeat("1", i+1)+`}`), 0o644)
		if _, _, err := Update(path, want(), mine, backups, Made{}); err != nil {
			t.Fatal(err)
		}
	}
	ours, _ := filepath.Glob(filepath.Join(backups, "pipefall.settings.json.*"))
	if len(ours) != Keep {
		t.Errorf("%d backups kept, want %d", len(ours), Keep)
	}
	if _, err := os.Stat(filepath.Join(backups, "settings.json.someone-elses")); err != nil {
		t.Error("another program's file in the backups folder went")
	}
	last, _ := os.ReadFile(ours[len(ours)-1])
	if string(last) != `{"n": `+strings.Repeat("1", Keep+3)+`}` {
		t.Errorf("the newest backup is %q", last)
	}
}

func TestABrokenFileIsLeftAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	broken := "{\n  // a comment\n  \"model\": \"opus\",\n}\n"
	os.WriteFile(path, []byte(broken), 0o644)
	if _, _, err := Update(path, want(), mine, t.TempDir(), Made{}); err == nil {
		t.Error("a file that isn't JSON should be refused")
	}
	if got, _ := os.ReadFile(path); string(got) != broken {
		t.Error("a broken file was changed")
	}
}

// differ says where two texts first differ, briefly.
func differ(a, b string) string {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	clip := func(s string) string { return s[i:min(len(s), i+60)] }
	return fmt.Sprintf("at byte %d: %q, not %q", i, clip(a), clip(b))
}
