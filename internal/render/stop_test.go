package render

import (
	"path/filepath"
	"strings"
	"testing"
)

// How a record ends: on a step with no report of it yet, or on a compaction.

// callsIn are the lines of a transcript that name calls, without their marks.
func callsIn(out string) []string {
	var calls []string
	for line := range strings.SplitSeq(out, nl) {
		if call, ok := strings.CutPrefix(line, action); ok && callLine(line) {
			calls = append(calls, call)
		}
	}
	return calls
}

// TestAStepCutOffKeepsWhatItsCommandsWereFor: a step that ended has its report, which
// covers its calls. One that was cut off has none, and there what the assistant said each
// command was for stands in its place among the words: only that, and nothing of a call
// that was given no description. The call after the last words is still whole.
func TestAStepCutOffKeepsWhatItsCommandsWereFor(t *testing.T) {
	built, tested := "Bash("+ell+") "+dash+" Build the lambda target", "Bash("+ell+") "+dash+" Run the mu tests"
	rerun := "Bash(make test-nu) " + dash + " Rerun the nu tests"
	cut := turnWithCalls()
	cut[3]["message"].(row)["content"] = append(cut[3]["message"].(row)["content"].([]any), useOf("t9", "Edit", row{"file_path": "/repo/mu.go", "old_string": "a", "new_string": "b"}))
	full := defaults
	full.GistCommands = false
	earlier := defaults
	earlier.Resuming = false
	handedBack := append(turnWithCalls()[:5], rec("assistant", "a3", "r2", []any{useOf("t8", "SubagentHandback", row{"message": "Done: lambda built."})}))
	answered := append(turnWithCalls()[:5], rec("assistant", "a3", "r2", []any{useOf("t8", "StructuredOutput", row{"built": "lambda"})}))
	limit := with(rec("assistant", "a4", "a3", words("Prompt is too long")), "isApiErrorMessage", true)
	limit["message"].(row)["model"] = "<synthetic>"
	for _, c := range []struct {
		name string
		o    Options
		rows []row
		want []string
	}{
		{"cut off", defaults, cut, []string{built, tested, rerun}},
		{"cut off by a full context", defaults, append(turnWithCalls(), limit), []string{built, tested, rerun}},
		{"stopped by the person, who asked for more", defaults, append(turnWithCalls()[:5], rec("user", "i1", "r2", words("[Request interrupted by user]")),
			rec("user", "u2", "i1", words("Just the nu tests.")), rec("assistant", "a3", "u2", words("Those, then."))), []string{built, tested}},
		{"every command in full", full, turnWithCalls(), []string{"Bash(make build) " + dash + " Build the lambda target", "Bash(make test) " + dash + " Run the mu tests", rerun}},
		{"a step before it had its report", defaults, turnReported(), []string{rerun}},
		{"handed back", defaults, handedBack, nil},
		{"answered to a workflow", defaults, answered, nil},
		{"a session before the document's last", earlier, turnWithCalls(), nil},
	} {
		out := renderWith(t, c.o, c.rows...)
		got := callsIn(out)
		if strings.Join(got, nl) != strings.Join(c.want, nl) || strings.Contains(out, "mu_test.go:12") {
			t.Errorf("%s: the calls are %q, not %q:\n%s", c.name, got, c.want, out)
		}
	}
	// In their places among the words.
	out, at := render(t, turnWithCalls()...), -1
	for _, part := range []string{"Starting.", built, tested, "The mu test failed", rerun} {
		i := strings.Index(out, part)
		if i <= at {
			t.Errorf("%q is out of its place:\n%s", part, out)
		}
		at = i
	}
}

