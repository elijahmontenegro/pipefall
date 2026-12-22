package transcript

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/targs"
)

func TestTheNameRecordsTheDepartureNotTheSettings(t *testing.T) {
	m := func(name, value string, off bool) mode { return mode{name, value, off} }
	for _, c := range []struct {
		modes []mode
		want  string
	}{
		{[]mode{m("verbose", "", true), m("no-tools", "", true)}, ""},
		{[]mode{m("verbose", "", false), m("no-tools", "", false)}, "_verbose_no-tools"},
		{[]mode{m("last", "0", true)}, ""},
		{[]mode{m("last", "2", false)}, "_last-2"},
		{[]mode{m("window", floatText(2.5), false)}, "_window-2-5"},
	} {
		if got := modeSuffix(c.modes); got != c.want {
			t.Errorf("%v: %q, want %q", c.modes, got, c.want)
		}
	}
	for args, want := range map[string]string{
		"":                                     "",
		"--no-tools --verbose":                 "_verbose_no-tools",
		"--last 3 --no-tools":                  "_last-3_no-tools",
		"--last 1":                             "_last-1",
		"--last 0":                             "",
		"--since-gap":                          "_since-gap-7",
		"--since-gap 7":                        "_since-gap-7-0",
		"--since-gap 0.00001":                  "_since-gap-1e-05",
		"--around 0 --rungs 2 --full-commands": "_rungs-2_around-0_full-commands",
	} {
		a, err := targs.Parse(strings.Fields(args))
		if err != nil {
			t.Fatal(err)
		}
		if got := modeSuffix(modesOf(&a)); got != want {
			t.Errorf("%q: %q, want %q", args, got, want)
		}
	}
}

