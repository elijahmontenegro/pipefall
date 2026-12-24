package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/made"
)

// The comparison is held on made-up logs, with this module's pipefall built
// once: two runs of one build are the same, in each mode; a difference
// planted in one side's document is reported by kind and position, and
// never by what it says; a revision is exported whole; a restore compares, its
// parts going in whole; and a charge's past starts are replayed as they stood.

var testBin string

func TestMain(m *testing.M) {
	idle() // a replay's sessions run as this binary
	dir, err := os.MkdirTemp("", "pipefall-compare-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	root, err := moduleRoot()
	if err == nil {
		testBin, _, err = build(root, "", dir)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// madeSession writes a made-up session that compacted once into a scratch
// Claude Code folder, which it points the environment at, and gives its log.
func madeSession(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(root, "claude"))
	t.Setenv("CLAUDE_EXPORTS", filepath.Join(root, "downloads"))
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("USERPROFILE", filepath.Join(root, "home"))
	cwd := filepath.Join(root, "work", "repo")
	dir := filepath.Join(logs.ProjectsRoot(), logs.EncodeProject(cwd))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	id := "0a0a0a0a-0000-4000-8000-000000000001"
	at := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	var lines []string
	n, parent := 0, ""
	add := func(kind string, fields map[string]any, root bool) {
		n++
		at = at.Add(time.Minute)
		uuid := fmt.Sprintf("0b0b0b0b-0000-4000-8000-%012d", n)
		r := map[string]any{"type": kind, "uuid": uuid, "parentUuid": nil, "timestamp": at.Format("2006-01-02T15:04:05.000Z"),
			"sessionId": id, "cwd": cwd, "entrypoint": "cli", "isSidechain": false, "userType": "external"}
		if parent != "" && !root {
			r["parentUuid"] = parent
		}
		for k, v := range fields {
			r[k] = v
		}
		parent = uuid
		b, _ := json.Marshal(r)
		lines = append(lines, string(b))
	}
	turn := func(prompt, answer string) {
		add("user", map[string]any{"message": map[string]any{"role": "user", "content": prompt}}, false)
		add("assistant", map[string]any{"message": map[string]any{"role": "assistant", "model": "test-model",
			"content": []any{map[string]any{"type": "text", "text": answer}},
			"usage":   map[string]any{"input_tokens": 10, "cache_read_input_tokens": 150000, "output_tokens": 90}}}, false)
	}
	turn("Build the alpha step.", "Alpha is built.")
	turn("Now the beta step.", "Beta is built.")
	logical := parent
	add("system", map[string]any{"subtype": "compact_boundary", "content": "Conversation compacted", "level": "info",
		"logicalParentUuid": logical, "compactMetadata": map[string]any{"trigger": "manual", "preTokens": 150100}}, true)
	add("user", map[string]any{"isCompactSummary": true, "isVisibleInTranscriptOnly": true, "message": map[string]any{"role": "user",
		"content": "This session is being continued from a previous conversation that ran out of context. Summary: alpha and beta are built."}}, false)
	turn("Carry on with gamma.", "Answer two: gamma is built.")
	log := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(log, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return log
}

func testOptions(t *testing.T) *options {
	return &options{now: "2026-01-01T12:00:00+00:00", retries: 1, parts: 8, scratch: t.TempDir()}
}

func TestTwoRunsOfOneBuildRenderTheSame(t *testing.T) {
	log := madeSession(t)
	o := testOptions(t)
	a, b := &side{name: "A", bin: testBin}, &side{name: "B", bin: testBin}
	for _, flags := range [][]string{nil, {"--verbose"}, {"--no-summaries"}, {"--cap", "5"}} {
		report, same := renderOne(o, a, b, log, flags, filepath.Join(o.scratch, "run"))
		if !same || !strings.Contains(report, "document: same") || !strings.Contains(report, "whole record: same") || !strings.Contains(report, "notes: same") {
			t.Errorf("%q: %s", flags, report)
		}
	}
}

func TestADifferenceIsReportedByKindAndPosition(t *testing.T) {
	log := madeSession(t)
	o := testOptions(t)
	a := &side{name: "A", bin: testBin}
	dirA, dirB := filepath.Join(o.scratch, "a"), filepath.Join(o.scratch, "b")
	for _, dir := range []string{dirA, dirB} {
		if code, err := a.transcript(o, log, nil, dir); code != 0 || err != nil {
			t.Fatalf("exit %d, %v", code, err)
		}
	}
	doc := documents(dirB)["document"]
	data, _ := os.ReadFile(doc)
	planted := strings.Replace(string(data), "Answer two:", "Answer twa:", 1)
	if planted == string(data) {
		t.Fatal("the document lacks the answer")
	}
	os.WriteFile(doc, []byte(planted), 0o644)
	report, same := compareDirs(o, dirA, dirB)
	if same || !strings.Contains(report, "document: ") || !strings.Contains(report, "text differs (speech) (first at lines ") ||
		!strings.Contains(report, "rune 10: A U+006F (Ll), B U+0061 (Ll)]") || !strings.Contains(report, "whole record: same") {
		t.Errorf("report: %s", report)
	}
	for _, word := range []string{"Answer", "gamma", "alpha"} {
		if strings.Contains(report, word) {
			t.Errorf("the report says %q, which the log holds", word)
		}
	}
}

func TestARevisionIsExportedWhole(t *testing.T) {
	root, err := moduleRoot()
	if err != nil {
		t.Fatal(err)
	}
	if exec.Command("git", "-C", root, "rev-parse", "HEAD").Run() != nil {
		t.Skip("not in a git repository")
	}
	dir := t.TempDir()
	if err := export(root, "HEAD", dir); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"go.mod", "cmd/pipefall/main.go", "internal/render/render.go"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Error(err)
		}
	}
	if err := export(root, "no-such-revision-here", t.TempDir()); err == nil || !strings.Contains(err.Error(), "neither a file nor a revision") {
		t.Errorf("an unknown revision: %v", err)
	}
}

func TestTwoRestoresOfOneBuildAreTheSameAndItsPartsGoIn(t *testing.T) {
	log := madeSession(t)
	o := testOptions(t)
	a, b := &side{name: "A", bin: testBin}, &side{name: "B", bin: testBin}
	report, same := restoreOne(o, a, b, log, filepath.Join(o.scratch, "run"))
	if !same || !strings.Contains(report, "document: same") || !strings.Contains(report, "whole record: same") ||
		!strings.Contains(report, "joined the document exactly true, in order true, in ") {
		t.Errorf("%s", report)
	}
}

// orchard writes a made-up project with a charge into a scratch Claude Code
// folder, which it points the environment at, and gives its folder of sessions
// and the project.
func orchard(t *testing.T) (folder, project string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(root, "claude"))
	t.Setenv("CLAUDE_EXPORTS", filepath.Join(root, "downloads"))
	project = filepath.Join(root, "work", "orchard")
	agents := filepath.Join(project, ".claude", "agents")
	if err := os.MkdirAll(agents, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agents, "builder.md"), []byte("---\nname: builder\npipefall: true\n---\nBuild.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	project = claude.RealPath(project)
	return claude.SessionsFolder(project), project
}

func clock(hour, minute int) time.Time { return time.Date(2026, 3, 1, hour, minute, 0, 0, time.UTC) }

// TestEveryPastStartOfAChargeIsReplayedAsItStood: for each agent that started,
// what the charge's logs held then is handed on: agents side by side are all
// there, one in the middle of a run as far as its last report, and nothing written
// later is. An
// agent starts with its first step, whatever its log says was said before. The
// report gives counts and short ids, never a word of the logs.
func TestEveryPastStartOfAChargeIsReplayedAsItStood(t *testing.T) {
	folder, project := orchard(t)
	builder := func(id string, at time.Time) *made.Log {
		return made.Agent(t, folder, "s1", id, "builder", project).At(at).Asked("Secret step of " + id + ".")
	}
	main := made.Session(t, folder, "s1", project).At(clock(8, 0)).Asked("Secret.")
	builder("zero0000", clock(9, 0)).At(clock(9, 30)).HandedBack("Secret report.")
	builder("aaaa0000", clock(10, 0)).At(clock(11, 0)).HandedBack("Secret report.")
	builder("bbbb0000", clock(10, 1)).At(clock(11, 30)).HandedBack("Secret report.")
	builder("long0000", clock(10, 2)).Said("Secret start.").At(clock(11, 50)).HandedBack("Secret report of long's first.").
		Asked("Secret second step.").Said("Secret start of the second.").At(clock(13, 0)).HandedBack("Secret report.")
	// Cut off with its session, which says so when it is opened again.
	builder("cuts0000", clock(10, 3)).Said("Secret half.").At(clock(15, 0)).Asked("Go on.").HandedBack("Secret report.")
	main.At(clock(11, 45)).Notified("cuts0000", "stopped")
	builder("cccc0000", clock(12, 0)).At(clock(12, 30)).HandedBack("Secret report.")
	made.Agent(t, folder, "s1", "dddd0000", "builder", project).At(clock(14, 0)).Told(clock(7, 0), "Secret plan.").Told(clock(10, 30), "Secret aside.").
		Asked("Secret step.").At(clock(14, 30)).HandedBack("Secret report.")
	made.Agent(t, folder, "s1", "look0000", "Explore", project).At(clock(11, 0)).Asked("Look.").HandedBack("Seen.")

	charges, err := chargesOf([]string{project})
	if err != nil || len(charges) != 1 || len(charges[0].agents) != 7 {
		t.Fatalf("%d charges, %v", len(charges), err)
	}
	a, b := &side{name: "A", bin: testBin}, &side{name: "B", bin: testBin}
	report, ok := charges[0].run(testOptions(t), a, b, 0, true)
	if !ok {
		t.Errorf("the build loses work, or hands on some still running")
	}
	for _, want := range []string{
		": 7 agents, 7 starts replayed\n",
		"  the same document from both at 7 of 7 starts\n",
		"start 1 of 7, zero0000: A 0 agents, 0 lines, 0 parts; B 0 agents, 0 lines, 0 parts;\n",
		"start 2 of 7, aaaa0000: A 1 agents, ",
		"start 5 of 7, cuts0000: A 1 agents, ",
		"start 6 of 7, cccc0000: A 5 agents, ", // zero, aa, bb, the one cut off, and the first task of the one that goes on till one
		"; 1 still running\n",
		"start 7 of 7, dddd0000: A 6 agents, ",
		"  B: 6 starts handed on work: 1 (1 to 6) agents, ",
		"     finished agents left out of every later start: 0\n     starts handed more work than fits the parts, its oldest left out: 0\n" +
			"     finished agents handed on by name only, all of their work left out so: 0\n     starts handed the unfinished task of an agent still running: 0\n" +
			"     starts not handed what an agent still running had finished: 0\n",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("no %q in:\n%s", want, report)
		}
	}
	if strings.Contains(report, "Secret") || strings.Contains(report, "orchard") || strings.Contains(report, "failed") {
		t.Errorf("the report says what a log holds, or a start failed:\n%s", report)
	}
	// The newest starts alone: what ended before them was for others to hand on.
	report, ok = charges[0].run(testOptions(t), a, b, 1, false)
	if !ok || !strings.Contains(report, ": 7 agents, 1 starts replayed\n") || strings.Contains(report, "start 7 of 7") {
		t.Errorf("the newest start alone:\n%s", report)
	}
}

