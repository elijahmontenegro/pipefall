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
	"github.com/elijahmontenegro/pipefall/internal/standing"
)

// TestMain also leaves the machine's managed settings out: what an
// organisation set on the machine the tests run on is no input of theirs, and
// one Go's test cache couldn't see.
func TestMain(m *testing.M) {
	charge.Transcript = fixture.Transcript
	standing.ManagedFiles = func() []string { return nil }
	os.Exit(m.Run())
}

func run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Main(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// handedOver renders the old agent's log as the hook does, and gives the
// parts the hook would insert, and the rendering's name.
func handedOver(t *testing.T, p *fixture.Project, log string) ([]string, string) {
	t.Helper()
	folder, err := charge.Renderings(p.Folder, charge.DataRoot(""))
	if err != nil {
		t.Fatal(err)
	}
	text, err := charge.Render(log, 3, parts.Count, folder)
	if err != nil {
		t.Fatal(err)
	}
	stem, _ := charge.RenderingStem(log, 3, parts.Count)
	return parts.Cut(text), stem + ".md"
}

// handed is a handover's parts as Claude Code records them, numbered as
// given, in the order given.
func handed(pieces []string, numbers ...int) []map[string]any {
	if numbers == nil {
		for n := range pieces {
			numbers = append(numbers, n+1)
		}
	}
	var commands, texts []string
	for _, n := range numbers {
		commands = append(commands, fixture.HandoverCommand(n, parts.Count))
		texts = append(texts, pieces[n-1])
	}
	return fixture.Hooked("SubagentStart", "builder", commands, texts)
}

func TestCheckSeesAWholeHandoverInOrder(t *testing.T) {
	p := fixture.New(t, 400)
	p.Setenv()
	p.Define("builder", "", "")
	old := p.Agent("old", "builder", true, nil, time.Hour)
	pieces, rendering := handedOver(t, p, old)
	p.Agent("new", "builder", true, nil, 0, handed(pieces)...)
	code, out, errs := run(t, "new", "--project", p.Project, "--wait", "0")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	n := len(pieces)
	for _, want := range []string{"agent new: builder\n", fmt.Sprintf("parts in order: true, whole: true (%d of %d parts)\n", n, n),
		"joined parts equal a transcript: " + rendering + "\n", "\nlines: 401\n",
		"model: ['test-model']; hook errors in its log: 0; pipefall errors for it: 0", "memory: no index yet at "} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "resume") {
		t.Errorf("check looks for a resume line:\n%s", out)
	}
}

// TestCheckSeesAnOlderHandoverEndingWithTheResumeLineWhole: transcripts once
// ended with a resume line, and a handover that went in so is checked as any
// is: by its parts, its order and its bytes, the line among them.
func TestCheckSeesAnOlderHandoverEndingWithTheResumeLineWhole(t *testing.T) {
	p := fixture.New(t, 400)
	p.Setenv()
	p.Define("builder", "", "")
	old := p.Agent("old", "builder", true, nil, time.Hour)
	_, rendering := handedOver(t, p, old)
	folder, err := charge.Renderings(p.Folder, charge.DataRoot(""))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, rendering)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	older := string(data) + "\r\n[Claude Resuming...]\r\n"
	if err := os.WriteFile(path, []byte(older), 0o644); err != nil {
		t.Fatal(err)
	}
	pieces := parts.Cut(older)
	p.Agent("new", "builder", true, nil, 0, handed(pieces)...)
	code, out, errs := run(t, "new", "--project", p.Project, "--wait", "0")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	n := len(pieces)
	wants(t, out, fmt.Sprintf("parts in order: true, whole: true (%d of %d parts)\n", n, n),
		"joined parts equal a transcript: "+rendering+"\n", "\nlines: 403\n")
}

