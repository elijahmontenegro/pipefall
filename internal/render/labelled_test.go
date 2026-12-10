package render

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/printed"
)

// TestALabelledHandoverStandsAsALine: where Claude Code records each hook's
// command as "command hook N", a later render still stands a handover in as
// one line, by how it opens.
func TestALabelledHandoverStandsAsALine(t *testing.T) {
	_, second := agentPair(t, "command hook 1")
	out := renderPath(t, second, defaults)
	if !strings.Contains(out, "[inserted by the SubagentStart hook]") || strings.Contains(out, "A made-up preamble") ||
		!strings.Contains(out, "is not repeated here") || strings.Contains(out, "Zeta built on eta.") {
		t.Errorf("%s", out)
	}
}

// TestALabelledRestoreStandsAsALine: the same for a restore: known by
// pipefall's record of what its parts printed into the session, though its
// parts don't open as a transcript, or, with no record, by how they open;
// with neither, it is another hook's context, and not rendered.
func TestALabelledRestoreStandsAsALine(t *testing.T) {
	withOpening := restoredParts(2)
	withoutOpening := restoredParts(3)[1:]
	for _, c := range []struct {
		name   string
		texts  []string
		noted  bool
		stands bool
	}{
		{"noted, not opening as a transcript", withoutOpening, true, true},
		{"not noted, opening as a transcript", withOpening, false, true},
		{"neither", withoutOpening, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("CLAUDE_CONFIG_DIR", root)
			if c.noted {
				for k, text := range c.texts {
					if err := printed.Note("sess-r", printed.Print{Kind: logs.RestoreKind, Event: "SessionStart", Part: k + 1, Parts: 40}, text); err != nil {
						t.Fatal(err)
					}
				}
			}
			rows := []row{
				rec("user", "u1", "", "Count the apples."),
				rec("assistant", "a1", "u1", words("Seven apples.")),
				with(rec("user", "s1", "a1", summaryOpening+"apples were counted."), "isCompactSummary", true),
			}
			rows = append(rows, hooked("h1", "s1", []string{"command hook 1", "command hook 2"}, c.texts)...)
			rows = append(rows, rec("user", "u2", "h1", "And the pears?"), rec("assistant", "a2", "u2", words("Three pears.")))
			for _, r := range rows {
				r["sessionId"] = "sess-r"
			}
			out := renderPath(t, write(t, filepath.Join(root, "s.jsonl"), rows...), defaults)
			if stands := strings.Contains(out, "restored here by pipefall in 2 parts"); stands != c.stands || strings.Contains(out, "quince") {
				t.Errorf("stands in %v, want %v:\n%s", stands, c.stands, out)
			}
		})
	}
}