// TestARecordThatStopsRightAfterACompactionEndsWithItsSummary: what Claude Code gives of
// that compaction it gives the session or the agent whose log this is. Anyone else has
// the summary from nowhere, and it is the last account of what was going on.
func TestARecordThatStopsRightAfterACompactionEndsWithItsSummary(t *testing.T) {
	stopped := []row{
		rec("user", "u1", "", words("Count the apples.")),
		ended(rec("assistant", "a1", "u1", words("Seven apples."))),
		rec("user", "u2", "a1", words("Now the pears.")),
		rec("assistant", "a2", "u2", words("Counting the pears.")),
		with(rec("user", "s1", "a2", words(summarised("1. The pears are half counted."))), "isCompactSummary", true),
	}
	held, earlier, none, all := defaults, defaults, defaults, defaults
	held.Held, earlier.Resuming, none.Ladder, all.Keep = true, false, false, All
	for _, c := range []struct {
		name  string
		o     Options
		rows  []row
		there bool
	}{
		{"another's record", defaults, stopped, true},
		{"the reader's own", held, stopped, false},
		{"a session before the document's last", earlier, stopped, false},
		{"without summaries", none, stopped, false},
		{"every epoch, as the whole record", all, stopped, false},
		// Then it stands in front, for the work before it, as any summary does.
		{"work after it", defaults, append(stopped[:5:5], rec("assistant", "a3", "s1", words("Nine pears."))), false},
	} {
		out := renderWith(t, c.o, c.rows...)
		_, end, headed := strings.Cut(out, stoppedHead)
		if there := strings.Contains(end, "The pears are half counted."); there != c.there || headed != c.there {
			t.Errorf("%s: the summary is at the end: %v, headed %v:\n%s", c.name, there, headed, out)
		}
		if said := strings.Contains(out, "- summaries: 1 at its end, where it stopped"); said != c.there {
			t.Errorf("%s: said in the header %v:\n%s", c.name, said, out)
		}
	}
	out := render(t, stopped...)
	if i := strings.Index(out, Compacted); i < 0 || strings.Index(out, stoppedHead) < i || !strings.HasSuffix(strings.TrimSpace(out), "1. The pears are half counted.") {
		t.Errorf("the summary is not at the end, after the compaction:\n%s", out)
	}
}

// TestALogEndingOnASecondCompactionEndsWithItsSummary: one before it stands in front, as
// any older summary does, and the header counts both.
func TestALogEndingOnASecondCompactionEndsWithItsSummary(t *testing.T) {
	out := render(t,
		rec("user", "u1", "", words("Count the apples.")),
		rec("assistant", "a1", "u1", words("Seven apples.")),
		rec("user", "s1", "a1", words(summarised("1. Seven apples."))),
		rec("user", "u2", "s1", words("Now the pears.")),
		rec("assistant", "a2", "u2", words("Counting the pears.")),
		rec("user", "s2", "a2", words(summarised("1. The pears are half counted."))))
	first, second := strings.Index(out, "1. Seven apples."), strings.Index(out, "1. The pears are half counted.")
	if first < 0 || second < strings.Index(out, "Counting the pears.") || !strings.Contains(out, ", and 1 at its end, where it stopped") {
		t.Errorf("%s", out)
	}
}

// TestAnAgentThatAnswersAWorkflowHasReported: its answer ends its work and is its report,
// as a hand-back is for one a session started, and stands as its words.
func TestAnAgentThatAnswersAWorkflowHasReported(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	rows := append(turnWithCalls()[:5], rec("assistant", "a3", "r2", []any{useOf("t8", "StructuredOutput", row{"built": "lambda <b>", "files": []any{"mu.go"}})}),
		rec("user", "r8", "a3", resultOf("t8", "Structured output provided successfully", false)))
	log := write(t, filepath.Join(t.TempDir(), "s1", "subagents", "workflows", "wf_one", "agent-aaaa1111.jsonl"), rows...)
	out := renderPath(t, log, defaults)
	if strings.Contains(out, "Build the lambda target") || strings.Contains(out, "[subagent]") || strings.Contains(out, "provided successfully") ||
		!strings.HasSuffix(out, "\U000025CF [answer to the workflow that launched it] {\n  \"built\": \"lambda <b>\",\n  \"files\": [\n    \"mu.go\"\n  ]\n}\n") {
		t.Errorf("%s", out)
	}
	// An earlier agent of a charge keeps no calls, and still its answer.
	o := defaults
	o.Resuming = false
	if out := renderPath(t, log, o); len(callsIn(out)) > 0 || !strings.Contains(out, "\"built\": \"lambda <b>\"") {
		t.Errorf("%s", out)
	}
}
