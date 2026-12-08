package render

import (
	"fmt"
	"strings"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/parts"
)

// restoreInsert is a SessionStart hook's added context, as Claude Code records
// a restore's parts.
func restoreInsert(uuid, parent string, texts ...string) row {
	r := rec("user", uuid, parent, nil)
	delete(r, "message")
	r["type"] = "attachment"
	var items []any
	for _, s := range texts {
		items = append(items, s)
	}
	r["attachment"] = row{"type": "hook_additional_context", "hookEvent": "SessionStart", "hookName": "SessionStart", "content": items}
	return r
}

const summaryOpening = "This session is being continued from a previous conversation that ran out of context." + nl + nl + "Summary: "

// restoredSession is a session that compacted and had its record restored
// in the parts given, then carried on: by a prompt, or by the model alone.
func restoredSession(prompted bool, restored ...string) []row {
	rows := []row{
		rec("user", "u1", "", "Count the apples."),
		rec("assistant", "a1", "u1", words("Seven apples.")),
		with(rec("user", "s1", "a1", summaryOpening+"apples were counted."), "isCompactSummary", true),
	}
	parent := "s1"
	if restored != nil {
		rows = append(rows, restoreInsert("h1", "s1", restored...))
		parent = "h1"
	}
	if prompted {
		rows = append(rows, rec("user", "u2", parent, "And the pears?"))
		parent = "u2"
	}
	return append(rows, rec("assistant", "a2", parent, words("Three pears.")))
}

// restoredParts are a restore of a rendering in total parts, of which the
// first and the newest went in.
func restoredParts(total, in int) []string {
	var texts []string
	for k := 1; k <= total; k++ {
		if k > 1 && k <= total-in+1 {
			continue
		}
		body := fmt.Sprintf("restored line %d, quince%d\nanother line\n", k, k)
		if k == 1 {
			body = logs.PreambleHeads[0] + nl + nl + "- session: `s`" + nl + body
		}
		texts = append(texts, parts.RestoreLabel(k, total)+nl+body)
	}
	return texts
}

// TestARestoreIsOneLine: what a restore held is the session's own record, so
// one line stands for it, in every mode, and nothing of it is rendered.
func TestARestoreIsOneLine(t *testing.T) {
	verbose := Options{ShowTools: true, Ladder: true, Resuming: true, ResumeMarker: true}
	for _, o := range []Options{defaults, verbose} {
		out := renderWith(t, o, restoredSession(true, restoredParts(2, 2)...)...)
		line := "\U000023BF [inserted by the SessionStart hook] [the session's own record up to this compaction, " +
			"restored here by pipefall in 2 parts, 7 lines, is not repeated]"
		if strings.Count(out, line) != 1 || strings.Contains(out, "quince") || strings.Contains(out, parts.RestorePrefix) ||
			strings.Count(out, logs.PreambleHeads[0]) != 0 {
			t.Errorf("%s", out)
		}
		if !strings.Contains(out, "And the pears?") || !strings.Contains(out, "Three pears.") {
			t.Errorf("what came after the restore: %s", out)
		}
	}
}

func TestEachKindOfRestoreHasItsLine(t *testing.T) {
	for _, c := range []struct {
		texts []string
		line  string
	}{
		{restoredParts(1, 1), "restored here by pipefall in 1 part, 5 lines, is not repeated]"},
		{restoredParts(5, 2), "restored here by pipefall in 2 of its 5 parts, 7 lines, is not repeated]"},
		{[]string{parts.RestoreLate + " It is still being rendered."}, "was to be restored here by pipefall, but was not ready in time]"},
		{[]string{parts.RestoreFailed + " The reason is in errors.log."}, "was to be restored here by pipefall, but could not be made]"},
	} {
		out := render(t, restoredSession(true, c.texts...)...)
		if !strings.Contains(out, "[inserted by the SessionStart hook] [the session's own record up to this compaction") ||
			!strings.Contains(out, c.line) || strings.Contains(out, "It is still") || strings.Contains(out, "errors.log") {
			t.Errorf("%s", out)
		}
	}
}

// TestARestoreLeavesTheRestAsItWas: the session renders as it would without
// the restore, its one line aside, also where the model carried on after the
// compaction with no one asking.
func TestARestoreLeavesTheRestAsItWas(t *testing.T) {
	verbose := Options{ShowTools: true, Ladder: true, Resuming: true, ResumeMarker: true}
	for _, o := range []Options{defaults, verbose} {
		for _, prompted := range []bool{true, false} {
			without := renderWith(t, o, restoredSession(prompted)...)
			with := renderWith(t, o, restoredSession(prompted, restoredParts(2, 2)...)...)
			var kept []string
			for _, block := range strings.Split(with, nl+nl) {
				if !strings.Contains(block, "[inserted by the SessionStart hook]") {
					kept = append(kept, block)
				}
			}
			if strings.Join(kept, nl+nl) != without {
				t.Errorf("prompted %v:\n%s\n----\n%s", prompted, with, without)
			}
		}
	}
}

// TestAnotherHooksTranscriptBesideARestoreStaysItsOwn: a restore and another
// hook's transcript in one added context: the restore is its line, the other
// its own stand-in.
func TestAnotherHooksTranscriptBesideARestoreStaysItsOwn(t *testing.T) {
	other := logs.PreambleHeads[0] + nl + nl + "made up" + nl + nl + "# Session: elsewhere" + nl + "- session: `gone-0000`" + nl + nl +
		"\U0000276F far away" + nl + nl + "[Claude Resuming...]"
	out := render(t, restoredSession(true, append(restoredParts(2, 2), other)...)...)
	if !strings.Contains(out, "restored here by pipefall in 2 parts") || !strings.Contains(out, "far away") || strings.Contains(out, "quince") {
		t.Errorf("%s", out)
	}
}
