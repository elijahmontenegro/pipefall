package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/logs"
)

// The comparison is held on made-up logs, with this module's pipefall built
// once: two runs of one build are the same, in each mode; a difference
// planted in one side's document is reported by kind and position, and
// never by what it says; a revision is exported whole; and a restore
// compares, its parts going in whole.

var testBin string

func TestMain(m *testing.M) {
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
