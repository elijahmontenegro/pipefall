package render

import (
	"slices"
	"strings"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/ordered"
)

// The rules below, each on made-up inputs.

const (
	ell  = "\U00002026"
	dash = "\U00002014"
)

func TestOneLine(t *testing.T) {
	for _, c := range [][2]string{
		{"a\n  b", "a; b"},
		{"cd x &&\n y", "cd x && y"},
		{"f(\n1\n)", "f( 1; )"},
		{"a  " + ell + "  b", "a " + ell + "b"},
		{"x " + ell + "\n" + ell + " y", "x " + ell + "; " + ell + "y"},
		{"", ""},
		{"\n \n", ""},
		{"p |\nq", "p | q"},
		{"a;\nb", "a; b"},
		{"{\nx\n}", "{ x; }"},
		{"a||\nb", "a|| b"},
	} {
		if got := oneLine(c[0]); got != c[1] {
			t.Errorf("oneLine(%q) = %q, want %q", c[0], got, c[1])
		}
	}
}

func TestShortPath(t *testing.T) {
	for _, c := range [][3]string{
		{"C:\\Repo\\src\\a.go", "c:/repo", "src/a.go"},
		{"/repo/x", "/repo/", "x"},
		{"/other/x", "/repo", "/other/x"},
		{"", "/repo", "unknown file"},
		{"/REPO/x", "/repo", "x"},
		{"/repo", "/repo", "/repo"},
		{"/repox/y", "/repo", "/repox/y"},
	} {
		if got := shortPath(c[0], c[1]); got != c[2] {
			t.Errorf("shortPath(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func TestPlanFile(t *testing.T) {
	for p, want := range map[string]bool{
		"docs/plans/next.md": true, "plan.md": true, "myplan.md": false, "x/journal": true,
		"x/Plans_y": true, "planner.md": false, "a-plan-b": true, "PLANS": true, "x_plan": true,
		"plan\n": true, "x.plan": false, "plan\U0000017f": true,
	} {
		if planFile(p) != want {
			t.Errorf("planFile(%q) = %v", p, !want)
		}
	}
}

func TestLooksLikeError(t *testing.T) {
	x := strings.Repeat("x", 195)
	for s, want := range map[string]bool{
		"Error: x": true, "error": true, "Errors here": false, "  Traceback (": true, "Exception: x": true,
		"ok\nexit code 1": false, "Process exit code 2 here": true, "exit code 0": false,
		"<tool_use_error>x": true, "fine": false, "something_exit code 3": false, "x exit code 12": true,
		"ERROR!": true, x + " exit code 1": false, "Trace\U0000212Aback here": false, "Tracebac\U0000212A here": true,
	} {
		if looksLikeError(s) != want {
			t.Errorf("looksLikeError(%q) = %v", s, !want)
		}
	}
}

func TestPowershellNoise(t *testing.T) {
	for s, want := range map[string]bool{
		"At line:1 char:5": true, "At line:x": false, "+ foo": false, "+ ~~~": true, "+ ~~~ x": false,
		"    + CategoryInfo : x": true, "+ CategoryInfos": false, "+ FullyQualifiedErrorId : y": true,
		"+": true, "+   ": true, "+ ... more": true, "+...": true, "real": false,
		"  At line:12 char:3 extra": true, "+ ~~~   ": true,
	} {
		if powershellNoise(s) != want {
			t.Errorf("powershellNoise(%q) = %v", s, !want)
		}
	}
}

func input(t *testing.T, s string) ordered.Value {
	t.Helper()
	v, err := ordered.Decode([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestFormatCall(t *testing.T) {
	big := strings.Repeat("y", 801)
	heredoc := "cat > f.py <<'EOF'\\n" + strings.Repeat("print(1)\\n", 12) + "EOF\\npython f.py"
	for _, c := range []struct{ name, in, want string }{
		{"Bash", `{"command": "ls\npwd", "description": "List", "timeout": 5}`, "Bash(ls; pwd) " + dash + " List"},
		{"Bash", `{"command": "   "}`, "Bash()"},
		{"Read", `{"file_path": "/repo/a/b.txt", "offset": 3}`, "Read(a/b.txt, offset=3)"},
		{"Edit", `{"file_path": "/repo/plans/x.md", "old_string": "a", "new_string": "b"}`, "Update(Plan: plans/x.md)"},
		{"Write", `{"path": "/elsewhere/x"}`, "Write(/elsewhere/x)"},
		{"str_replace", `{}`, "Update(unknown file)"},
		{"Task", `{"description": "Look", "prompt": "deep\ndive"}`, "Task(Look, prompt=deep; dive) " + dash + " Look"},
		{"Grep", `{"pattern": "a,b", "path": "/repo/src", "glob": "*.go", "-n": true, "n": 1.5, "big": "` + big + `", "list": [1, "two", null], "obj": {"k": "v\u001b"}}`,
			`Grep(a,b, path=/repo/src, glob=*.go, -n=true, n=1.5, big=` + ell + `, list=[1, "two", null], obj={"k": "v\u001b"})`},
		{"Frob", `{"x": 1}`, "Frob(x=1)"},
		{"WebFetch", `{"url": "https://example.com", "prompt": "summarise"}`, "WebFetch(https://example.com, prompt=summarise)"},
		{"present_files", `{"filepaths": ["/repo/a", "/repo/b"]}`, `present_files(filepaths=["/repo/a", "/repo/b"])`},
		{"Skill", `{"skill": "transcript", "args": "-l"}`, "Skill(transcript, args=-l)"},
		{"Bash", `{"command": "` + heredoc + `"}`, "Bash(cat > f.py " + ell + "; python f.py)"},
	} {
		if got := formatCall(ordered.Str(c.name), input(t, c.in), "/repo"); got != c.want {
			t.Errorf("formatCall(%s, %s)\n = %q\nwant %q", c.name, c.in, got, c.want)
		}
	}
	if got := formatCall(ordered.Value{}, input(t, `{"a": 1}`), ""); got != "None(a=1)" {
		t.Errorf("a call with no name: %q", got)
	}
}

func TestSummaryBody(t *testing.T) {
	for _, c := range [][2]string{
		{"This session is being continued.\nSummary:\n1. Work.\n\nIf you need specific details from before compaction, read x.", "1. Work."},
		{"[Compacted]\n[Transcript: /x]\n\n## Context\nmore", "## Context\nmore"},
		{"[only]\n[brackets]", "[only]\n[brackets]"},
		{"plain", "plain"},
	} {
		if got := summaryBody(c[0]); got != c[1] {
			t.Errorf("summaryBody(%q) = %q, want %q", c[0], got, c[1])
		}
	}
}

func TestSimplifyTaskNotifications(t *testing.T) {
	r := strings.Repeat("r", 210)
	for _, c := range [][2]string{
		{"<task-notification><task-id>b1</task-id><status>completed</status><summary>Ran it</summary><result>line one\nline two</result></task-notification>",
			assistantGlyph + " Ran it (completed)\n" + result + " line one"},
		{"<task-notification><task-id>b2</task-id></task-notification> after", assistantGlyph + " Task b2 after"},
		{"x <TASK-NOTIFICATION><summary> s </summary><result>" + r + "</result></task-notification> y <task-notification><status>failed</status></task-notification>",
			"x " + assistantGlyph + " s\n" + result + " " + r[:200] + "... y " + assistantGlyph + " Task  (failed)"},
		{"<task-notification>never closed", "<task-notification>never closed"},
	} {
		if got := simplifyTaskNotifications(c[0]); got != c[1] {
			t.Errorf("simplify(%q)\n = %q\nwant %q", c[0], got, c[1])
		}
	}
}

func TestCompanion(t *testing.T) {
	for _, c := range []struct {
		in    ordered.Value
		image bool
		line  string
		ok    bool
	}{
		{ordered.Str("[Image: original 2620x960, displayed at 2000x733.]"), true, "an image, 2620 \U000000D7 960", true},
		{ordered.Str("[Image: source: /tmp/a.png]"), true, "an image, /tmp/a.png", true},
		{ordered.Str("[Image: source: ]x"), false, "[Image: source: ]x", true},
		{ordered.Str("[Image: original 12xab]"), false, "[Image: original 12xab]", true},
		{input(t, `[{"type": "text", "text": "Output limit hit.\nmore"}]`), false, "Output limit hit.", true},
		{ordered.Str("<system-reminder>x</system-reminder>"), false, "", false},
		{ordered.Str("Base directory for this skill: x"), false, "", false},
		{ordered.Str(strings.Repeat("z", 205)), false, strings.Repeat("z", 200) + ell, true},
	} {
		image, line, ok := companion(c.in)
		if image != c.image || line != c.line || ok != c.ok {
			t.Errorf("companion(%s) = %v %q %v", c.in, image, line, ok)
		}
	}
}

func TestSpeech(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"SendMessage", `{"to": "w", "message": "  hi  "}`, "[to w] hi"},
		{"SendMessage", `{"recipient": "r", "content": "c"}`, "[to r] c"},
		{"SendMessage", `{"message": "x"}`, "[to another agent] x"},
		{"SubagentHandback", `{"message": "done"}`, "[report to the session that launched it] done"},
		{"SubagentHandback", `{"message": "   "}`, ""},
		{"Bash", `{"message": "no"}`, ""},
	} {
		if got := speech(c.name, input(t, c.in)); got != c.want {
			t.Errorf("speech(%s, %s) = %q", c.name, c.in, got)
		}
	}
}

func TestLimitLine(t *testing.T) {
	for s, want := range map[string]bool{
		assistantGlyph + " Prompt is too long":                     true,
		assistantGlyph + " [subagent] Context limit reached...":    true,
		assistantGlyph + "Prompt is too long":                      true,
		assistantGlyph + " prompt IS too long \U000000B7":          true,
		assistantGlyph + " Prompt is too long!":                    false,
		assistantGlyph + " [SUBAGENT] prompt is too long":          true,
		assistantGlyph + " Prompt \U00000131s too long":            true,
		"--- 9 hours pass ---":                                     false,
		assistantGlyph + " Prompt is too long\nand then something": false,
	} {
		if limitLine(s) != want {
			t.Errorf("limitLine(%q) = %v", s, !want)
		}
	}
}

func TestMarkCompaction(t *testing.T) {
	u, a := userGlyph, assistantGlyph
	for _, c := range []struct{ in, want []string }{
		// A break before anything of the conversation goes.
		{[]string{a + " Prompt is too long", "", Compacted, "", u + " next", ""}, []string{"", "", u + " next", ""}},
		// The limit twice: each a break, under the turn it ended.
		{[]string{u + " go", "", a + " words", "", a + " Prompt is too long", "", a + " Prompt is too long", "", u + " again", ""},
			[]string{u + " go", "", a + " words", LimitOutcome, LimitOutcome, "", u + " again", ""}},
		// A prompt between two compactions was typed early.
		{[]string{u + " go", "", Compacted, "", u + " queued", "", Compacted, "", a + " after", ""},
			[]string{u + " go", InterruptMark, "", u + " queued", Compacted, "", a + " after", ""}},
		{[]string{u + " go", "", LimitOutcome, "", u + " queued", "", LimitOutcome, "", a + " after", ""},
			[]string{u + " go", "", InterruptMark, "", u + " queued", "", LimitOutcome, "", a + " after", ""}},
		// The same break reported twice is one.
		{[]string{u + " go", "", Compacted, "", Compacted, "", "", a + " x", ""}, []string{u + " go", Compacted, "", a + " x", ""}},
		{[]string{"--- 9 hours pass ---", "", u + " first", ""}, []string{"", u + " first", ""}},
	} {
		if got := markCompaction(c.in); !slices.Equal(got, c.want) {
			t.Errorf("markCompaction(%q)\n = %q\nwant %q", c.in, got, c.want)
		}
	}
}

func TestGistOldCommands(t *testing.T) {
	var lines []string
	for range 3 {
		lines = append(lines, action+"Bash(rm -rf /old) "+dash+" Clear the stale build")
	}
	for range fullCommandExchanges + 1 {
		lines = append(lines, userGlyph+" prompt")
	}
	out, hits := gistOldCommands(lines, fullCommandExchanges)
	if len(hits) != 3 || out[0] != action+"Bash("+ell+") "+dash+" Clear the stale build" || hits[0].saved != len("rm -rf /old")-1 {
		t.Errorf("an old command keeps its reason and loses its body: %q %v", out[:3], hits)
	}
	recent := []string{userGlyph + " recent prompt", action + "Bash(git status) " + dash + " Check the tree"}
	if out, hits := gistOldCommands(recent, fullCommandExchanges); len(hits) != 0 || !slices.Equal(out, recent) {
		t.Error("a command in the window lost its body")
	}
	bare := append([]string{action + "Bash(rm -rf /old)"}, lines[3:]...)
	if out, hits := gistOldCommands(bare, fullCommandExchanges); len(hits) != 0 || !slices.Equal(out, bare) {
		t.Error("a command with no description lost its body")
	}
	other := append([]string{assistantGlyph + " [subagent] PowerShell(x) " + dash + " y", action + "Bash(" + ell + ") " + dash + " z", action + "Read(a) " + dash + " w"}, lines[3:]...)
	if out, hits := gistOldCommands(other, fullCommandExchanges); len(hits) != 1 || out[0] != assistantGlyph+" [subagent] PowerShell("+ell+") "+dash+" y" || hits[0].saved != 0 {
		t.Errorf("%q %v", out[:3], hits)
	}
}

func TestCollapseBlanks(t *testing.T) {
	got := collapseBlanks([]string{"", " ", "a", "", "  ", "", "b", ""})
	if want := []string{"a", "", "b", ""}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}