// TestTheReplaySaysWhatABuildLoses: an agent that ended and is in none of the
// later starts, a start handed the unfinished task of an agent still running, and one
// not handed what it had finished, are each named, and held against the build.
func TestTheReplaySaysWhatABuildLoses(t *testing.T) {
	folder, project := orchard(t)
	for i, id := range []string{"one00000", "two00000", "six00000"} {
		l := made.Agent(t, folder, "s1", id, "builder", project).At(clock(9+i, 0)).Asked("Build.").Said("Half.")
		l.At(clock(9+i, 30)).HandedBack("Built.")
	}
	made.Agent(t, folder, "s1", "busy0000", "builder", project).At(clock(9, 45)).Asked("Build.").Said("Half.").At(clock(16, 0)).HandedBack("Built.")
	charges, err := chargesOf([]string{project})
	if err != nil {
		t.Fatal(err)
	}
	r := charges[0]
	got := []handed{{}, {ids: []string{"agent-one00000"}, lines: 60, parts: 1}, {ids: []string{"agent-one00000", "agent-busy0000"}, early: []string{"busy0000"}, lines: 90, parts: 2},
		{ids: []string{"agent-one00000"}, kept: []string{"busy0000"}, lines: 70, parts: 1}}
	text, ok := r.sum(&side{name: "B"}, r.starts, got)
	if ok || !strings.Contains(text, "left out of every later start: 1: two00000\n") || !strings.Contains(text, "unfinished task of an agent still running: 1: two00000\n") ||
		!strings.Contains(text, "not handed what an agent still running had finished: 1: six00000\n") ||
		!strings.Contains(text, "3 starts handed on work: 1 (1 to 2) agents, 70 (60 to 90) lines, 1 (1 to 2) parts;") {
		t.Errorf("%v:\n%s", ok, text)
	}
	// Named in a start's handover with none of its work there, for want of parts,
	// an agent is not lost for the size the build chose; that is said apart.
	got[3] = handed{ids: []string{"agent-one00000", "agent-two00000"}, cut: []string{"agent-one00000", "agent-two00000"}, lines: 90, parts: 40}
	text, _ = r.sum(&side{name: "B"}, r.starts, got)
	if !strings.Contains(text, "left out of every later start: 0\n") || !strings.Contains(text, "all of their work left out so: 1: two00000\n") {
		t.Errorf("work the parts left out:\n%s", text)
	}
	got[3] = handed{err: errors.New("exit status 1")}
	if text, ok := r.sum(&side{name: "B"}, r.starts, got); ok || !strings.Contains(text, "starts that failed: 1: 4 (exit status 1)\n") {
		t.Errorf("a failure is not said:\n%s", text)
	}
}

