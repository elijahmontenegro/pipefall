package render

import (
	"strings"
	"testing"
)

// TestTheMarksABodyHolds: each mark alone, among lines that hold none, so that the notes
// in front of a document explain what is in it and nothing else.
func TestTheMarksABodyHolds(t *testing.T) {
	for _, c := range []struct {
		name  string
		lines []string
		want  Marks
	}{
		{"none", []string{"\U0000276F A question, with a (word) and a # Session: in it.", "\U000025CF An answer.", ""}, Marks{}},
		{"a session", []string{"# Session: Count the apples"}, Marks{Sessions: 1}},
		{"two sessions", []string{"# Session: Count the apples", "", "# Session: Count the pears"}, Marks{Sessions: 2}},
		{"calls that only the header counts", []string{"- tools used: Bash 3"}, Marks{Calls: true}},
		{"a call", []string{action + "Bash(make test) " + dash + " Run the tests"}, Marks{Calls: true, Paths: true}},
		{"a call that opens a turn", []string{"\U000025CF Bash(make test)"}, Marks{Calls: true, Paths: true}},
		{"a subagent's call", []string{action + "[subagent] Read(a.go)"}, Marks{Calls: true, Paths: true}},
		{"a call by its description", []string{action + "Bash(" + ell + ") " + dash + " Run the tests"}, Marks{Calls: true, Unreported: true, Elided: true, Paths: true}},
		{"a call with content cut out of it", []string{action + "Bash(python - " + ell + ")"}, Marks{Calls: true, Elided: true, Paths: true}},
		{"words with a parenthesis", []string{"\U000025CF Done (all of it), as `f(x)` says.", "\U000025CF [report](b)"}, Marks{}},
		{"an outcome", []string{action + "Another Claude session said (in short) no."}, Marks{}},
		{"files", []string{"- files changed: 2 in 1 directory, 3 edits"}, Marks{Paths: true}},
		{"a sandbox's path", []string{"\U000025CF It is in /mnt/user-data/outputs."}, Marks{Cloud: true}},
		{"a compaction asked for", []string{"\U000025CF Words.", Compacted, "", "\U0000276F On."}, Marks{Compacted: true}},
		{"a compaction forced", []string{LimitOutcome, Compacted}, Marks{Compacted: true, Forced: true}},
		{"a full context", []string{"\U000025CF Words.", LimitOutcome, "", "\U0000276F Carry on."}, Marks{Full: true}},
		{"a full context at the end", []string{"\U000025CF Words.", LimitOutcome}, Marks{Full: true}},
		{"both", []string{LimitOutcome, Compacted, "", "\U000025CF Words.", LimitOutcome, ""}, Marks{Compacted: true, Forced: true, Full: true}},
		{"an interruption", []string{InterruptMark}, Marks{Interrupted: true}},
		{"a summary", []string{"### 1 of 2", "", "Work."}, Marks{Summaries: true}},
		{"a heading like one", []string{"### 1 of 2 apples"}, Marks{}},
		{"a paste taken out", []string{"  [pasted transcript elided " + dash + " 12 lines already in this transcript]"}, Marks{Elided: true}},
		{"an attachment", []string{"  [attachment: a.png, elided]"}, Marks{Elided: true}},
	} {
		if got := MarksOf(strings.Join(c.lines, nl)); got != c.want {
			t.Errorf("%s: %+v, not %+v", c.name, got, c.want)
		}
	}
}
