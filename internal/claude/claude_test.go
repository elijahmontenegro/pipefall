package claude

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestAProjectsFolderIsNamedAsClaudeCodeNamesIt(t *testing.T) {
	for in, want := range map[string]string{
		`C:\work\project`:                     "C--work-project",
		`C:\work\Some Folder Name\being`:      "C--work-Some-Folder-Name-being",
		`C:\work\project\.claude\worktrees\x`: "C--work-project--claude-worktrees-x",
		"/home/someone/my.project":            "-home-someone-my-project",
		"/tmp/é":                              "-tmp--",
	} {
		if got := ProjectKey(in); got != want {
			t.Errorf("ProjectKey(%q) = %q, want %q", in, got, want)
		}
	}
}

// The keys Claude Code's own function gives, run in Node: a character beyond
// the Basic Multilingual Plane is two UTF-16 units and so two hyphens, and a
// key over 200 units is cut there and followed by a hash of the path.
func TestAProjectKeyIsClaudeCodesOwn(t *testing.T) {
	long := `C:\Work\` + strings.Repeat(`nested-folder\`, 16) + "end.proj"
	for _, c := range []struct{ in, want string }{
		{`C:\work\pipe.fall`, "C--work-pipe-fall"},
		{"/home/sam/my_project", "-home-sam-my-project"},
		{`C:\Users\sam\caf` + "\U000000e9", "C--Users-sam-caf-"},
		{"/tmp/rocket\U0001F680x", "-tmp-rocket--x"},
		{long, "C--Work" + strings.Repeat("-nested-folder", 13) + "-nested-fol-z98byu"},
		{"/" + strings.Repeat("a", 199), "-" + strings.Repeat("a", 199)},
		{"/" + strings.Repeat("a", 200), "-" + strings.Repeat("a", 199) + "-b6ymvl"},
	} {
		if got := ProjectKey(c.in); got != c.want {
			t.Errorf("ProjectKey(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if got := strconv.FormatInt(abs64(int64(int32(-2147483648))), 36); got != "zik0zk" {
		t.Errorf("the most negative hash gives %q, as Math.abs does not", got)
	}
}

func TestSessionLogAndStem(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "projects", "key")
	agent := filepath.Join(folder, "session-1", "subagents", "agent-a1.jsonl")
	if got := SessionLog(agent); got != filepath.Join(folder, "session-1.jsonl") {
		t.Errorf("SessionLog of an agent's log: %q", got)
	}
	main := filepath.Join(folder, "session-1.jsonl")
	if got := SessionLog(main); got != main {
		t.Errorf("SessionLog of a session's log: %q", got)
	}
	if got := ProjectFolder(agent); got != folder {
		t.Errorf("ProjectFolder: %q", got)
	}
	for in, want := range map[string]string{"agent-x.jsonl": "agent-x", "a.b.c": "a.b", ".hidden": ".hidden", "end.": "end.", "plain": "plain"} {
		if got := Stem(in); got != want {
			t.Errorf("Stem(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestHasRepliedReadsAMebibyteAtATime: the mark is looked for in each
// mebibyte read, so one cut across two is missed.
func TestHasRepliedReadsAMebibyteAtATime(t *testing.T) {
	dir := t.TempDir()
	mark := `"type":"assistant"`
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		os.WriteFile(path, []byte(text), 0o644)
		return path
	}
	if ok, _ := HasReplied(write("plain.jsonl", "{"+mark+"}\n")); !ok {
		t.Error("a reply was not seen")
	}
	if ok, _ := HasReplied(write("none.jsonl", `{"type":"user"}`+"\n")); ok {
		t.Error("a reply was seen where there is none")
	}
	far := strings.Repeat("x", 3<<20) + mark
	if ok, _ := HasReplied(write("far.jsonl", far)); !ok {
		t.Error("a reply far into the log was not seen")
	}
	across := strings.Repeat("x", (1<<20)-5) + mark
	if ok, _ := HasReplied(write("across.jsonl", across)); ok {
		t.Error("a mark cut across two reads was seen")
	}
	if ok, err := HasReplied(filepath.Join(dir, "missing.jsonl")); ok || err != nil {
		t.Errorf("a missing log: %v %v", ok, err)
	}
}

func TestMatchName(t *testing.T) {
	if !MatchName("agent-a1.meta.json", "agent-", ".meta.json") || !MatchName("agent-.meta.json", "agent-", ".meta.json") {
		t.Error("MatchName missed a match")
	}
	if MatchName("agent.meta.json", "agent-", ".meta.json") {
		t.Error("MatchName matched a name without the prefix")
	}
	if got := MatchName("Builder.MD", "", ".md"); got != (runtime.GOOS == "windows") {
		t.Errorf("MatchName's case: %v", got)
	}
}
