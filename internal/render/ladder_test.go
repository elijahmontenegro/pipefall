package render

import (
	"fmt"
	"strings"
	"testing"
)

// The ladder's cases: the repeat pass, the fit to a size and the
// numbering, with made-up summaries.

func summarised(body string) string {
	return "This session is being continued from a previous conversation that ran out of context.\n\nSummary:\n" + body
}

// twoRungs renders a session that compacted twice, with these summaries.
func twoRungs(t *testing.T, first, second string) string {
	return render(t,
		rec("user", "u0", "", words("open")),
		rec("assistant", "a0", "u0", words("ack "+prose[:200])),
		rec("user", "s1", "a0", words(summarised(first))),
		rec("user", "u1", "s1", words("middle")),
		rec("assistant", "a1", "u1", words("middle answer "+prose[:200])),
		rec("user", "s2", "a1", words(summarised(second))),
		rec("user", "u2", "s2", words("later question")),
		rec("assistant", "a2", "u2", words("later answer")))
}

func TestABlockALaterSummaryRepeatsIsSaidOnce(t *testing.T) {
	shared := "the shared constraint: never read the beta file"
	out := twoRungs(t,
		"1. Work:\n   - only the first stretch knew about the alpha harness\n   - "+shared,
		"1. Work:\n   - "+shared+"\n   - the second stretch moved on to the gamma pass")
	if strings.Count(out, shared) != 1 || strings.Index(out, shared) < strings.Index(out, "### 2 of 2") {
		t.Errorf("the newest copy is the one kept, once:\n%s", out)
	}
	if !strings.Contains(out, "the alpha harness") || !strings.Contains(out, "the gamma pass") || strings.ContainsAny(out, LadderOpen+LadderClose) {
		t.Errorf("what only one rung says stays, and the marks go:\n%s", out)
	}
}

func TestALabelGoesWhenEverythingUnderItWent(t *testing.T) {
	out := twoRungs(t,
		"1. Kept:\n   - the first stretch's own finding about rotation\n2. Pending Tasks:\n   - wire the delta exporter into the build",
		"1. Pending Tasks:\n   - wire the delta exporter into the build\n   - the second stretch added the epsilon check")
	if strings.Count(out, "Pending Tasks:") != 1 || !strings.Contains(out, "1. Kept:") {
		t.Errorf("%s", out)
	}
}

func TestACodeBlockIsARepeatOnlyWhole(t *testing.T) {
	fence := "```"
	out := twoRungs(t,
		"Files:\n"+fence+"go\nfunc Load() error {\n    return nil\n}\n"+fence,
		"Files:\n"+fence+"go\nfunc Load() error {\n    return parse()\n}\n"+fence)
	if strings.Count(out, "func Load() error {") != 2 || !strings.Contains(out, "return nil") || !strings.Contains(out, "return parse()") {
		t.Errorf("%s", out)
	}
}

func TestTheVerbatimRecordIsNeverARepeat(t *testing.T) {
	line := "the exact same sentence that a summary also happens to contain"
	out := render(t,
		rec("user", "u0", "", words("open")),
		rec("assistant", "a0", "u0", words("ack "+prose[:200])),
		rec("user", "s1", "a0", words(summarised("1. Work:\n   - "+line+"\n   - something only the summary says"))),
		rec("user", "u1", "s1", words(line)),
		rec("assistant", "a1", "u1", words("- "+line)))
	if n := strings.Count(out, line); n != 3 {
		t.Errorf("%d copies:\n%s", n, out)
	}
}

func TestASummaryALaterOneRepeatsWholeKeepsItsHeading(t *testing.T) {
	out := twoRungs(t,
		"1. Work:\n   - the zeta finding carried forward unchanged",
		"1. Work:\n   - the zeta finding carried forward unchanged\n   - and the eta step after it")
	if !strings.Contains(out, "### 1 of 2") || !strings.Contains(out, "### 2 of 2") || !strings.Contains(out, repeatedRung) ||
		strings.Count(out, "the zeta finding carried forward unchanged") != 1 {
		t.Errorf("%s", out)
	}
}

func TestASectionWhoseSubLabelsAllEmptiedGoes(t *testing.T) {
	block := "**Board state:**\n- the theta board is green on every lane"
	out := twoRungs(t,
		"2. Key Technical Concepts:\n"+block+"\n5. Problem Solving:\n"+block,
		"1. Work:\n"+block+"\n- and the iota step after it")
	if strings.Contains(out, "Key Technical Concepts:") || strings.Contains(out, "Problem Solving:") || !strings.Contains(out, repeatedRung) {
		t.Errorf("%s", out)
	}
}

