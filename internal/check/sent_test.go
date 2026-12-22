package check

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/sent"
)

// heading is Claude Code's own line before a SubagentStart hook's texts, as
// measured.
const heading = "SubagentStart hook additional context: "

// requested is the request record Claude Code keeps of what it sent the
// model: the hooks' texts after the heading, joined with joiner, then after.
func requested(texts []string, joiner, after string) map[string]any {
	return map[string]any{"type": "api-request-blob", "hash": "h1", "message": map[string]any{"role": "user",
		"content": []any{map[string]any{"type": "text", "text": heading + strings.Join(texts, joiner) + after}}}}
}

// nextAttachment is what Claude Code put after a hooks' block in a request.
const nextAttachment = "\n\nThe following tools are now available: made up."

func TestCheckComparesWhatTheModelWasSent(t *testing.T) {
	for _, c := range []struct {
		name, joiner, after string
		same                bool
	}{
		{"one line end", "\n", "", true},
		{"one line end, an attachment after", "\n", nextAttachment, true},
		{"nothing", "", nextAttachment, false},
		{"two line ends", "\n\n", nextAttachment, false},
	} {
		// Each in a home of its own: a join seen is kept there.
		p := fixture.New(t, 1200)
		p.Setenv()
		p.Define("builder", "", "")
		old := p.Agent("old", "builder", true, nil, time.Hour)
		pieces, _ := handedOver(t, p, old)
		transcript := parts.Join(pieces)
		id := "sent-" + strings.ReplaceAll(c.name, " ", "-")
		id = strings.ReplaceAll(id, ",", "")
		records := append(handed(pieces), requested(pieces, c.joiner, c.after))
		p.Agent(id, "builder", true, nil, 0, records...)
		_, out, _ := run(t, id, "--project", p.Project, "--wait", "0")
		if !strings.Contains(out, fmt.Sprintf("Claude Code's heading: %q\n", heading)) {
			t.Errorf("%s: no heading in:\n%s", c.name, out)
		}
		model := heading + strings.Join(pieces, c.joiner) + c.after
		_, at, _ := sent.Compare(model[len(heading):], transcript)
		want := "the model's text after the heading equals the transcript: true\n"
		if !c.same {
			want = fmt.Sprintf("the model's text after the heading equals the transcript: false, first difference at byte %d\n", at)
		}
		if !strings.Contains(out, want) {
			t.Errorf("%s: no %q in:\n%s", c.name, want, out)
		}
	}
}

// TestAReminderTagInATranscriptIsNoDifference: Claude Code writes the bracket of its
// own reminder tag in a hook's text as "&lt;". The check calls the text equal, and says
// in how many tags it did; a real difference beside a tag is still one.
func TestAReminderTagInATranscriptIsNoDifference(t *testing.T) {
	const equal = "the model's text after the heading equals the transcript: "
	for _, c := range []struct {
		name string
		// first and last are what a line near the start of the transcript says, and
		// one near its end; wrote, how Claude Code wrote the two.
		first, last string
		wrote       [2]string
		want        string
	}{
		{"in the first part", "say <system-reminder> here", "", [2]string{"say &lt;system-reminder> here", ""},
			`true (<system-reminder> tags in it, whose "<" Claude Code writes as "&lt;": 1)`},
		{"in the last part", "", "say <system-reminder> here", [2]string{"", "say &lt;system-reminder> here"},
			`true (<system-reminder> tags in it, whose "<" Claude Code writes as "&lt;": 1)`},
		{"a closing one, and one with an id", "</system-reminder>", `<system-reminder id="x"> <b>`, [2]string{"&lt;/system-reminder>", `&lt;system-reminder id="x"> <b>`},
			`true (<system-reminder> tags in it, whose "<" Claude Code writes as "&lt;": 2)`},
		{"a difference beside one", "say <system-reminder> here", "", [2]string{"say &lt;system-reminder> there", ""},
			`false, first difference at byte %d (<system-reminder> tags in it, whose "<" Claude Code writes as "&lt;": 1)`},
	} {
		p := fixture.New(t, 1200)
		p.Setenv()
		p.Define("builder", "", "")
		old := p.Agent("old", "builder", true, nil, time.Hour)
		pieces, rendering := handedOver(t, p, old)
		lines := strings.Split(parts.Join(pieces), "\n")
		lines[9], lines[len(lines)-9] = "ONE "+c.first, "TWO "+c.last
		transcript := strings.Join(lines, "\n")
		if err := os.WriteFile(filepath.Join(p.Place(), rendering), []byte(transcript), 0o644); err != nil {
			t.Fatal(err)
		}
		model := strings.NewReplacer("ONE "+c.first, "ONE "+c.wrote[0], "TWO "+c.last, "TWO "+c.wrote[1]).Replace(transcript)
		pieces = parts.Cut(transcript)
		if len(pieces) < 3 || !strings.Contains(pieces[0], "ONE ") || !strings.Contains(pieces[len(pieces)-1], "TWO ") {
			t.Fatalf("%s: the lines are not in the first part and the last of %d", c.name, len(pieces))
		}
		p.Agent("new", "builder", true, nil, 0, append(handed(pieces), requested([]string{model}, "", nextAttachment))...)
		_, out, _ := run(t, "new", "--project", p.Project, "--wait", "0")
		want := c.want
		if strings.Contains(want, "%d") {
			want = fmt.Sprintf(want, strings.Index(model, "there"))
		}
		for _, line := range []string{equal + want + "\n", fmt.Sprintf("Claude Code's heading: %q\n", heading)} {
			if !strings.Contains(out, line) {
				t.Errorf("%s: no %q in:\n%s", c.name, line, out)
			}
		}
		if strings.Contains(out, "now joins") {
			t.Errorf("%s: a join was read that is none:\n%s", c.name, out)
		}
	}
}

