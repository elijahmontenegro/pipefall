package logs

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/printed"
)

// labelled is records as some interactive sessions write them: every
// hook_success's command reads "command hook N", N counting those records in
// order, and every record names the agent (when one is given) and the
// session it is of.
func labelled(t *testing.T, records []string, agent, session string) []string {
	t.Helper()
	var out []string
	n := 0
	for _, line := range records {
		var r map[string]any
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatal(err)
		}
		if agent != "" {
			r["agentId"] = agent
		}
		r["sessionId"] = session
		if a, ok := r["attachment"].(map[string]any); ok && a["type"] == "hook_success" {
			n++
			a["command"] = fmt.Sprintf("command hook %d", n)
		}
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(b))
	}
	return out
}

// noted is what pipefall's parts note as they print texts into the agent or
// session name, part 1 first.
func noted(t *testing.T, name, kind, event string, texts ...string) {
	t.Helper()
	for k, text := range texts {
		if err := printed.Note(name, printed.Print{Kind: kind, Event: event, Part: k + 1, Parts: 40}, text); err != nil {
			t.Fatal(err)
		}
	}
}

// middle is a transcript's pieces that don't open it: nothing in them says
// whose they are.
var middle = []string{"\U0000276F count the pears\n\U000025CF Three pears.", "\U0000276F and the plums?\n\U000025CF Nine plums.\n"}

// TestAnInsertionUnderLabelledHooksIsKnown: where Claude Code records each
// hook's command as "command hook N", pipefall's insertions are known by
// pipefall's own record of what it printed, in their order; without a record
// (an older insertion, or one whose record was pruned), by how they open.
func TestAnInsertionUnderLabelledHooksIsKnown(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	noted(t, "a1", HandoverKind, "SubagentStart", middle...)
	noted(t, "s2", RestoreKind, "SessionStart", middle...)
	for _, c := range []struct {
		name, event, agent, session, kind, parts string
		texts                                    []string
		order                                    []int
	}{
		{"a handover pipefall noted", "SubagentStart", "a1", "s1", HandoverKind, "[1 2]", middle, []int{1, 2}},
		{"a handover pipefall noted, out of order", "SubagentStart", "a1", "s1", HandoverKind, "[2 1]", middle, []int{2, 1}},
		{"a restore pipefall noted", "SessionStart", "", "s2", RestoreKind, "[1 2]", middle, []int{1, 2}},
		{"a handover older than the record", "SubagentStart", "a9", "s9", HandoverKind, "[1 2 3]", handedDoc, []int{1, 2, 3}},
		{"a restore older than the record", "SessionStart", "", "s9", RestoreKind, "[1 2 3]", handedDoc, []int{1, 2, 3}},
	} {
		var outs []hookOut
		for _, k := range c.order {
			outs = append(outs, hookOut{"command hook", c.texts[k-1]})
		}
		found := readAll(t, labelled(t, added(c.event, append([]hookOut{{"command hook", "Remember the tests."}}, outs...)...), c.agent, c.session))
		if len(found) != 1 || found[0].Kind != c.kind || fmt.Sprint(found[0].Parts) != c.parts || found[0].Others != 1 {
			t.Errorf("%s: %+v", c.name, found)
			continue
		}
		if c.parts == "[1 2]" || c.parts == "[1 2 3]" {
			if found[0].Text() != parts.Join(c.texts) {
				t.Errorf("%s: the text is not the transcript joined", c.name)
			}
		}
	}
}

// TestWhatOnlyLooksLikePipefallsIsNotTaken: under labelled hooks, texts that
// pipefall's record does not hold, for this agent or session and event, and
// that don't open as a transcript, are another hook's, whatever they say;
// so is a transcript a hook Claude Code recorded as another program printed.
func TestWhatOnlyLooksLikePipefallsIsNotTaken(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	noted(t, "a1", HandoverKind, "SubagentStart", "something else pipefall printed")
	noted(t, "s1", RestoreKind, "SessionStart", middle...)
	for name, records := range map[string][]string{
		"texts pipefall's record does not hold": labelled(t, added("SubagentStart", pieceOf("command hook", middle...)...), "a1", "s1"),
		"texts it holds for another agent":      labelled(t, added("SubagentStart", pieceOf("command hook", middle...)...), "a2", "s2"),
		"texts it holds for another event":      labelled(t, added("SubagentStart", pieceOf("command hook", middle...)...), "a2", "s1"),
		"a transcript another program printed":  added("SubagentStart", pieceOf(otherHook+" %d", handedDoc...)...),
	} {
		if found := readAll(t, records); len(found) != 0 {
			t.Errorf("%s was taken for pipefall's: %+v", name, found)
		}
	}
}

// TestPipefallsRecordOutranksTheCommand: a text pipefall's record holds is
// pipefall's, part as noted, even where the command is recorded too.
func TestPipefallsRecordOutranksTheCommand(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	noted(t, "a1", HandoverKind, "SubagentStart", middle...)
	records := labelled(t, added("SubagentStart", pieceOf(settingsHandover, middle...)...), "a1", "s1")
	for i := range records {
		var r map[string]any
		json.Unmarshal([]byte(records[i]), &r)
		if a, ok := r["attachment"].(map[string]any); ok && a["type"] == "hook_success" {
			a["command"] = fmt.Sprintf(settingsHandover, 7)
		}
		b, _ := json.Marshal(r)
		records[i] = string(b)
	}
	if found := readAll(t, records); len(found) != 1 || fmt.Sprint(found[0].Parts) != "[1 2]" {
		t.Errorf("%+v", found)
	}
}
