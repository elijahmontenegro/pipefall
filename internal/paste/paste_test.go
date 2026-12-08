package paste

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/ordered"
)

// prose is varied words, n of them, per to a line: the shingle sampler keeps
// a share chosen by content, and one word repeated is one shingle.
func prose(from, n, per int) string {
	var lines, words []string
	for i := from; i < from+n; i++ {
		words = append(words, fmt.Sprintf("word%d", i%997))
		if len(words) == per {
			lines = append(lines, strings.Join(words, " "))
			words = nil
		}
	}
	if len(words) > 0 {
		lines = append(lines, strings.Join(words, " "))
	}
	return strings.Join(lines, "\n")
}

func said(role, uuid, text string) ordered.Value {
	b := ordered.Value{Kind: ordered.Object}
	b.Set("type", ordered.Str("text"))
	b.Set("text", ordered.Str(text))
	return saidBlocks(role, uuid, b)
}

func saidBlocks(role, uuid string, blocks ...ordered.Value) ordered.Value {
	m := ordered.Value{Kind: ordered.Object}
	m.Set("role", ordered.Str(role))
	m.Set("content", ordered.Value{Kind: ordered.Array, Arr: blocks})
	d := ordered.Value{Kind: ordered.Object}
	d.Set("type", ordered.Str(role))
	d.Set("uuid", ordered.Str(uuid))
	d.Set("message", m)
	return d
}

func judge(dropped map[string]bool, records ...ordered.Value) map[Block]Span {
	j := Judge{Dropped: dropped}
	for _, d := range records {
		j.Add(d)
	}
	return j.Marks
}

const summary = "This session is being continued from a previous conversation that ran out of context.\n\nSummary:\n1. Work."

func TestAPasteTheSessionHoldsIsElidedAndTheUsersWordsStay(t *testing.T) {
	paste := "recap:\n" + prose(0, 6000, 30) + "\nwhat next"
	marks := judge(nil,
		said("user", "u1", "here is the plan"),
		said("assistant", "a1", prose(0, 6000, 30)),
		said("user", "u2", paste))
	sp, ok := marks[Block{"u2", 0}]
	if !ok || len(marks) != 1 {
		t.Fatalf("marks %v, want the paste's", marks)
	}
	out, _ := Elide(paste, sp)
	want := "recap:\n" + ElidedNote + " \U00002014 200 lines already in this transcript]\nwhat next"
	if out != want {
		t.Errorf("elided to %q, want %q", out, want)
	}
}

func TestTheFirstAppearanceAlwaysSurvives(t *testing.T) {
	if marks := judge(nil, said("user", "u1", prose(0, 6000, 30))); len(marks) != 0 {
		t.Errorf("a paste of what the session never said was marked: %v", marks)
	}
}

func TestAnAbandonedBranchMakesNoRestatement(t *testing.T) {
	body := prose(0, 6000, 30)
	records := []ordered.Value{said("user", "u1", "start"), said("assistant", "dead", body), said("user", "live", body)}
	if marks := judge(map[string]bool{"dead": true}, records...); len(marks) != 0 {
		t.Errorf("the live block was judged against a dead branch: %v", marks)
	}
	if marks := judge(nil, records...); len(marks) != 1 {
		t.Errorf("with the branch alive, the live copy restates it: %v", marks)
	}
}

func TestAPasteIsJudgedOnlyAtASeam(t *testing.T) {
	body := prose(0, 6000, 30)
	talk := strings.Repeat("the user says something of their own here. ", 10)
	if marks := judge(nil, said("assistant", "a1", body), said("user", "u1", talk), said("user", "u2", body)); len(marks) != 0 {
		t.Errorf("a paste after the user's own words was marked: %v", marks)
	}
	if marks := judge(nil, said("assistant", "a1", body), said("user", "u1", talk), said("user", "s1", summary), said("user", "u2", body)); len(marks) != 1 {
		t.Errorf("a paste just after a compaction was not marked: %v", marks)
	}
}

func TestAShortQuotationIsNoPaste(t *testing.T) {
	body := prose(0, 1500, 30)
	if marks := judge(nil, said("assistant", "a1", body), said("user", "u1", "as I said:\n"+body)); len(marks) != 0 {
		t.Errorf("an excerpt under the floor was marked: %v", marks)
	}
	doc := "# Context for continuing this work\n" + prose(0, 1500, 30)
	if marks := judge(nil, said("assistant", "a1", body), said("user", "u1", doc)); len(marks) != 1 {
		t.Errorf("a short document opening with a transcript's first line was not judged: %v", marks)
	}
}

