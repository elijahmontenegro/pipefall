package check

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/parts"
)

func TestMain(m *testing.M) {
	charge.Transcript = fixture.Transcript
	os.Exit(m.Run())
}

func run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Main(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// handedOver renders the old agent's log as the hook does, and is the parts
// the hook would insert when count fit.
func handedOver(t *testing.T, p *fixture.Project, log string, count int) ([]any, string) {
	t.Helper()
	folder, err := charge.Renderings(p.Folder, charge.DataRoot(""))
	if err != nil {
		t.Fatal(err)
	}
	text, err := charge.Render(log, 3, folder)
	if err != nil {
		t.Fatal(err)
	}
	stem, _ := charge.RenderingStem(log, 3)
	pieces := parts.Cut(text)
	var inserted []any
	for entry := 1; entry <= count; entry++ {
		n := parts.Piece(entry, len(pieces), count)
		if n == 0 {
			break
		}
		label := parts.Label(n, len(pieces))
		if from, to := parts.Left(len(pieces), count); entry == 1 && from > 0 {
			label += fmt.Sprintf(" [Parts %d to %d, the oldest after this one, did not fit: %d of %d left out.]",
				from, to, to-from+1, len(pieces))
		}
		inserted = append(inserted, label+"\n"+pieces[n-1])
	}
	return inserted, stem + ".md"
}

func given(content any) map[string]any {
	return map[string]any{"type": "attachment", "timestamp": time.Now().UTC().Format(time.RFC3339Nano),
		"attachment": map[string]any{"type": "hook_additional_context", "content": content}}
}

func TestCheckSeesAWholeHandoverInOrder(t *testing.T) {
	p := fixture.New(t, 400)
	p.Setenv()
	p.Define("builder", "", "")
	old := p.Agent("old", "builder", true, nil, time.Hour)
	inserted, rendering := handedOver(t, p, old, parts.Count)
	p.Agent("new", "builder", true, nil, 0, given(inserted))
	code, out, errs := run(t, "new", "--project", p.Project, "--wait", "0")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	n := len(inserted)
	for _, want := range []string{"agent new: builder\n", fmt.Sprintf("parts in order: true, whole: true (%d parts, labelled of [%d])", n, n),
		"joined parts equal a transcript: " + rendering + "\n", "lines: 402; ends at the resume line: true",
		"model: ['test-model']; hook errors in its log: 0; pipefall errors for it: 0", "memory: no index yet at "} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
}

// TestCheckFindsTheProjectThroughALink: a project named through a link (a
// junction on Windows where no symbolic link can be made) is the folder it
// leads to, whose sessions Claude Code keeps under that folder's name.
func TestCheckFindsTheProjectThroughALink(t *testing.T) {
	p := fixture.New(t, 400)
	p.Setenv()
	p.Define("builder", "", "")
	old := p.Agent("old", "builder", true, nil, time.Hour)
	inserted, _ := handedOver(t, p, old, parts.Count)
	p.Agent("new", "builder", true, nil, 0, given(inserted))
	link := filepath.Join(p.Base, "a link to the project")
	if err := os.Symlink(p.Project, link); err != nil {
		if runtime.GOOS != "windows" {
			t.Skip("no symbolic link can be made here")
		}
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, p.Project).CombinedOutput(); err != nil {
			t.Fatalf("mklink /J: %v %s", err, out)
		}
	}
	code, out, errs := run(t, "new", "--project", link, "--wait", "0")
	if code != 0 || !strings.Contains(out, "parts in order: true, whole: true") {
		t.Fatalf("exit %d: %s%s", code, out, errs)
	}
}

