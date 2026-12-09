package check

import (
	"fmt"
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
		_, at := sent.Compare(model[len(heading):], transcript)
		want := "the model's text after the heading equals the transcript: true\n"
		if !c.same {
			want = fmt.Sprintf("the model's text after the heading equals the transcript: false, first difference at byte %d\n", at)
		}
		if !strings.Contains(out, want) {
			t.Errorf("%s: no %q in:\n%s", c.name, want, out)
		}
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