func TestASlugIsWholeWordsOnly(t *testing.T) {
	for in, want := range map[string]string{
		"C:/work/My Project":                "c-work-my-project",
		"Fix: the Widget's parser!":         "fix-the-widget-s-parser",
		"\U00000130stanbul \U0000212Aelvin": "i-stanbul-kelvin",
		"!!!":                               "",
	} {
		if got := slug(in, 48); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if got := slug("alpha beta gamma delta", 16); got != "alpha-beta-gamma" {
		t.Errorf("cut at a word: %q", got)
	}
	if got := slug(strings.Repeat("x", 30), 8); got != strings.Repeat("x", 30) {
		t.Errorf("one long word is kept whole: %q", got)
	}
	for in, want := range map[string]string{`C:\work\x`: "x", "/repo/": "repo", `C:\`: "", "C:": ""} {
		if got := pathName(in); got != want {
			t.Errorf("pathName(%q) = %q, want %q", in, got, want)
		}
	}
}

// Every render writes the whole record beside the document, and the
// document names it, and the logs it renders.
func TestTheWholeRecordGoesBesideTheDocument(t *testing.T) {
	w := newWorld(t)
	_, dir := w.sessions("repo")
	src := filepath.Join(dir, "0f0f0f0f-0000-4000-8000-000000000000.jsonl")
	w.log(src, 0, 0, user("sigma first"), `{"type":"assistant","uuid":"a","parentUuid":"u","message":{"role":"assistant","content":[{"type":"text","text":"Sigma done."}]}}`)
	out := filepath.Join(w.root, "out")
	t.Setenv("PIPEFALL_NOW", "2026-01-01T12:00:00+00:00")
	code, _, notes := run(src, "-o", out+string(filepath.Separator))
	if code != 0 {
		t.Fatalf("exit %d: %s", code, notes)
	}
	doc := filepath.Join(out, "repo_0f0f0f0f_transcript.md")
	whole := filepath.Join(out, "repo_0f0f0f0f_transcript_all.md")
	text, err := os.ReadFile(doc)
	if err != nil {
		t.Fatal(err)
	}
	record, err := os.ReadFile(whole)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"**The whole record is at `" + whole + "`**", "rendered 2026-01-01 12:00 UTC", "`" + src + "`",
		"read the whole record instead", "transcript 0f0f0f0f -a --verbose", "# Session: sigma first"} {
		if !strings.Contains(string(text), want) {
			t.Errorf("the document lacks %q", want)
		}
	}
	if !strings.Contains(string(record), "**This is the whole record:**") || strings.Contains(string(record), "The whole record is at") {
		t.Errorf("the whole record does not say what it is")
	}
	// The note goes after the preamble's opening paragraph, before what the
	// rendering does; the preamble opens as an inserted transcript is known
	// by.
	opening := logs.PreambleHeads[0] + "\n\nThis is the verbatim record of the sessions you are picking up."
	stops := "continues from where it stops.\n\n"
	for name, c := range map[string]struct{ doc, note string }{"document": {string(text), "**The whole record is at "}, "whole record": {string(record), "**This is the whole record:**"}} {
		at := strings.Index(c.doc, stops+c.note)
		if !strings.HasPrefix(c.doc, opening) || at < 0 || !strings.Contains(c.doc[at:], " again.\n\n**It supersedes any compaction summary") {
			t.Errorf("the %s's note is not after the opening paragraph", name)
		}
		if strings.Count(c.doc, "# Context for continuing this work") != 1 {
			t.Errorf("the %s's preamble is not there once", name)
		}
	}
	if !strings.Contains(notes, "transcript: wrote "+doc+" (") || !strings.Contains(notes, "transcript: wrote the whole record to "+whole) {
		t.Errorf("notes: %s", notes)
	}
	// -n names it, the id and the suffix keep their places; a file given
	// whole is taken whole, the record beside it.
	code, _, _ = run(src, "-n", "My Name!", "--no-tools", "-o", out+string(filepath.Separator))
	if _, err := os.Stat(filepath.Join(out, "my-name_0f0f0f0f_transcript_no-tools.md")); code != 0 || err != nil {
		t.Errorf("-n: exit %d, %v", code, err)
	}
	if _, err := os.Stat(filepath.Join(out, "my-name_0f0f0f0f_transcript_all.md")); err != nil {
		t.Errorf("-n's whole record: %v", err)
	}
	exact := filepath.Join(w.root, "else", "exact.md")
	if code, _, _ = run(src, "-o", exact); code != 0 {
		t.Fatalf("exit %d", code)
	}
	for _, p := range []string{exact, filepath.Join(w.root, "else", "repo_0f0f0f0f_transcript_all.md")} {
		if _, err := os.Stat(p); err != nil {
			t.Error(err)
		}
	}
	// The transcript ends on the last thing the log records, with nothing
	// added after it.
	if !strings.HasSuffix(string(text), "\U000025CF Sigma done.\n") || strings.Contains(string(text), "Resuming") {
		t.Errorf("the document ends %q", text[max(0, len(text)-30):])
	}
	// To the standard output, as print writes it: a line end after.
	code, stdout, _ := run(src, "-o", "-")
	if code != 0 || !strings.HasSuffix(stdout, "\U000025CF Sigma done.\n\n") {
		t.Errorf("exit %d, ends %q", code, stdout[max(0, len(stdout)-30):])
	}
	// Printed, it has no folder of its own for its whole record: that goes where
	// pipefall keeps the project's, and the document says so. Nothing goes into the
	// person's own folders.
	kept := filepath.Join(w.root, "claude", "pipefall", "state", filepath.Base(dir), "repo_0f0f0f0f_transcript_all.md")
	if record, err := os.ReadFile(kept); err != nil || !strings.Contains(string(record), "**This is the whole record:**") {
		t.Errorf("with -o -, the whole record: %v", err)
	}
	if !strings.Contains(stdout, "**The whole record is at `"+kept+"`**") {
		t.Errorf("the document printed names another whole record: %s", stdout[:min(len(stdout), 900)])
	}
	if _, err := os.Stat(filepath.Join(w.root, "home", "Documents")); err == nil {
		t.Error("with -o -, something went into ~/Documents")
	}
	// An export is in no project's folder: its place is named for its own.
	export := filepath.Join(w.exports, "talk.jsonl")
	w.log(export, 0, 0, `{"uuid":"m1","sender":"human","content":[{"type":"text","text":"rho first"}]}`,
		`{"uuid":"m2","sender":"assistant","content":[{"type":"text","text":"Rho done."}]}`)
	code, stdout, notes = run(export, "-o", "-")
	found, _ := filepath.Glob(filepath.Join(w.root, "claude", "pipefall", "state", claude.ProjectKey(w.exports), "*_transcript_all.md"))
	if code != 0 || len(found) != 1 || !strings.Contains(stdout, "`"+found[0]+"`") {
		t.Errorf("an export's whole record: exit %d, %v; %s", code, found, notes)
	}
}

// compacted writes a made-up main session that compacted times times, each
// summary several lines long, and gives its log.
func compacted(w *world, times int) string {
	_, dir := w.sessions("repo")
	src := filepath.Join(dir, "1e1e1e1e-0000-4000-8000-000000000000.jsonl")
	var records []string
	n, parent := 0, ""
	add := func(fields string, root bool) {
		n++
		p := `"parentUuid":null`
		if parent != "" && !root {
			p = `"parentUuid":"` + parent + `"`
		}
		uuid := fmt.Sprintf("r%03d", n)
		at := base.Add(time.Duration(n) * time.Minute).Format("2006-01-02T15:04:05Z")
		records = append(records, `{"uuid":"`+uuid+`",`+p+`,"timestamp":"`+at+`","cwd":"/repo",`+fields+`}`)
		parent = uuid
	}
	turn := func(k int) {
		add(`"type":"user","message":{"role":"user","content":`+quote(fmt.Sprintf("Step %d, please.", k))+`}`, false)
		add(`"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":`+quote(fmt.Sprintf("Step %d is done.", k))+`}]}`, false)
	}
	for k := range times {
		turn(k)
		add(`"type":"system","subtype":"compact_boundary","content":"Conversation compacted","logicalParentUuid":"`+parent+`","compactMetadata":{"trigger":"manual","preTokens":1000}`, true)
		var summary []string
		for i := range 8 {
			summary = append(summary, fmt.Sprintf("%d. Made-up point %d of compaction %d.", i+1, i+1, k+1))
		}
		add(`"type":"user","isCompactSummary":true,"message":{"role":"user","content":`+
			quote("This session is being continued from a previous conversation that ran out of context. Summary:\n"+strings.Join(summary, "\n"))+`}`, false)
	}
	turn(times)
	w.log(src, 0, 0, records...)
	return src
}

// TestTheCapCountsTheSessionsNotThePreamble: --cap brings the sessions to
// around N lines; the preamble and its note in front of them don't count. With
// --last saying how many sessions go in, the summaries alone make the size.
func TestTheCapCountsTheSessionsNotThePreamble(t *testing.T) {
	w := newWorld(t)
	src := compacted(w, 4)
	render := func(cap int) (string, string) {
		t.Helper()
		doc := filepath.Join(w.root, fmt.Sprintf("cap-%d.md", cap))
		code, _, notes := run(src, "--last", "1", "--cap", strconv.Itoa(cap), "-o", doc)
		if code != 0 {
			t.Fatalf("--cap %d: exit %d: %s", cap, code, notes)
		}
		data, err := os.ReadFile(doc)
		if err != nil {
			t.Fatal(err)
		}
		return string(data), notes
	}
	whole, _ := render(0)
	at := strings.Index(whole, "\n# Session: ")
	if at < 0 || strings.Count(whole, "Made-up point 1 of compaction") != 4 {
		t.Fatalf("the made-up document has no session or not its four summaries")
	}
	body := len(strings.Split(strings.TrimSuffix(whole[at+1:], "\n"), "\n"))
	preamble := len(strings.Split(whole[:at], "\n"))
	if preamble < 40 {
		t.Fatalf("the preamble is %d lines", preamble)
	}
	if doc, notes := render(body + 1); doc != whole || strings.Contains(notes, "left out") {
		t.Errorf("--cap %d left summaries out of a %d-line body, counting the %d lines before it", body+1, body, preamble)
	}
	if doc, notes := render(5); !strings.Contains(notes, "older summaries to bring the document to around 5 lines") || strings.Count(doc, "Made-up point 1 of compaction") >= 4 {
		t.Errorf("--cap 5 left nothing out: %s", notes)
	}
}

// TestTheDocumentIsWrittenWithLineFeeds: every line of the document and the
// whole record ends in a line feed alone, on every system.
func TestTheDocumentIsWrittenWithLineFeeds(t *testing.T) {
	w := newWorld(t)
	src := compacted(w, 2)
	out := filepath.Join(w.root, "out") + string(filepath.Separator)
	if code, _, notes := run(src, "-o", out); code != 0 {
		t.Fatalf("exit %d: %s", code, notes)
	}
	found, _ := filepath.Glob(filepath.Join(out, "*.md"))
	if len(found) != 2 {
		t.Fatalf("%d files written", len(found))
	}
	for _, f := range found {
		data, _ := os.ReadFile(f)
		if strings.Contains(string(data), "\r") || strings.Count(string(data), "\n") < 50 {
			t.Errorf("%s: %d line feeds, carriage returns %v", filepath.Base(f), strings.Count(string(data), "\n"), strings.Contains(string(data), "\r"))
		}
	}
}