// TestTheReplaySeesWhatThePartsLeaveOut: agents side by side whose work takes
// more than the 40 parts are all named in the next start's handover, and the
// replay says whose work is not in it, by their last words, which the logs
// give.
func TestTheReplaySeesWhatThePartsLeaveOut(t *testing.T) {
	folder, project := orchard(t)
	wide := strings.Repeat("a wide line, ", 80)
	for i := range 5 {
		id := fmt.Sprintf("wide%04d", i)
		l := made.Agent(t, folder, "s1", id, "builder", project).At(clock(9, 0))
		l.Many(100, func(k int) { l.Asked(fmt.Sprintf("Weigh crate %d.", k)).Said(wide) })
		l.At(clock(11, i)).HandedBack("What came of " + id + ", in a line of its own.")
	}
	made.Agent(t, folder, "s1", "next0000", "builder", project).At(clock(12, 0)).Asked("Build.").HandedBack("Built.")
	charges, err := chargesOf([]string{project})
	if err != nil {
		t.Fatal(err)
	}
	b := &side{name: "B", bin: testBin}
	report, ok := charges[0].run(testOptions(t), b, b, 1, true)
	if !ok || !strings.Contains(report, "start 6 of 6, next0000: B 5 agents, ") || !strings.Contains(report, "its oldest left out: 1: next0000\n") ||
		!strings.Contains(report, "all of their work left out so: 1: wide0000\n") ||
		!strings.Contains(report, "left out of every later start: 0\n") {
		t.Errorf("%v:\n%s", ok, report)
	}
}

// TestTheModuleIsThisPackagesInput: this package's tests build pipefall from
// the whole module with go build, in a process Go's test cache doesn't
// watch, so the cache would keep their result when a file of pipefall
// changed. Go's cache knows a file a test opens by its size and its time:
// opening every file of the module here makes each one an input of the
// result. Hidden folders and the builds in dist/ are no input.
func TestTheModuleIsThisPackagesInput(t *testing.T) {
	root := filepath.Join("..", "..")
	opened := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && strings.HasPrefix(name, ".") && name != ".claude-plugin" && name != ".github" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") || filepath.Base(filepath.Dir(path)) == "dist" && name != "pipefall" {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		opened++
		return f.Close()
	})
	if err != nil || opened < 100 {
		t.Fatalf("opened %d files of the module: %v", opened, err)
	}
}
