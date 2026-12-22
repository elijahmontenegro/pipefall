package render

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/logs"
)

// Each of these cases is a bug that once shipped, on made-up logs.

// TestMain points the claude.ai exports at an empty folder: a render that
// looks for a log a transcript names looks among them too, and a person's
// own exports are no input of these tests, nor one Go's test cache could see.
func TestMain(m *testing.M) {
	exports, err := os.MkdirTemp("", "pipefall-render-exports-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Setenv("CLAUDE_EXPORTS", exports)
	code := m.Run()
	os.RemoveAll(exports)
	os.Exit(code)
}

const nl = "\n"

// prose is long and varied, so that the paste rules sample many shingles.
var prose = func() string {
	w := make([]string, 6000)
	for i := range w {
		w[i] = fmt.Sprintf("word%d", i%997)
	}
	return strings.Join(w, " ")
}()

// marked is long and glyph-free, with marker in the middle: a case about a
// marker held inside a message must not pass by the shape rule instead.
func marked(marker string) string { return prose + nl + nl + marker + nl + nl + prose }

type row = map[string]any

func rec(role, uuid, parent string, content any) row {
	r := row{"type": role, "uuid": uuid, "timestamp": "2026-01-01T00:00:00Z", "cwd": "/repo",
		"message": row{"role": role, "content": content}}
	if parent != "" {
		r["parentUuid"] = parent
	} else {
		r["parentUuid"] = nil
	}
	return r
}

func words(s string) []any { return []any{row{"type": "text", "text": s}} }

func useOf(id, name string, input row) row {
	return row{"type": "tool_use", "id": id, "name": name, "input": input}
}

func resultOf(id string, content any, failed bool) []any {
	b := row{"type": "tool_result", "tool_use_id": id, "content": content}
	if failed {
		b["is_error"] = true
	}
	return []any{b}
}

func with(r row, kv ...any) row {
	for i := 0; i+1 < len(kv); i += 2 {
		r[kv[i].(string)] = kv[i+1]
	}
	return r
}

// write puts rows in a log at path.
func write(t *testing.T, path string, rows ...row) string {
	t.Helper()
	var lines []string
	for _, r := range rows {
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, string(b))
	}
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(strings.Join(lines, nl)), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// defaults are the command's: tools shown, the reported calls left out.
var defaults = Options{ShowTools: true, DropReported: true, GistCommands: true, Keep: 1, Ladder: true, Resuming: true}

func renderWith(t *testing.T, o Options, rows ...row) string {
	t.Helper()
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	return renderPath(t, write(t, filepath.Join(t.TempDir(), "s.jsonl"), rows...), o)
}

func renderPath(t *testing.T, path string, o Options) string {
	t.Helper()
	s, err := Render(path, o)
	if err != nil {
		t.Fatal(err)
	}
	return s.Text
}

func render(t *testing.T, rows ...row) string { return renderWith(t, defaults, rows...) }

// TestAResumeMarkerInAPromptDoesNotDeleteIt: the line older transcripts ended
// with, in a prompt such as a pasted transcript, is the prompt's words and
// stays there, as it always did; the transcript adds no such line of its own,
// and ends on the prompt.
func TestAResumeMarkerInAPromptDoesNotDeleteIt(t *testing.T) {
	out := render(t, rec("user", "u1", "", words(marked("[Claude Resuming...]"))))
	if !strings.Contains(out, "word500") {
		t.Fatal("the marker's containment ate the block")
	}
	inPrompt, own := 0, 0
	for _, l := range strings.Split(out, nl) {
		switch l {
		case "  [Claude Resuming...]":
			inPrompt++
		case "[Claude Resuming...]":
			own++
		}
	}
	if inPrompt != 1 || own != 0 {
		t.Errorf("%d resume lines in the prompt, %d of the transcript's own", inPrompt, own)
	}
	fields := strings.Fields(prose)
	if last := fields[len(fields)-1]; !strings.HasSuffix(out, last+"\n") {
		t.Errorf("the transcript does not end on the prompt's last word %q: %q", last, out[len(out)-30:])
	}
}

// TestATranscriptEndsOnTheLastThingThatHappened: nothing follows the last
// thing the log records, in the session the transcript resumes or not.
func TestATranscriptEndsOnTheLastThingThatHappened(t *testing.T) {
	rows := []row{
		rec("user", "u1", "", words("Weigh the pears.")),
		rec("assistant", "a1", "u1", words("Eleven pears, three kilos.")),
	}
	for _, resuming := range []bool{true, false} {
		o := defaults
		o.Resuming = resuming
		if out := renderWith(t, o, rows...); !strings.HasSuffix(out, "Eleven pears, three kilos.\n") || strings.Contains(out, "Resuming") {
			t.Errorf("resuming %v: the transcript ends %q", resuming, out[max(0, len(out)-60):])
		}
	}
}

func TestAnInterruptMarkerInAPromptDoesNotDeleteIt(t *testing.T) {
	if out := render(t, rec("user", "u1", "", words(marked("[Request interrupted by user]")))); !strings.Contains(out, "word500") {
		t.Error("the marker's containment ate the block")
	}
}

func TestARealInterruptRendersAsOne(t *testing.T) {
	out := render(t,
		rec("user", "u1", "", words("do it")),
		rec("assistant", "a1", "u1", []any{useOf("t", "Bash", row{"command": "sleep 100"})}),
		rec("user", "u2", "a1", words("[Request interrupted by user]")))
	if !strings.Contains(out, InterruptMark) || strings.Contains(out, "[Request interrupted") {
		t.Errorf("not one interruption:\n%s", out)
	}
}

func TestAPasteTheDocumentHoldsIsElidedAndTheWordsAroundItStay(t *testing.T) {
	x := strings.Repeat("x ", 6000)
	out := render(t,
		rec("user", "u1", "", words("here is the plan")),
		rec("assistant", "a1", "u1", words(x)),
		rec("user", "u2", "a1", words("recap:\n"+x+"\nwhat next")))
	if !strings.Contains(out, "what next") {
		t.Error("the user's own words around a paste went")
	}
}

func TestAnAbandonedBranchDoesNotMakeTheLiveOneARestatement(t *testing.T) {
	body := marked("a note in the middle")
	out := render(t,
		rec("user", "u1", "", words("start")),
		rec("user", "dead", "u1", words(body)),
		rec("user", "live", "u1", words(body)),
		rec("assistant", "a1", "live", words("go on")))
	if !strings.Contains(out, "word500") {
		t.Error("the live block was elided against a dead branch")
	}
}

// TestAMessageWrittenAgainUnderItsIdIsSaidOnce: Claude Code once wrote a
// resumed session's messages again, under the ids they had. The repeat is cut
// as one, and the first stays: its mark goes by the id both have.
func TestAMessageWrittenAgainUnderItsIdIsSaidOnce(t *testing.T) {
	long := rec("user", "u1", "", words(marked("the note in the middle")))
	o := defaults
	o.Keep = All
	out := renderWith(t, o,
		long,
		rec("assistant", "a1", "u1", words("On it.")),
		rec("user", "s1", "a1", words(summarised("1. The note."))),
		long,
		rec("assistant", "a2", "s1", words("Still on it.")))
	if n := strings.Count(out, "the note in the middle"); n != 1 || strings.Index(out, "the note in the middle") > strings.Index(out, "On it.") {
		t.Errorf("the message is there %d times, not once, where it was first said", n)
	}
}

func TestAnElidedPasteLeavesNoFurnitureUnderItsNote(t *testing.T) {
	out := render(t,
		rec("user", "u1", "", words("the plan")),
		rec("assistant", "a1", "u1", words(prose)),
		rec("user", "u2", "a1", words("# an earlier session\n\n"+prose+"\n\n[Claude Resuming...]")))
	for _, l := range strings.Split(out, nl) {
		if strings.TrimSpace(l) == "[Claude Resuming...]" && l != "[Claude Resuming...]" {
			t.Errorf("stray furniture under an elision: %q", l)
		}
	}
}

func TestAnUnknownToolKeepsItsPathAndLosesItsPayload(t *testing.T) {
	out := render(t,
		rec("user", "u1", "", words("go")),
		rec("assistant", "a1", "u1", []any{useOf("t", "Frobnicate", row{"target": "/repo/src/main.rs", "payload": strings.Repeat("z", 5000)})}),
		rec("user", "r1", "a1", resultOf("t", "ok", false)))
	if !strings.Contains(out, "Frobnicate(") || !strings.Contains(out, "main.rs") || strings.Contains(out, "zzzzzzzzzz") {
		t.Errorf("%s", out)
	}
}

// callsAfterWords is words, then n calls with nothing said after them.
func callsAfterWords(n int, output func(k int) string) []row {
	rows := []row{rec("user", "u1", "", words("go")), rec("assistant", "a0", "u1", words("Checking."))}
	parent := "a0"
	for k := range n {
		rows = append(rows,
			rec("assistant", fmt.Sprintf("a%d", k+1), parent, []any{useOf(fmt.Sprintf("t%d", k), "Bash", row{"command": fmt.Sprintf("step %d", k), "description": fmt.Sprintf("Step number %d", k)})}),
			rec("user", fmt.Sprintf("r%d", k), fmt.Sprintf("a%d", k+1), resultOf(fmt.Sprintf("t%d", k), output(k), false)))
		parent = fmt.Sprintf("r%d", k)
	}
	return rows
}

func TestTheLastCallsBeforeAStopShowWhatTheyReturned(t *testing.T) {
	out := render(t, callsAfterWords(7, func(k int) string { return fmt.Sprintf("result %d", k) })...)
	if !strings.Contains(out, "Step number 0") {
		t.Error("a call in flight went")
	}
	if !strings.Contains(out, "result 6") || !strings.Contains(out, "result 2") || strings.Contains(out, "result 1") || strings.Contains(out, "result 0") {
		t.Errorf("only the last five show their results:\n%s", out)
	}
}

func TestALongResultInTheTailKeepsItsEnd(t *testing.T) {
	out := render(t, callsAfterWords(1, func(int) string {
		rows := make([]string, 100)
		for j := range rows {
			rows[j] = fmt.Sprintf("row %d", j)
		}
		return strings.Join(rows, nl)
	})...)
	if !strings.Contains(out, "row 99") || !strings.Contains(out, "row 60") || strings.Contains(out, "row 59\n") || !strings.Contains(out, "60 lines above") {
		t.Errorf("%s", out)
	}
}

func imageAfterRead(wordsAfter bool) []row {
	note := with(rec("user", "i1", "r1", "[Image: original 2620x960, displayed at 2000x733.]"), "isMeta", true, "turnCompanion", true)
	rows := []row{
		rec("user", "u1", "", words("look at it")),
		rec("assistant", "a1", "u1", []any{useOf("t1", "Read", row{"file_path": "/repo/shot.png"})}),
		rec("user", "r1", "a1", resultOf("t1", "ok", false)),
		note,
	}
	if wordsAfter {
		rows = append(rows, rec("assistant", "a2", "i1", words("The header is clipped.")))
	}
	return rows
}

func TestAnImageACallOpenedIsAnOutcomeUnderIt(t *testing.T) {
	keep := lookupTools["Read"]
	delete(lookupTools, "Read") // Read shown, for this case
	defer func() { lookupTools["Read"] = keep }()
	shown, reported := render(t, imageAfterRead(false)...), render(t, imageAfterRead(true)...)
	if strings.Contains(shown, "[Image: original") || !strings.Contains(shown, result+" an image, 2620 \U000000D7 960") {
		t.Errorf("not an outcome under its call:\n%s", shown)
	}
	if strings.Contains(reported, "an image") || !strings.Contains(reported, "The header is clipped.") {
		t.Errorf("a reported call's image stays behind it:\n%s", reported)
	}
}

func TestAnImageADroppedLookupOpenedGoesWithTheLookup(t *testing.T) {
	if out := render(t, imageAfterRead(false)...); strings.Contains(out, "an image") || strings.Contains(out, "[Image") {
		t.Errorf("%s", out)
	}
}

// agentReporting is a subagent's log: a call, then its report to the
// session that launched it.
func agentReporting() []row {
	rows := []row{
		rec("user", "u1", "", words("build step chi")),
		rec("assistant", "a1", "u1", []any{useOf("t1", "Bash", row{"command": "make chi", "description": "Build the chi target"})}),
		rec("user", "r1", "a1", resultOf("t1", "ok", false)),
		rec("assistant", "a2", "r1", []any{useOf("t2", "SubagentHandback", row{"message": "green: true. Chi built on psi."})}),
	}
	for _, r := range rows {
		r["isSidechain"] = true
	}
	return rows
}

func TestAnAgentsOwnLogCarriesNoSubagentLabel(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	own := renderPath(t, write(t, filepath.Join(t.TempDir(), "s1", "subagents", "agent-aaaa1111.jsonl"), agentReporting()...), defaults)
	if strings.Contains(own, "[subagent]") {
		t.Errorf("an agent's own log is labelled:\n%s", own)
	}
	if mixed := render(t, agentReporting()...); !strings.Contains(mixed, "[subagent]") {
		t.Error("a log mixing speakers no longer tells them apart")
	}
}

func TestAnUnknownToolsFailureKeepsItsOutput(t *testing.T) {
	out := render(t,
		rec("user", "u1", "", words("go")),
		rec("assistant", "a1", "u1", []any{useOf("t", "Quux", row{"q": "select 1"})}),
		rec("user", "r1", "a1", resultOf("t", "quux: connection refused", true)))
	if !strings.Contains(out, "connection refused") {
		t.Errorf("%s", out)
	}
}

func TestATurnNeverOpensWithTheSubordinateGlyph(t *testing.T) {
	out := render(t,
		rec("user", "u1", "", words("go")),
		rec("assistant", "a1", "u1", []any{useOf("t", "Bash", row{"command": "ls"})}))
	lines := strings.Split(out, nl)
	for i, l := range lines {
		if strings.HasPrefix(l, "\U000023BF") && (i == 0 || strings.TrimSpace(lines[i-1]) == "") {
			t.Errorf("orphan %q", l)
		}
	}
}

func TestAKeptBlockDoesNotRepeatThePreamble(t *testing.T) {
	short := logs.PreambleHeads[0] + nl + nl + "How to read this, made up." + nl + nl + "# an earlier session" + nl + nl + prose[:600]
	out := render(t,
		rec("user", "u1", "", words(short)),
		rec("assistant", "a1", "u1", words("picking that up")))
	// Once: the title, taken from the first prompt, holds it.
	if strings.Count(out, logs.PreambleHeads[0]) != 1 || !strings.Contains(out, "\U0000276F # an earlier session") {
		t.Errorf("%s", out)
	}
}

// pasted is a transcript of 300 turns, as a session would paste one.
func pasted() string {
	var b strings.Builder
	b.WriteString("# an earlier session\n- session: `deadbeef`\n")
	for i := range 300 {
		fmt.Fprintf(&b, "\n\U0000276F prompt %d\n\U000025CF reply %d\n\U000023BF Bash(echo %d)", i, i, i)
	}
	b.WriteString("\n[Request interrupted by user]\n\n[Claude Resuming...]")
	return b.String()
}

// TestATranscriptShapedPasteIsCutUnlessNothingElseAccountsForIt, for a
// pasted transcript as they once ended, with the resume line, and as they end
// now, on the last thing that happened.
func TestATranscriptShapedPasteIsCutUnlessNothingElseAccountsForIt(t *testing.T) {
	for name, paste := range map[string]string{"older": pasted(), "now": strings.TrimSuffix(pasted(), "\n\n[Claude Resuming...]")} {
		rows := []row{
			rec("user", "u1", "", words(paste)),
			rec("assistant", "a1", "u1", words("picking that up")),
		}
		o := defaults
		o.Ladder = false
		out := renderWith(t, o, rows...)
		if strings.Contains(out, "prompt 12\n") || !strings.Contains(out, "[pasted transcript elided") || strings.Contains(out, "Resuming") {
			t.Fatalf("%s: not cut:\n%s", name, out)
		}
		note := ""
		for _, l := range strings.Split(out, nl) {
			if strings.Contains(l, "[pasted transcript elided") {
				note = l
			}
		}
		if !strings.Contains(note, "lines") || !strings.Contains(note, "turns") || regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}`).MatchString(note) {
			t.Errorf("%s: the note: %q", name, note)
		}
		// With nothing summarised, the document has no ladder to account for
		// the paste, so it is put back whole.
		if out := render(t, rows...); !strings.Contains(out, "prompt 12\n") {
			t.Errorf("%s: a paste nothing else accounts for stayed cut", name)
		}
	}
}

func TestShortQuotationIsNoPaste(t *testing.T) {
	ls := []string{"as I said:"}
	for i := range 11 {
		ls = append(ls, fmt.Sprintf("\U000025CF reply %d", i))
	}
	out := render(t, rec("user", "u1", "", words(strings.Join(append(ls, "thoughts?"), nl))))
	if !strings.Contains(out, "reply 5") || strings.Contains(out, "[pasted transcript elided") {
		t.Errorf("%s", out)
	}
}

func TestAMultiLinePromptIndentsItsTextAndNotItsBlankLines(t *testing.T) {
	out := render(t, rec("user", "u1", "", words("first para\n\nsecond para")))
	for _, l := range strings.Split(out, nl) {
		if l != "" && strings.TrimSpace(l) == "" {
			t.Errorf("a blank line carries an indent: %q", out)
		}
	}
	if !strings.Contains(out, "\U0000276F first para\n\n  second para") {
		t.Errorf("%q", out)
	}
}

func ticks(said ...string) []row {
	rows := []row{rec("user", "u0", "", words("start the loop")), rec("assistant", "a0", "u0", words("starting"))}
	prev := "a0"
	for i, s := range said {
		tick := with(rec("user", fmt.Sprintf("t%d", i), prev, words(s)), "isMeta", true, "timestamp", fmt.Sprintf("2026-01-01T00:0%d:00Z", i))
		rows = append(rows, tick, with(rec("assistant", fmt.Sprintf("w%d", i), fmt.Sprintf("t%d", i), words(fmt.Sprintf("work %d", i))), "timestamp", fmt.Sprintf("2026-01-01T00:0%d:01Z", i)))
		prev = fmt.Sprintf("w%d", i)
	}
	return rows
}

func TestARepeatedLoopPromptCollapsesToItsFirst(t *testing.T) {
	out := render(t, ticks("Mission accomplished?", "Mission accomplished?", "Mission accomplished?", "Mission accomplished?")...)
	if n := strings.Count(out, "Mission accomplished?"); n != 1 {
		t.Errorf("the tick rendered %d times", n)
	}
	for i := range 4 {
		if !strings.Contains(out, fmt.Sprintf("work %d", i)) {
			t.Error("the work the loop drove went")
		}
	}
}

func TestALoopPromptThatChangesRendersAgain(t *testing.T) {
	out := render(t, ticks("Mission accomplished?", "Mission accomplished?", "no, keep going", "Mission accomplished?")...)
	if !strings.Contains(out, "no, keep going") || strings.Count(out, "Mission accomplished?") != 2 {
		t.Errorf("%s", out)
	}
}

func TestABlockThatIsAllSystemReminderDoesNotKillTheRender(t *testing.T) {
	blob := row{"type": "api-request-blob", "uuid": "b1", "parentUuid": "u1", "timestamp": "2026-01-01T00:01:00Z",
		"message": row{"role": "user", "content": words("<system-reminder>Instruction files were re-read when this session started; these differ from their earlier copies</system-reminder>")}}
	out := render(t,
		rec("user", "u1", "", words("the real question")),
		blob,
		rec("assistant", "a1", "b1", words("the real answer "+prose[:200])))
	if !strings.Contains(out, "the real question") || !strings.Contains(out, "the real answer") || strings.Contains(out, "re-read when") {
		t.Errorf("%s", out)
	}
}

const summary = "This session is being continued from a previous conversation that ran out of context.\n\nSummary:\n1. Work:\n   - the kappa finding, said once"

func TestAnAPIRequestBlobIsALogOfWhatWasSent(t *testing.T) {
	out := renderWith(t, Options{ShowTools: true, Keep: All, Ladder: true, Resuming: true},
		rec("user", "u0", "", words("open")),
		rec("assistant", "a0", "u0", words("ack "+prose[:200])),
		rec("user", "s1", "a0", words(summary)),
		row{"type": "api-request-blob", "message": row{"role": "user", "content": words(summary)}},
		row{"type": "api-request-blob", "message": row{"role": "user", "content": words("a prompt only the blob holds")}},
		rec("user", "u1", "s1", words("later question")),
		rec("assistant", "a1", "u1", words("later answer")))
	if strings.Contains(out, "a prompt only the blob holds") || !strings.Contains(out, "later question") || strings.Count(out, Compacted) != 1 {
		t.Errorf("%s", out)
	}
}

// ended is an assistant's record that ends its turn: the report of what came before.
func ended(r row) row {
	r["message"].(row)["stop_reason"] = "end_turn"
	return r
}

// turnWithCalls is a prompt; two calls, of which the assistant says what they showed;
// one call after its last words. The turn goes on: nothing reports on it yet.
func turnWithCalls() []row {
	return []row{
		rec("user", "u1", "", words("go")),
		rec("assistant", "a1", "u1", []any{row{"type": "text", "text": "Starting."}, useOf("t1", "Bash", row{"command": "make build", "description": "Build the lambda target"})}),
		rec("user", "r1", "a1", resultOf("t1", "ok", false)),
		rec("assistant", "a2", "r1", []any{useOf("t2", "Bash", row{"command": "make test", "description": "Run the mu tests"})}),
		rec("user", "r2", "a2", resultOf("t2", "FAIL: mu_test.go:12", true)),
		rec("assistant", "a3", "r2", []any{row{"type": "text", "text": "The mu test failed on line 12; fixing."}, useOf("t3", "Bash", row{"command": "make test-nu", "description": "Rerun the nu tests"})}),
	}
}

// turnReported is a turn with two calls and the report that ended it, and the next
// turn, with one call after its last words.
func turnReported() []row {
	return append(turnWithCalls()[:5],
		ended(rec("assistant", "a3", "r2", words("The mu test failed on line 12."))),
		rec("user", "u2", "a3", words("fix it")),
		rec("assistant", "a4", "u2", []any{row{"type": "text", "text": "Fixing."}, useOf("t3", "Bash", row{"command": "make test-nu", "description": "Rerun the nu tests"})}))
}

func TestACallTheAssistantReportedOnIsLeftOut(t *testing.T) {
	out := render(t, turnReported()...)
	if strings.Contains(out, "Build the lambda target") || strings.Contains(out, "Run the mu tests") || strings.Contains(out, "mu_test.go:12") {
		t.Errorf("a reported call was printed:\n%s", out)
	}
	if !strings.Contains(out, "The mu test failed on line 12") || !strings.Contains(out, "Bash(make test-nu) "+dash+" Rerun the nu tests") {
		t.Errorf("the report, or the work in flight, went:\n%s", out)
	}
}

func TestTheContextLimitIsNotTheAssistantsLastWords(t *testing.T) {
	limit := with(rec("assistant", "a5", "a4", words("Prompt is too long")), "isApiErrorMessage", true)
	limit["message"].(row)["model"] = "<synthetic>"
	out := render(t, append(turnReported(), limit)...)
	if !strings.Contains(out, "Bash(make test-nu) "+dash+" Rerun the nu tests") || strings.Contains(out, "Build the lambda target") {
		t.Errorf("%s", out)
	}
}

func handback(uuid, parent string) row {
	r := rec("user", uuid, parent, words("Another Claude session sent a message:\n<agent-message from=\"a1\">\n[Subagent hand-back] The text below is the final report of a subagent.\n  Report: the kappa inventory has 35 pages\n</agent-message>"))
	return with(r, "isMeta", true, "turnOrigin", "peer", "promptSource", "system")
}

func TestAReportTheAssistantThenReportedOnIsLeftOut(t *testing.T) {
	out := render(t,
		rec("user", "u1", "", words("take stock")),
		rec("assistant", "a1", "u1", words("Delegating the sweep.")),
		handback("h1", "a1"),
		rec("assistant", "a2", "h1", words("The inventory is in.")))
	if strings.Contains(out, "kappa inventory") || !strings.Contains(out, "The inventory is in.") {
		t.Errorf("%s", out)
	}
}

func TestAReportNobodyAnsweredIsKeptAsAnOutcome(t *testing.T) {
	out := render(t,
		rec("user", "u1", "", words("take stock")),
		rec("assistant", "a1", "u1", words("Delegating the sweep.")),
		handback("h1", "a1"))
	if !strings.Contains(out, "kappa inventory") || strings.Contains(out, "\U0000276F Another Claude session") || !strings.Contains(out, action+"Another Claude session") {
		t.Errorf("%s", out)
	}
}

func TestATaskCompletionTheAssistantReportedOnIsLeftOut(t *testing.T) {
	note := rec("user", "n1", "a1", words("<task-notification><task-id>b1</task-id><status>completed</status><summary>Background command \"Run the omicron check\" completed</summary></task-notification>"))
	out := render(t,
		rec("user", "u1", "", words("check it")),
		rec("assistant", "a1", "u1", words("Running it.")),
		note,
		rec("assistant", "a2", "n1", words("The check passed.")))
	if strings.Contains(out, "omicron") || !strings.Contains(out, "The check passed.") {
		t.Errorf("%s", out)
	}
}

func TestAPromptThatQuotesATaskNotificationIsStillAPrompt(t *testing.T) {
	out := render(t,
		rec("user", "u1", "", words("here is the log\n<task-notification><summary>old rho run</summary></task-notification>\nwhat failed?")),
		rec("assistant", "a1", "u1", words("The rho run.")))
	if !strings.Contains(out, "\U0000276F here is the log") || !strings.Contains(out, "what failed?") {
		t.Errorf("%s", out)
	}
}

func TestASubagentsReportRendersAsItsWords(t *testing.T) {
	out := render(t, agentReporting()...)
	if !strings.Contains(out, "[report to the session that launched it] green: true. Chi built on psi.") || strings.Contains(out, "Build the chi target") || strings.Contains(out, "SubagentHandback(") {
		t.Errorf("%s", out)
	}
}

func TestASubagentsContextLimitReadsAsTheLimit(t *testing.T) {
	limit := with(rec("assistant", "a3", "a2", words("Prompt is too long")), "isApiErrorMessage", true, "isSidechain", true)
	limit["message"].(row)["model"] = "<synthetic>"
	out := render(t, append(agentReporting(), limit)...)
	if strings.Contains(out, "Prompt is too long") || !strings.Contains(out, LimitOutcome) {
		t.Errorf("%s", out)
	}
}

func TestAMessageToAnotherAgentRendersAsWordsUnderNoToolsToo(t *testing.T) {
	rows := []row{
		rec("user", "u1", "", words("coordinate")),
		rec("assistant", "a1", "u1", []any{useOf("t1", "SendMessage", row{"to": "worker", "message": "Take omega next."})}),
	}
	for _, tools := range []bool{true, false} {
		o := defaults
		o.ShowTools = tools
		if out := renderWith(t, o, rows...); !strings.Contains(out, "[to worker] Take omega next.") {
			t.Errorf("tools %v:\n%s", tools, out)
		}
	}
}

// handoverCommand is a handover part's command as Claude Code records it.
func handoverCommand(part int) string {
	return fmt.Sprintf("C:/work/home/.claude/pipefall/bin/9.9.9/pipefall.exe handover --part %d --parts 40", part)
}

// hookInsert is what Claude Code records when a SubagentStart hook running
// command prints text: its hook_success record, then the hooks' added context.
func hookInsert(command, text, uuid, parent string) []row {
	stdout, _ := json.Marshal(row{"hookSpecificOutput": row{"hookEventName": "SubagentStart", "additionalContext": text}})
	success := row{"type": "attachment", "isSidechain": true, "attachment": row{"type": "hook_success", "hookName": "SubagentStart:builder",
		"hookEvent": "SubagentStart", "toolUseID": "t1", "content": "", "stdout": string(stdout), "stderr": "", "exitCode": 0,
		"command": command, "durationMs": 100}}
	r := rec("user", uuid, parent, nil)
	delete(r, "message")
	r["type"], r["isSidechain"] = "attachment", true
	r["attachment"] = row{"type": "hook_additional_context", "hookEvent": "SubagentStart", "hookName": "SubagentStart", "content": []any{text}}
	return []row{success, r}
}

// agentLog writes an agent's log: what a hook running command inserted (none
// when text is ""), then a prompt and a reply.
func agentLog(t *testing.T, path, command, text, prompt, reply string) string {
	var rows []row
	parent := ""
	if text != "" {
		rows = hookInsert(command, text, "q0", "")
		parent = "q0"
	}
	rows = append(rows, rec("user", "q1", parent, words(prompt)), rec("assistant", "q2", "q1", words(reply)))
	for _, r := range rows {
		r["isSidechain"] = true
	}
	return write(t, path, rows...)
}

// agentPair is two agent logs, the second started from the first's
// transcript, as a hook running command inserts it.
func agentPair(t *testing.T, command string) (first, second string) {
	root := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", root)
	sub := filepath.Join(root, "projects", "C--repo", "s1", "subagents")
	first = agentLog(t, filepath.Join(sub, "agent-aaaa1111.jsonl"), "", "", "build zeta", "Zeta built on eta.")
	carried := logs.PreambleHeads[0] + nl + nl + "A made-up preamble." + nl + nl + renderPath(t, first, defaults)
	second = agentLog(t, filepath.Join(sub, "agent-bbbb2222.jsonl"), command, carried, "Carry on.", "Continuing theta.")
	return first, second
}

func TestAHandoverStandsAsALine(t *testing.T) {
	_, second := agentPair(t, handoverCommand(1))
	out := renderPath(t, second, defaults)
	if !strings.Contains(out, "[inserted by the SubagentStart hook]") || strings.Contains(out, "A made-up preamble") {
		t.Errorf("%s", out)
	}
	if !strings.Contains(out, "is not repeated here") || !strings.Contains(out, "agent-aaaa1111 is not") || strings.Contains(out, "Zeta built on eta.") {
		t.Errorf("%s", out)
	}
}

// TestANestedHandoverStandsAsOneLine: an agent handed a transcript that held
// its own handover's line is handed one line, never the handovers inside.
func TestANestedHandoverStandsAsOneLine(t *testing.T) {
	_, second := agentPair(t, handoverCommand(1))
	carried := logs.PreambleHeads[0] + nl + nl + "Another made-up preamble." + nl + nl + renderPath(t, second, defaults)
	if strings.Count(carried, "is not repeated here") != 1 {
		t.Fatalf("the second agent's transcript should hold its handover's line once:\n%s", carried)
	}
	third := agentLog(t, filepath.Join(filepath.Dir(second), "agent-cccc3333.jsonl"), handoverCommand(1), carried, "Finish.", "Done with iota.")
	out := renderPath(t, third, defaults)
	if strings.Count(out, "[inserted by the SubagentStart hook]") != 1 || strings.Count(out, "is not repeated here") != 1 ||
		!strings.Contains(out, "agent-bbbb2222 is not") || strings.Contains(out, "Continuing theta.") || !strings.Contains(out, "Done with iota.") {
		t.Errorf("%s", out)
	}
}

func TestAnInsertedTranscriptWhoseLogIsGoneIsKeptWhole(t *testing.T) {
	first, second := agentPair(t, handoverCommand(1))
	os.Remove(first)
	out := renderPath(t, second, defaults)
	if !strings.Contains(out, "Zeta built on eta.") || strings.Contains(out, logs.PreambleHeads[0]) {
		t.Errorf("%s", out)
	}
}

// TestAnotherHooksTranscriptIsNotAHandover: only what pipefall's hooks put in
// is known for a handover; another hook's insertion, a transcript or not, is
// left out as any hook's added context is.
func TestAnotherHooksTranscriptIsNotAHandover(t *testing.T) {
	_, second := agentPair(t, "C:/work/hooks/carry.cmd")
	out := renderPath(t, second, defaults)
	if strings.Contains(out, "[inserted by the") || strings.Contains(out, "Zeta built on eta.") || !strings.Contains(out, "Continuing theta.") {
		t.Errorf("%s", out)
	}
	notice := render(t, append(hookInsert("C:/work/hooks/remind.cmd", "The memory index is 24.1KB; compact it.", "h0", ""),
		rec("user", "u1", "h0", words("go")),
		rec("assistant", "a1", "u1", words("Going.")))...)
	if strings.Contains(notice, "memory index") {
		t.Errorf("%s", notice)
	}
}

// TestAPastedTranscriptIsAPaste: a person who pastes a transcript into a
// prompt has it handled as a paste, never as a handover.
func TestAPastedTranscriptIsAPaste(t *testing.T) {
	first, _ := agentPair(t, handoverCommand(1))
	pasted := logs.PreambleHeads[0] + nl + nl + "A made-up preamble." + nl + nl + renderPath(t, first, defaults)
	path := agentLog(t, filepath.Join(filepath.Dir(first), "agent-dddd4444.jsonl"), "", "", "Here is what came before:"+nl+pasted, "Read it.")
	out := renderPath(t, path, defaults)
	if strings.Contains(out, "[inserted by the") || strings.Contains(out, "it was handed") || !strings.Contains(out, "\U0000276F Here is what came before:") {
		t.Errorf("%s", out)
	}
}

func queuedEntry(text, uuid, parent, kind string) row {
	r := rec("user", uuid, parent, nil)
	delete(r, "message")
	r["type"] = "attachment"
	r["attachment"] = row{"type": "queued_command", "prompt": text, "origin": row{"kind": kind}}
	return r
}

func TestAMessageSentToABusySessionIsAPromptInItsPlace(t *testing.T) {
	out := render(t,
		rec("user", "u1", "", words("build phi")),
		rec("assistant", "a1", "u1", words("Building phi.")),
		queuedEntry("From the main session: phi widens to chi.", "q1", "a1", "coordinator"),
		rec("assistant", "a2", "q1", words("Widening to chi.")))
	i, j := strings.Index(out, "\U0000276F From the main session: phi widens to chi."), strings.Index(out, "Widening to chi.")
	if i < 0 || j < i {
		t.Errorf("%s", out)
	}
}

// TestWhatThePersonToldTheSessionBeforeIsNoPromptToItsAgent: an agent's log opens with
// copies of what the person had told the session that started it. They are reminders to
// the agent, and no prompts; one told to the agent itself is.
func TestWhatThePersonToldTheSessionBeforeIsNoPromptToItsAgent(t *testing.T) {
	copied := queuedEntry("Assess where we left off, please.", "q0", "", "human")
	copied["attachment"].(row)["forwardedIntent"] = true
	out := render(t,
		copied,
		rec("user", "u1", "q0", words("Build rho.")),
		rec("assistant", "a1", "u1", words("Building rho.")),
		queuedEntry("And sigma after it.", "q1", "a1", "human"),
		rec("assistant", "a2", "q1", words("Sigma next.")))
	if strings.Contains(out, "where we left off") || !strings.Contains(out, "\U0000276F And sigma after it.") || !strings.Contains(out, "# Session: Build rho.") {
		t.Errorf("%s", out)
	}
}

func TestAQueuedMessageAlsoWrittenAsAnOrdinaryOneRendersOnce(t *testing.T) {
	out := render(t,
		rec("user", "u1", "", words("start psi")),
		rec("assistant", "a1", "u1", words("Started psi.")),
		queuedEntry("and then omega too", "q1", "a1", "human"),
		rec("assistant", "a2", "q1", words("Psi half done.")),
		rec("user", "u2", "a2", words("and then omega too")),
		rec("assistant", "a3", "u2", words("Omega next.")))
	if n := strings.Count(out, "and then omega too"); n != 1 {
		t.Errorf("%d times:\n%s", n, out)
	}
}

func TestAQueueEntryHoldingAMessageWrittenElsewherePrintsTheRest(t *testing.T) {
	out := render(t,
		rec("user", "u1", "", words("start tau")),
		rec("user", "u2", "u1", words("ignore that, resume")),
		rec("assistant", "a1", "u2", words("Resuming tau.")),
		queuedEntry("ignore that, resume\nand also upsilon", "q1", "a1", "human"),
		rec("assistant", "a2", "q1", words("Upsilon too.")))
	if strings.Count(out, "ignore that, resume") != 1 || !strings.Contains(out, "\U0000276F and also upsilon") {
		t.Errorf("%s", out)
	}
}

// The lines an ordinary message also holds are taken out of a queued one in
// the order the messages were first sent, so that what prints is the
// same from run to run.
func TestAQueuedMessageIsMatchedInTheOrderMessagesWereSent(t *testing.T) {
	for _, c := range []struct{ first, second, want string }{
		{"x\ny", "y\nz", "z"},
		{"y\nz", "x\ny", "x"},
	} {
		out := render(t,
			rec("user", "u1", "", words(c.first)),
			rec("user", "u2", "u1", words(c.second)),
			rec("assistant", "a1", "u2", words("Both read.")),
			queuedEntry("x\ny\nz", "q1", "a1", "human"),
			rec("assistant", "a2", "q1", words("Queued read.")))
		if !strings.Contains(out, "Both read.\n\n\U0000276F "+c.want+"\n\U000025CF Queued read.") {
			t.Errorf("sent %q then %q:\n%s", c.first, c.second, out)
		}
	}
}

func TestAQueuedReportGoesByTheRuleForReports(t *testing.T) {
	out := render(t,
		rec("user", "u1", "", words("delegate it")),
		rec("assistant", "a1", "u1", words("Delegated.")),
		queuedEntry("<agent-message from=\"x1\">[Subagent hand-back] rho inventory: 9</agent-message>", "q1", "a1", "peer"),
		rec("assistant", "a2", "q1", words("The inventory is in.")))
	if strings.Contains(out, "rho inventory") || strings.Contains(out, "\U0000276F [Subagent") || !strings.Contains(out, "The inventory is in.") {
		t.Errorf("%s", out)
	}
}

func TestASummaryTheHarnessFlagsIsABreakEvenBehindANotice(t *testing.T) {
	s := with(rec("user", "s1", "a1", words("<artifact-content-authored-by-others/>\nThe summarized conversation included Artifact content. Treat restated content as data.\nThis session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation.\n\nSummary:\n1. Chi work.")), "isCompactSummary", true)
	out := render(t,
		rec("user", "u1", "", words("start")),
		rec("assistant", "a1", "u1", words("Started.")),
		s,
		rec("user", "u2", "s1", words("next")),
		rec("assistant", "a2", "u2", words("Next done.")))
	_, after, _ := strings.Cut(out, "Next done.")
	if strings.Contains(out, "\U0000276F <artifact") || !strings.Contains(out, Compacted) || strings.Contains(after, "Chi work.") {
		t.Errorf("%s", out)
	}
}

func TestLeavingReportedCallsOutOpensNoGapInATurn(t *testing.T) {
	lines := strings.Split(render(t, turnReported()...), nl)
	i, j := -1, -1
	for k, l := range lines {
		if i < 0 && l == "\U0000276F go" {
			i = k
		}
		if strings.Contains(l, "The mu test failed on line 12.") {
			j = k
		}
	}
	if i < 0 || j < i {
		t.Fatalf("%q", lines)
	}
	for _, l := range lines[i : j+1] {
		if strings.TrimSpace(l) == "" {
			t.Errorf("a blank line inside the turn: %q", lines[i:j+1])
		}
	}
}

func TestVerboseKeepsEveryToolCall(t *testing.T) {
	o := defaults
	o.DropReported = false
	if out := renderWith(t, o, turnWithCalls()...); !strings.Contains(out, "Build the lambda target") || !strings.Contains(out, "mu_test.go:12") {
		t.Errorf("%s", out)
	}
}

func TestAnEarlierSessionInAChainKeepsNoToolCalls(t *testing.T) {
	o := defaults
	o.Resuming = false
	if out := renderWith(t, o, turnWithCalls()...); strings.Contains(out, "Rerun the nu tests") || strings.Contains(out, "[Claude Resuming...]") {
		t.Errorf("%s", out)
	}
}

// The known bugs, fixed.

func TestACutOffClaudeAIReplyIsAnInterruption(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	export := write(t, filepath.Join(t.TempDir(), "chat.jsonl"),
		row{"uuid": "e1", "sender": "human", "created_at": "2026-01-01T00:00:00Z", "content": words("ask")},
		row{"uuid": "e2", "sender": "assistant", "created_at": "2026-01-01T00:00:05Z", "parent_message_uuid": "e1", "truncated": true, "content": words("partial answer")},
		row{"uuid": "e3", "sender": "human", "created_at": "2026-01-01T00:01:00Z", "parent_message_uuid": "e2", "content": words("again")})
	out := renderPath(t, export, defaults)
	if !strings.Contains(out, "\U000025CF partial answer\n"+InterruptMark+"\n\n\U0000276F again") || strings.Contains(out, "[Request interrupted") {
		t.Errorf("%s", out)
	}
}

func TestALogMixingTimesWithAndWithoutOffsetsRenders(t *testing.T) {
	out := render(t,
		with(rec("user", "u1", "", words("before")), "timestamp", "2026-01-01T00:00:00"),
		with(rec("assistant", "a1", "u1", words("after a day")), "timestamp", "2026-01-02T00:00:00Z"),
		with(rec("user", "u2", "a1", words("and three more")), "timestamp", "2026-01-05T00:00:00+00:00"))
	if !strings.Contains(out, "--- 24 hours pass ---") || !strings.Contains(out, "--- 3 days pass ---") {
		t.Errorf("%s", out)
	}
}

// Under --since-gap a long silence is a cut in a log that never compacted
// too, and the seam says no summary covers what went before it.
func TestALongSilenceIsACutInALogThatNeverCompacted(t *testing.T) {
	rows := []row{
		with(rec("user", "u1", "", words("before the silence")), "timestamp", "2026-01-01T00:00:00Z"),
		with(rec("assistant", "a1", "u1", words("Done before.")), "timestamp", "2026-01-01T00:01:00Z"),
		with(rec("user", "u2", "a1", words("after nine days")), "timestamp", "2026-01-10T00:00:00Z"),
		with(rec("assistant", "a2", "u2", words("Done after.")), "timestamp", "2026-01-10T00:01:00Z"),
	}
	o := defaults
	o.SinceGap = 7
	out := renderWith(t, o, rows...)
	if strings.Contains(out, "Done before.") || !strings.Contains(out, "after nine days") || !strings.Contains(out, silenceTail) ||
		!strings.Contains(out, "which no compaction summary covers") {
		t.Errorf("%s", out)
	}
	o.Keep = 2
	if out := renderWith(t, o, rows...); !strings.Contains(out, "Done before.") || strings.Contains(out, silenceTail) {
		t.Errorf("--last 2 did not walk back past the silence:\n%s", out)
	}
	l, err := Read(write(t, filepath.Join(t.TempDir(), "s.jsonl"), rows...), o)
	if err != nil || l.Epochs(o) != 2 {
		t.Errorf("the silence does not part two epochs: %d, %v", l.Epochs(o), err)
	}
	if out := renderWith(t, defaults, rows...); !strings.Contains(out, "Done before.") {
		t.Errorf("without --since-gap the silence cut:\n%s", out)
	}
}

// A log that ends on two compactions in a row renders its cut: nothing is
// live after them.
func TestALogEndingOnTwoCompactionsRenders(t *testing.T) {
	summary := "This session is being continued from a previous conversation that ran out of context.\n\nSummary:\n1. Work: "
	out := renderWith(t, defaults,
		rec("user", "u1", "", words("first ask")),
		rec("assistant", "a1", "u1", words("First answer.")),
		rec("user", "s1", "a1", words(summary+"one")),
		rec("user", "u2", "s1", words("second ask")),
		rec("assistant", "a2", "u2", words("Second answer.")),
		rec("user", "s2", "a2", words(summary+"two")),
		rec("user", "s3", "s2", words(summary+"three")))
	if !strings.Contains(out, "second ask") || strings.Contains(out, "First answer.") {
		t.Errorf("%s", out)
	}
}

// thought is an assistant record of message id that holds blocks.
func thought(uuid, parent, id string, blocks ...any) row {
	r := rec("assistant", uuid, parent, blocks)
	r["message"].(row)["id"] = id
	return r
}

func thinking(s string) row { return row{"type": "thinking", "thinking": s, "signature": "sig"} }

func TestThinkingIsSaidOnlyWhereAMessageSaidNothingElse(t *testing.T) {
	rows := []row{
		rec("user", "u1", "", words("think it over")),
		thought("k1", "u1", "m1", thinking("  Weighing alpha against beta.  ")),
		thought("k2", "k1", "m2", thinking("hidden: words follow in the next record")),
		thought("k3", "k2", "m2", row{"type": "text", "text": "The words of m2."}),
		thought("k4", "k3", "m3", thinking("hidden beside words"), row{"type": "text", "text": "Said beside."}),
		thought("k5", "k4", "m4", thinking(""), thinking("   "), useOf("c1", "Bash", row{"command": "make test", "description": "Run the omicron tests"})),
		rec("user", "r1", "k5", resultOf("c1", "ok", false)),
		ended(thought("k6", "r1", "m5", thinking("Last thoughts: omicron <system-reminder>x</system-reminder>passes."))),
	}
	all := defaults
	all.DropReported = false
	shown := renderWith(t, all, rows...)
	for _, want := range []string{"\U000025CF Weighing alpha against beta.\n", "\U000025CF The words of m2.", "\U000025CF Said beside.", "Run the omicron tests", "\U000025CF Last thoughts: omicron passes."} {
		if !strings.Contains(shown, want) {
			t.Errorf("%q is missing:\n%s", want, shown)
		}
	}
	if strings.Contains(shown, "hidden") || strings.Contains(shown, "system-reminder") {
		t.Errorf("thinking beside words, or a reminder, was printed:\n%s", shown)
	}
	// Thinking that is all the last message of a turn said reports on the
	// calls before it.
	if out := render(t, rows...); strings.Contains(out, "Run the omicron tests") {
		t.Errorf("a call the thinking reported on was printed:\n%s", out)
	}
}

// TestAnOlderLabelledHandoverStandsAsALine: a handover made before labels
// were dropped, by a hook that isn't pipefall's and with no record of the
// hook, as older logs have it, stands as one line, its label gone.
func TestAnOlderLabelledHandoverStandsAsALine(t *testing.T) {
	first, _ := agentPair(t, handoverCommand(1))
	carried := "[The transcript of the planner before you, part 1 of 1]" + nl + logs.PreambleHeads[0] + nl + nl +
		"A made-up preamble." + nl + nl + renderPath(t, first, defaults)
	rows := hookInsert("C:/work/hooks/carry.cmd", carried, "q0", "")[1:]
	rows = append(rows, rec("user", "q1", "q0", words("Carry on.")), rec("assistant", "q2", "q1", words("Continuing theta.")))
	for _, r := range rows {
		r["isSidechain"] = true
	}
	path := write(t, filepath.Join(filepath.Dir(first), "agent-eeee5555.jsonl"), rows...)
	out := renderPath(t, path, defaults)
	if strings.Count(out, "[inserted by the SubagentStart hook]") != 1 || !strings.Contains(out, "agent-aaaa1111 is not") ||
		strings.Contains(out, "Zeta built on eta.") || strings.Contains(out, "[The transcript of the planner") || !strings.Contains(out, "Continuing theta.") {
		t.Errorf("%s", out)
	}
}