// TestAnotherHooksTextBeforeATranscriptIsNoDifference: what another hook printed can go
// in before pipefall's parts. The transcript is compared from its own start, and the
// heading is Claude Code's alone.
func TestAnotherHooksTextBeforeATranscriptIsNoDifference(t *testing.T) {
	p := fixture.New(t, 400)
	p.Setenv()
	p.Define("builder", "", "")
	old := p.Agent("old", "builder", true, nil, time.Hour)
	pieces, _ := handedOver(t, p, old)
	commands, texts := []string{"C:/work/hooks/remind.cmd"}, []string{"Remember the tests.\n\nAll of them."}
	for k := range pieces {
		commands, texts = append(commands, fixture.HandoverCommand(k+1, parts.Count)), append(texts, pieces[k])
	}
	p.Agent("beside", "builder", true, nil, 0,
		append(fixture.Hooked("SubagentStart", "builder", commands, texts), requested(texts, "\n", nextAttachment))...)
	_, out, _ := run(t, "beside", "--show", "--project", p.Project, "--wait", "0")
	if want := fmt.Sprintf("Claude Code's heading: %q\nthe model's text after the heading equals the transcript: true\n", heading); out != want {
		t.Errorf("%q", out)
	}
}

// TestAJoinSeenIsLearned: a request that shows Claude Code joining texts
// otherwise than the parts were cut for is said, and kept: the next parts are
// cut for it, and the model's text is the transcript again.
func TestAJoinSeenIsLearned(t *testing.T) {
	p := fixture.New(t, 1200)
	p.Setenv()
	p.Define("builder", "", "")
	old := p.Agent("old", "builder", true, nil, time.Hour)
	pieces, rendering := handedOver(t, p, old)
	if sent.Joiner() != "\n" {
		t.Fatalf("the join before any record: %q", sent.Joiner())
	}
	p.Agent("first", "builder", true, nil, 0, append(handed(pieces), requested(pieces, "", nextAttachment))...)
	_, out, _ := run(t, "first", "--project", p.Project, "--wait", "0")
	if !strings.Contains(out, `pipefall: Claude Code now joins hooks' texts with "", not "\n"; the next handovers and restores are cut for it.`) ||
		sent.Joiner() != "" {
		t.Fatalf("the join was not learned (%q):\n%s", sent.Joiner(), out)
	}
	// Cut for the join learned, the next handover is the transcript again.
	again := parts.CutWith(parts.Join(pieces), "")
	if len(again) < 2 || parts.JoinWith(again, "") != parts.Join(pieces) {
		t.Fatalf("%d parts cut for no join", len(again))
	}
	p.Agent("second", "builder", true, nil, 0, append(handed(again), requested(again, "", nextAttachment))...)
	_, out, _ = run(t, "second", "--project", p.Project, "--wait", "0")
	for _, want := range []string{"the model's text after the heading equals the transcript: true\n",
		"joined parts equal a transcript: " + rendering + "\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "now joins") {
		t.Errorf("the same join was said again:\n%s", out)
	}
}

// TestWithNoRequestRecordTheCheckSaysItRebuilt: a log from a Claude Code that
// kept no request records is checked by joining the parts here, and says so.
func TestWithNoRequestRecordTheCheckSaysItRebuilt(t *testing.T) {
	p := fixture.New(t, 400)
	p.Setenv()
	p.Define("builder", "", "")
	old := p.Agent("old", "builder", true, nil, time.Hour)
	pieces, _ := handedOver(t, p, old)
	p.Agent("new", "builder", true, nil, 0, handed(pieces)...)
	_, out, _ := run(t, "new", "--project", p.Project, "--wait", "0")
	want := `what the model was sent: no record of it in the log (an older Claude Code); the parts joined here with "\n", a rebuild, equal the transcript: true`
	if !strings.Contains(out, want) || strings.Contains(out, "Claude Code's heading") {
		t.Errorf("no %q in:\n%s", want, out)
	}
}

// TestShowSaysOnlyWhatTheModelWasSent: --show says Claude Code's heading and
// the comparison, for an agent or a restore, and never the transcript.
func TestShowSaysOnlyWhatTheModelWasSent(t *testing.T) {
	p := fixture.New(t, 400)
	p.Setenv()
	p.Define("builder", "", "")
	old := p.Agent("old", "builder", true, nil, time.Hour)
	pieces, _ := handedOver(t, p, old)
	p.Agent("new", "builder", true, nil, 0, append(handed(pieces), requested(pieces, "\n", nextAttachment))...)
	code, out, errs := run(t, "new", "--show", "--project", p.Project, "--wait", "0")
	want := fmt.Sprintf("Claude Code's heading: %q\nthe model's text after the heading equals the transcript: true\n", heading)
	if code != 0 || out != want {
		t.Errorf("exit %d: %q%s", code, out, errs)
	}
	if strings.Contains(out, "transcript of agent-old") || strings.Contains(out, "line 0") {
		t.Error("--show said the transcript's words")
	}
}