// laddered is n rungs of 20 distinct lines each, around a short verbatim
// tail, with their marks.
func laddered(n int) string {
	lines := []string{"# head", ""}
	for k := 1; k <= n; k++ {
		lines = append(lines, LadderOpen, fmt.Sprintf("### %d of %d", k, n), "")
		for j := range 20 {
			lines = append(lines, fmt.Sprintf("- tau %d fact %d", k, j))
		}
		lines = append(lines, LadderClose, "")
	}
	return strings.Join(append(lines, summaryTail, userGlyph+" upsilon now", assistantGlyph+" Done."), "\n")
}

func TestOlderSummariesGoWhileThatBringsTheDocumentNearerTheSize(t *testing.T) {
	out, dropped := FitLadders(laddered(6), 80)
	if !strings.Contains(out, "tau 1 fact") || !strings.Contains(out, "tau 6 fact") || strings.Contains(out, "tau 2 fact") || !strings.Contains(out, "tau 5 fact") {
		t.Errorf("the first and the newest stay, the oldest of the rest go first:\n%s", out)
	}
	if !strings.Contains(out, fmt.Sprintf("%d of the 6 summaries", dropped)) || !strings.Contains(out, "upsilon now") || strings.ContainsAny(out, LadderOpen+LadderClose) {
		t.Errorf("%s", out)
	}
	if n := len(strings.Split(out, "\n")); n < 80-13 || n > 80+13 {
		t.Errorf("%d lines, not within half a summary of 80", n)
	}
}

func TestASummaryStaysWhenLeavingItOutLandsFurtherFromTheSize(t *testing.T) {
	full := len(strings.Split(laddered(6), "\n"))
	if _, dropped := FitLadders(laddered(6), full-5); dropped != 0 {
		t.Errorf("a 23-line summary went to save 5 lines")
	}
}

func TestUnderTheSizeOrAtZeroNothingIsLeftOut(t *testing.T) {
	for _, around := range []int{0, 10000} {
		out, dropped := FitLadders(laddered(6), around)
		if dropped != 0 || !strings.Contains(out, "tau 1 fact") || !strings.Contains(out, "tau 6 fact") {
			t.Errorf("around %d: %d left out", around, dropped)
		}
	}
}

func TestTheSizeNeverCutsTheTailTheFirstSummaryOrTheNewest(t *testing.T) {
	out, dropped := FitLadders(laddered(6), 5)
	if dropped != 4 || !strings.Contains(out, "tau 1 fact") || !strings.Contains(out, "tau 6 fact") || !strings.Contains(out, "upsilon now") {
		t.Errorf("%d left out:\n%s", dropped, out)
	}
}

func TestSummariesAreNumberedOnceForTheDocument(t *testing.T) {
	doc := strings.Join([]string{"# Session: a (aaaa)", "", "### 1 of 2", "x", "### 2 of 2", "y"}, "\n") + "\n\n" +
		strings.Join([]string{"# Session: b (bbbb)", "", "### 1 of 3", "p", "### 2 of 3", "q", "### 3 of 3", "r"}, "\n")
	var got []string
	for _, l := range strings.Split(RenumberSummaries(doc), "\n") {
		if strings.HasPrefix(l, "### ") {
			got = append(got, l)
		}
	}
	if strings.Join(got, "|") != "### 1 of 5|### 2 of 5|### 3 of 5|### 4 of 5|### 5 of 5" {
		t.Errorf("%q", got)
	}
	solo := "### 1 of 2\nx\n### 2 of 2\ny"
	if RenumberSummaries(solo) != solo {
		t.Errorf("one session's numbering changed")
	}
	if got := RenumberSummaries("### 1 of 2x\n### 1 of 1\n### 3 of 4"); got != "### 1 of 2x\n### 1 of 2\n### 2 of 2" {
		t.Errorf("only whole lines are headings: %q", got)
	}
}

func TestTheRungsAndTheirMarks(t *testing.T) {
	for _, c := range []struct {
		line string
		item bool
		head bool
	}{
		{"- x", true, false}, {"  12) y", true, false}, {"3.x", false, false}, {"-", false, false},
		{"### Title", false, true}, {"####### x", false, false}, {"**Board:**", false, true}, {"**x** :", false, false},
		{"***", false, false}, {"**a**", false, true}, {"  **ab**  ", false, true},
	} {
		if isItem(c.line) != c.item || isHeading(c.line) != c.head {
			t.Errorf("%q: item %v heading %v", c.line, isItem(c.line), isHeading(c.line))
		}
	}
}

func TestAHooksAppendixIsSaidOnce(t *testing.T) {
	doc := strings.Join([]string{"x", "  " + appendixOpen, "  # Notes", "", "  - iota holds", "  - kappa holds", "  " + appendixClose, "y",
		"  " + appendixOpen, "  # Notes", "", "  - iota holds", "  - kappa holds", "  - mu now holds", "  " + appendixClose}, "\n")
	out := DedupeAppendices(doc)
	if strings.Count(out, "iota holds") != 1 || strings.Index(out, "iota holds") < strings.Index(out, "y") || !strings.Contains(out, repeatedAppendix) {
		t.Errorf("%s", out)
	}
}