// TestCheckFindsTheProjectThroughALink: a project named through a link (a
// junction on Windows where no symbolic link can be made) is the folder it
// leads to, whose sessions Claude Code keeps under that folder's name.
func TestCheckFindsTheProjectThroughALink(t *testing.T) {
	p := fixture.New(t, 400)
	p.Setenv()
	p.Define("builder", "", "")
	old := p.Agent("old", "builder", true, nil, time.Hour)
	pieces, _ := handedOver(t, p, old)
	p.Agent("new", "builder", true, nil, 0, handed(pieces)...)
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

// TestCheckNamesThePartsMissing: a part whose process crashed or was killed
// printed nothing, so Claude Code put the others in without it: the check
// names it, by the parts the hooks' commands name, in the middle or at the
// end.
func TestCheckNamesThePartsMissing(t *testing.T) {
	p := fixture.New(t, 1200)
	p.Setenv()
	p.Define("builder", "", "")
	old := p.Agent("old", "builder", true, nil, time.Hour)
	pieces, rendering := handedOver(t, p, old)
	n := len(pieces)
	if n < 5 {
		t.Fatalf("the document should need five parts or more, it needs %d", n)
	}
	var some []int
	for k := 1; k <= n; k++ {
		if k != 3 {
			some = append(some, k)
		}
	}
	p.Agent("gap", "builder", true, nil, 0, handed(pieces, some...)...)
	_, out, _ := run(t, "gap", "--project", p.Project, "--wait", "0")
	for _, want := range []string{fmt.Sprintf("parts in order: true, whole: false (%d of %d parts); missing: parts 3:", n-1, n),
		"joined parts equal a transcript: " + rendering + " (some of its parts)\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	p.Agent("end", "builder", true, nil, 0, handed(pieces, some[1:len(some)-1]...)...)
	_, out, _ = run(t, "end", "--project", p.Project, "--wait", "0")
	if !strings.Contains(out, fmt.Sprintf("missing: parts 1, 3, %d:", n)) {
		t.Errorf("the first and the last missing were not named:\n%s", out)
	}
}

// TestCheckSeesPartsOutOfOrder: the parts' order is the order Claude Code put
// them in, and each part's number is its hook's command's.
func TestCheckSeesPartsOutOfOrder(t *testing.T) {
	p := fixture.New(t, 1200)
	p.Setenv()
	p.Define("builder", "", "")
	old := p.Agent("old", "builder", true, nil, time.Hour)
	pieces, _ := handedOver(t, p, old)
	order := []int{2, 1}
	for k := 3; k <= len(pieces); k++ {
		order = append(order, k)
	}
	p.Agent("new", "builder", true, nil, 0, handed(pieces, order...)...)
	_, out, _ := run(t, "new", "--project", p.Project, "--wait", "0")
	if !strings.Contains(out, "parts in order: false, whole: false") || !strings.Contains(out, "(its parts, out of order)\n") {
		t.Errorf("parts out of order were not seen:\n%s", out)
	}
}

// TestCheckKnowsAHandoverByItsHooks: what another hook printed is no part of
// the handover, beside it or in its place, however much it looks like one.
func TestCheckKnowsAHandoverByItsHooks(t *testing.T) {
	p := fixture.New(t, 400)
	p.Setenv()
	p.Define("builder", "", "")
	old := p.Agent("old", "builder", true, nil, time.Hour)
	pieces, rendering := handedOver(t, p, old)
	commands := []string{"C:/work/hooks/remind.cmd"}
	texts := []string{"Remember the tests."}
	for k := range pieces {
		commands = append(commands, fixture.HandoverCommand(k+1, parts.Count))
		texts = append(texts, pieces[k])
	}
	p.Agent("beside", "builder", true, nil, 0, fixture.Hooked("SubagentStart", "builder", commands, texts)...)
	_, out, _ := run(t, "beside", "--project", p.Project, "--wait", "0")
	n := len(pieces)
	for _, want := range []string{fmt.Sprintf("whole: true (%d of %d parts); other hooks' texts in the same block: 1, 0 of them between its parts", n, n),
		"joined parts equal a transcript: " + rendering + "\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	// Between two of its parts, the other hook's text breaks the transcript.
	commands[0], commands[1] = commands[1], commands[0]
	texts[0], texts[1] = texts[1], texts[0]
	p.Agent("between", "builder", true, nil, 0, fixture.Hooked("SubagentStart", "builder", commands, texts)...)
	_, out, _ = run(t, "between", "--project", p.Project, "--wait", "0")
	if !strings.Contains(out, fmt.Sprintf("whole: false (%d of %d parts); other hooks' texts in the same block: 1, 1 of them between its parts", n, n)) {
		t.Errorf("another hook's text between two parts was not seen:\n%s", out)
	}
	var others []string
	for range pieces {
		others = append(others, "C:/work/hooks/handover.cmd --part 1")
	}
	p.Agent("lookalike", "builder", true, nil, 0, fixture.Hooked("SubagentStart", "builder", others, pieces)...)
	_, out, _ = run(t, "lookalike", "--project", p.Project, "--wait", "0")
	if !strings.Contains(out, "handover: NONE was inserted") {
		t.Errorf("another hook's transcript was taken for pipefall's handover:\n%s", out)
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