func TestCheckSeesTheFirstAndNewestOfAHandoverThatDidNotFit(t *testing.T) {
	p := fixture.New(t, 8000)
	p.Set("PIPEFALL_TEST_LINE", strings.Repeat("a long line, ", 24)) // as many as the cap leaves need more than 64 parts
	p.Setenv()
	p.Define("builder", "", "")
	old := p.Agent("old", "builder", true, nil, time.Hour, fixture.Usage(800000))
	inserted, rendering := handedOver(t, p, old, parts.Count)
	p.Agent("new", "builder", true, nil, 0, given(inserted))
	_, out, _ := run(t, "new", "--project", p.Project, "--wait", "0")
	n := len(parts.Cut(p.Rendering()))
	if n <= parts.Count {
		t.Fatalf("the document should need more than %d parts, it needs %d", parts.Count, n)
	}
	for _, want := range []string{fmt.Sprintf("parts in order: true, whole: true (%d parts, labelled of [%d]); parts 2 to %d, "+
		"the oldest after the first, did not fit", parts.Count, n, n-parts.Count+1),
		"joined parts equal a transcript: " + rendering + " (its first part and its newest)", "ends at the resume line: true"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	// Without the first part, the parts are not whole.
	p.Agent("newer", "builder", true, nil, 0, given(append([]any{}, inserted[1:]...)))
	if _, out, _ := run(t, "newer", "--project", p.Project, "--wait", "0"); !strings.Contains(out, "whole: false") {
		t.Errorf("parts without the first were taken as whole:\n%s", out)
	}
}

// TestCheckHoldsAHandoverToItsBudget: the check says the budget the agent
// before set, and the parts are whole when they are the first and as many of
// the newest as fit in it; all of them, over the budget, are not.
func TestCheckHoldsAHandoverToItsBudget(t *testing.T) {
	p := fixture.New(t, 3000)
	p.Set("PIPEFALL_TEST_LINE", strings.Repeat("a wider line, ", 10)) // more than the budget holds, within the cap
	p.Setenv()
	p.Define("builder", "", "")
	old := p.Agent("old", "builder", true, nil, time.Hour, fixture.Usage(220000))
	all, rendering := handedOver(t, p, old, parts.Count)
	n := len(all)
	info, err := os.Stat(old)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(p.Data, filepath.Base(p.Folder), rendering)
	k := charge.Find("builder", p.Project).Budget(old, info.Size()).Count(parts.Cut(p.Rendering()), parts.Count, path)
	if k <= 2 || k >= n {
		t.Fatalf("the budget should leave some of %d pieces out: %d fit", n, k)
	}
	fitted, _ := handedOver(t, p, old, k)
	p.Agent("new", "builder", true, nil, 0, given(fitted))
	_, out, _ := run(t, "new", "--project", p.Project, "--wait", "0")
	for _, want := range []string{
		"budget: about 55,000 tokens, a quarter of the 220,000 tokens agent-old.jsonl held when it stopped, as its last reply's usage says\n",
		fmt.Sprintf("parts in order: true, whole: true (%d parts, labelled of [%d]); parts 2 to %d, the oldest after the first, did not fit\n", k, n, n-k+1),
		"joined parts equal a transcript: " + rendering + " (its first part and its newest)\n", "ends at the resume line: true",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	// Started before the agent above wrote its log, so the agent before it is
	// the old one too.
	early := given(all)
	early["timestamp"] = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)
	p.Agent("over", "builder", true, nil, 0, early)
	_, out, _ = run(t, "over", "--project", p.Project, "--wait", "0")
	if !strings.Contains(out, fmt.Sprintf("parts in order: true, whole: false (%d parts, labelled of [%d])\n", n, n)) ||
		!strings.Contains(out, "joined parts equal a transcript: "+rendering+"\n") {
		t.Errorf("parts over the budget were taken as whole:\n%s", out)
	}
}

// TestCheckSaysWhenTheBudgetWasOf200K: an agent that held less than 200,000
// tokens left a quarter of 200,000, and a small handover whole.
func TestCheckSaysWhenTheBudgetWasOf200K(t *testing.T) {
	p := fixture.New(t, 1200)
	p.Setenv()
	p.Define("builder", "", "")
	old := p.Agent("old", "builder", true, nil, time.Hour, fixture.Usage(43043))
	all, _ := handedOver(t, p, old, parts.Count)
	p.Agent("new", "builder", true, nil, 0, given(all))
	_, out, _ := run(t, "new", "--project", p.Project, "--wait", "0")
	for _, want := range []string{
		"budget: about 50,000 tokens, a quarter of 200,000 tokens, since agent-old.jsonl held 43,043 when it stopped, as its last reply's usage says\n",
		fmt.Sprintf("parts in order: true, whole: true (%d parts, labelled of [%d])\n", len(all), len(all)),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
}

// TestCheckCountsHookFailuresByTheirRecords: a hook's failure is an attachment
// record naming the hook. The words alone, in what an agent read or wrote, are
// not one.
func TestCheckCountsHookFailuresByTheirRecords(t *testing.T) {
	p := fixture.New(t, 10)
	p.Setenv()
	p.Define("builder", "", "")
	said := map[string]any{"type": "user", "timestamp": time.Now().UTC().Format(time.RFC3339Nano),
		"message": map[string]any{"content": "count the hook_non_blocking_error records, not the words hook_non_blocking_error"}}
	p.Agent("talker", "builder", true, nil, 0, said)
	if _, out, _ := run(t, "talker", "--project", p.Project, "--wait", "0"); !strings.Contains(out, "hook errors in its log: 0;") {
		t.Errorf("words taken for failures:\n%s", out)
	}
	failure := func(hook string) map[string]any {
		return map[string]any{"type": "attachment", "attachment": map[string]any{
			"type": "hook_non_blocking_error", "hookName": hook, "stderr": "it failed"}}
	}
	p.Agent("failed", "builder", true, nil, 0, said, failure("SubagentStart:builder"), failure("PreToolUse:Bash"))
	if _, out, _ := run(t, "failed", "--project", p.Project, "--wait", "0"); !strings.Contains(out,
		"hook errors in its log: 2 (SubagentStart:builder, PreToolUse:Bash);") {
		t.Errorf("the failures were not counted and named:\n%s", out)
	}
}

func TestCheckSeesAPartMissing(t *testing.T) {
	p := fixture.New(t, 400)
	p.Setenv()
	p.Define("builder", "", "")
	old := p.Agent("old", "builder", true, nil, time.Hour)
	inserted, _ := handedOver(t, p, old, parts.Count)
	p.Agent("new", "builder", true, nil, 0, given(inserted[:len(inserted)-1]))
	_, out, _ := run(t, "new", "--project", p.Project, "--wait", "0")
	n := len(inserted)
	if !strings.Contains(out, fmt.Sprintf("parts in order: true, whole: false (%d parts, labelled of [%d])", n-1, n)) || !strings.Contains(out, "a transcript: NONE") {
		t.Errorf("a missing last part was not seen:\n%s", out)
	}
}

// TestCheckSaysWhenAHandoverWasDue: with none inserted, the check works out
// from the logs whether there was an earlier agent to hand over, rather than
// looking for a record of hooks that printed nothing, which Claude Code does
// not keep.
func TestCheckSaysWhenAHandoverWasDue(t *testing.T) {
	p := fixture.New(t, 10)
	p.Setenv()
	p.Define("builder", "", "")
	// The second agent started a second ago: a log written now is after its
	// start. (Linux stamps a file's time from a coarse clock, a few ms
	// behind time.Now, so a start taken just before the write could come
	// after it.)
	stamp := map[string]any{"type": "user", "timestamp": time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano)}
	p.Agent("first", "builder", true, nil, 0, stamp)
	_, out, _ := run(t, "first", "--project", p.Project, "--wait", "0")
	if !strings.Contains(out, "handover: NONE was inserted (its first agent: none earlier)") {
		t.Errorf("a first agent:\n%s", out)
	}
	p.Agent("old", "builder", true, nil, time.Hour)
	p.Agent("second", "builder", true, nil, 0, stamp)
	folder := filepath.Join(p.Data, filepath.Base(p.Folder))
	os.MkdirAll(folder, 0o755)
	os.WriteFile(filepath.Join(folder, "errors.log"), []byte("second part 1, then\nwhat went wrong\n\nsecond part 2, then\nagain\n\nother part 1, then\nx\n\n"), 0o644)
	_, out, _ = run(t, "second", "--project", p.Project, "--wait", "0")
	for _, want := range []string{"handover: NONE was inserted, though agent-old.jsonl (session session-1) was there to hand over",
		"pipefall errors for it: 2 ("} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
}

func TestCheckWaitsForAReply(t *testing.T) {
	p := fixture.New(t, 10)
	p.Setenv()
	Poll = 50 * time.Millisecond
	p.Agent("silent", "builder", false, nil, 0)
	began := time.Now()
	code, _, errs := run(t, "silent", "--project", p.Project, "--wait", "1")
	if code != 1 || !strings.Contains(errs, "no reply from agent silent") || time.Since(began) < time.Second {
		t.Errorf("exit %d after %s: %s", code, time.Since(began), errs)
	}
}

// TestCheckWithNoIdTakesTheNewestStartOfACharge: a person needn't know an
// agent's id. With none, the check takes the newest agent of a charge to
// start in the project, by the first time its log records: not a newer agent
// of another type, and not an agent written to later that started earlier.
func TestCheckWithNoIdTakesTheNewestStartOfACharge(t *testing.T) {
	p := fixture.New(t, 10)
	p.Setenv()
	p.Define("builder", "", "")
	if code, _, errs := run(t, "--project", p.Project, "--wait", "0"); code != 1 || !strings.Contains(errs, "no agent of a charge has started in ") {
		t.Errorf("with no agent: exit %d, %s", code, errs)
	}
	at := func(ago time.Duration) map[string]any {
		return map[string]any{"type": "user", "timestamp": time.Now().Add(-ago).UTC().Format(time.RFC3339Nano),
			"message": map[string]any{"role": "user", "content": "a step"}}
	}
	p.Agent("first", "builder", true, nil, 0, at(3*time.Hour))
	p.Agent("second", "builder", true, nil, 0, at(2*time.Hour))
	p.Agent("explorer", "Explore", true, nil, 0, at(time.Minute))
	code, out, errs := run(t, "--project", p.Project, "--wait", "0")
	if code != 0 || !strings.Contains(out, "the newest agent of a charge to start here: second\nagent second: builder\n") {
		t.Fatalf("exit %d: %s%s", code, out, errs)
	}
	// A meta file left as null bytes: the type is the one its log's hook names.
	p.Agent("third", "builder", true, make([]byte, 40), 0, at(time.Hour))
	if _, out, _ := run(t, "--project", p.Project, "--wait", "0"); !strings.Contains(out, "here: third\n") {
		t.Errorf("an agent with an unreadable meta file was passed over:\n%s", out)
	}
	if code, _, errs := run(t, "one", "two", "--project", p.Project); code != 1 || !strings.Contains(errs, "name one agent id, or none") {
		t.Errorf("two ids: exit %d, %s", code, errs)
	}
	if _, out, _ := run(t, "--help"); !strings.Contains(out, "usage: pipefall check [AGENT_ID]") ||
		!strings.Contains(out, "pipefall check --restore [SESSION_ID]") || !strings.Contains(out, "With no\nAGENT_ID, the newest agent of a charge") {
		t.Errorf("usage:\n%s", out)
	}
}