func TestTextThatIsNotAStringSaysNothing(t *testing.T) {
	odd := ordered.Value{Kind: ordered.Object}
	odd.Set("type", ordered.Str("text"))
	odd.Set("text", ordered.Int(5))
	j := Judge{}
	j.Add(saidBlocks("user", "u1", odd, ordered.Str("a bare string")))
	if j.Corpus.Len() != 0 || len(j.Marks) != 0 {
		t.Errorf("held %d shingles, %d marks", j.Corpus.Len(), len(j.Marks))
	}
}

func TestTheSpanTakesTheTranscriptsFurniture(t *testing.T) {
	var turns []string
	for i := 0; i < 50; i++ {
		turns = append(turns, fmt.Sprintf("\U0000276f prompt %d\n\U000025cf reply %d", i, i))
	}
	var corpus Set
	for _, h := range Shingles(prose(0, 3000, 30)) {
		corpus.Add(h)
	}
	text := "my own words before\n## an earlier session\n- session: `x`\n\n" + strings.Join(turns[:25], "\n") + "\n" +
		prose(0, 3000, 30) + "\n" + strings.Join(turns[25:], "\n") + "\n\n" + Resuming + "\nmy own words after"
	sp, ok := Covered(text, &corpus)
	lines := strings.Split(text, "\n")
	if !ok || sp.Lo != 1 || sp.Hi != len(lines)-2 {
		t.Fatalf("span %+v of %d lines, want 1 to %d", sp, len(lines), len(lines)-2)
	}
	if want := len([]rune(strings.Join(lines[1:len(lines)-1], "\n"))); sp.Chars != want {
		t.Errorf("chars %d, want %d", sp.Chars, want)
	}
	out, _ := Elide(text, sp)
	if !strings.HasPrefix(out, "my own words before\n"+ElidedNote) || !strings.HasSuffix(out, "transcript]\nmy own words after") {
		t.Errorf("elided to %q", out)
	}
	if out, n := Elide("a\nb", Span{0, 1, 3}); out != "" || n != 3 {
		t.Errorf("a span of everything leaves %q, %d", out, n)
	}
}

func TestAPassageGivesTheSameShinglesWhereverItStands(t *testing.T) {
	passage := prose(0, 200, 200)
	a := Shingles(passage)
	b := Shingles("one more word before " + passage)
	if len(a) == 0 {
		t.Fatal("no shingles")
	}
	for _, h := range a {
		if !slices.Contains(b, h) {
			t.Fatalf("shifted by a word, the passage lost shingle %d", h)
		}
	}
	w := wordsOf("The \U0000212aelvin scale's \U00000130stanbul, DON'T 42")
	var got []string
	for i, e := range w.ends {
		start := 0
		if i > 0 {
			start = w.ends[i-1] + 1
		}
		got = append(got, string(w.buf[start:e]))
	}
	if want := []string{"the", "kelvin", "scale's", "i", "stanbul", "don't", "42"}; !slices.Equal(got, want) {
		t.Errorf("words %q, want %q", got, want)
	}
}

func TestSetHoldsWhatItIsGiven(t *testing.T) {
	var s Set
	for i := uint32(0); i < 5000; i++ {
		s.Add(i * 7919)
		s.Add(i * 7919)
	}
	if s.Len() != 5000 || !s.Has(0) || !s.Has(4999*7919) || s.Has(13) {
		t.Errorf("len %d", s.Len())
	}
}

func TestStripToolLines(t *testing.T) {
	in := "\U000023bf result\n  \U000025cf Bash(ls)\n\U000025cf Background command x\n\U000025cf Background commands\n\U000025cfBash(x)\n" +
		"Read 1 file (ctrl+o to expand)  \nkeep\r\nlone\rcr\n\U0000273b thought\n\U000025cf 1(x)"
	want := "\U000025cf Background commands\n\U000025cfBash(x)\nkeep\nlone\ncr\n\U000025cf 1(x)"
	if got := StripToolLines(in); got != want {
		t.Errorf("StripToolLines = %q, want %q", got, want)
	}
}

func TestStripPreambleKeepsTheHeader(t *testing.T) {
	in := "before\n  # Context for continuing this work  \nhow to read it\n#### not a heading\n## an earlier session\nafter\n# Context for continuing this work\nno heading after"
	want := "before\n## an earlier session\nafter\n# Context for continuing this work\nno heading after"
	if got := StripPreamble(in); got != want {
		t.Errorf("StripPreamble = %q, want %q", got, want)
	}
}

func TestSeams(t *testing.T) {
	for s, want := range map[string]bool{
		"THIS SESSION IS BEING CONTINUED from a previous conversation":                            true,
		"Th\U00000130s \U0000017fession \U00000131s being continued from a previous conversation": true,
		"Prompt is too long":     true,
		"Context limit reached.": true,
		"Compacted (ctrl+o":      true,
		"compacted (ctl":         false,
		"an ordinary prompt":     false,
	} {
		if IsSeam(s) != want {
			t.Errorf("IsSeam(%q) = %v", s, !want)
		}
	}
}
