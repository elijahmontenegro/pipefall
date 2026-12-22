package render

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/elijahmontenegro/pipefall/internal/text"
)

// LeftOut opens the line that stands where the oldest of a verbatim stretch
// was left out for length.
const LeftOut = "**Left out for length.**"

// FitSize keeps a document within the size fits allows, when the cap can't:
// the cap leaves out older summaries, never a word-for-word stretch, and a
// session that never compacted is nothing else. It leaves out the oldest
// turns of the sessions' verbatim stretches, as few as it can, each run of
// them marked with a line saying how many lines it held, of which session where
// the document holds several, and where they are.
// What stays: every session's header, the summaries the cap kept, and the
// newest turn, with which the document ends.
//
// head is what comes before the body (the preamble and its note); body is the
// sessions with their marks (IsMark) still in, which it keeps. fits says whether
// a document, head and body joined as the document is written without the
// marks, is within the size. It gives the body, the lines it left out, and
// whether the document then fits.
func FitSize(head, body string, fits func(doc string) bool) (string, int, bool) {
	whole := func(b string) string { return head + "\n\n" + StripMarks(b) }
	if fits(whole(body)) {
		return body, 0, true
	}
	lines := strings.Split(body, "\n")
	keep, newest := kept(lines)
	// The places a cut may fall: a prompt not kept, so that what stays starts
	// with what was asked; where no such cut fits, the start of any turn not
	// kept. Everything not kept before the cut goes, and from the newest
	// turn's start nothing does, so the last cut is there.
	search := func(at func(string) bool, last bool) (string, int, bool) {
		var cuts []int
		for i, l := range lines {
			if !keep[i] && at(l) {
				cuts = append(cuts, i)
			}
		}
		if last {
			cuts = append(cuts, newest)
		}
		if len(cuts) == 0 {
			return body, 0, false
		}
		j := sort.Search(len(cuts), func(j int) bool {
			b, _ := leaveOut(lines, keep, cuts[j])
			return fits(whole(b))
		})
		b, n := leaveOut(lines, keep, cuts[min(j, len(cuts)-1)])
		return b, n, j < len(cuts)
	}
	if b, n, ok := search(func(l string) bool { return strings.HasPrefix(l, userGlyph) }, false); ok {
		return b, n, true
	}
	return search(turnStart, true)
}

// kept marks the lines that never go: inside a summaries' ladder (its marks
// too), a session's header, and the newest turn, from its start (newest) to
// the end.
//
// A verbatim stretch starts at a turn outside the summaries and runs to the
// next summaries' ladder or the next session, or to the end. What comes before
// one is kept: the sessions' headers, the summaries with their marks, the cap's
// note on the summaries it left out, and the heading over the stretch.
func kept(lines []string) (keep []bool, newest int) {
	keep = make([]bool, len(lines))
	ladder, verbatim := false, false
	newest = len(lines)
	for i, l := range lines {
		switch {
		case l == LadderOpen:
			ladder, verbatim = true, false
		case l == LadderClose:
			ladder = false
		case strings.HasPrefix(l, SessionMark):
			verbatim = false
		case !ladder && turnStart(l):
			verbatim = true
			newest = i
		}
		keep[i] = !verbatim
	}
	for i := newest; i < len(lines); i++ {
		keep[i] = true
	}
	return keep, newest
}

// turnStart reports whether a line opens a turn: a prompt, the assistant's
// words, or a call made under them.
func turnStart(l string) bool {
	return strings.HasPrefix(l, userGlyph) || strings.HasPrefix(l, assistantGlyph) || strings.HasPrefix(l, action)
}

// leaveOut is the body without the lines before cut that are not kept, each
// run of them replaced by its note, and how many lines went.
func leaveOut(lines []string, keep []bool, cut int) (string, int) {
	var out []string
	gone := 0
	session := "" // the one the lines are of, where there are several
	for i := 0; i < len(lines); {
		if i >= cut || keep[i] {
			if name, ok := strings.CutPrefix(lines[i], SessionMark); ok {
				session = name
			}
			out = append(out, lines[i])
			i++
			continue
		}
		// Blank lines before a run stay, to set its note apart.
		if blank(lines[i]) {
			out = append(out, lines[i])
			i++
			continue
		}
		run := 0
		for ; i < cut && !keep[i]; i++ {
			run++
		}
		gone += run
		which := "the oldest of this stretch"
		switch {
		case session != "" && i < cut:
			which = "all of " + session + "'s record"
		case session != "":
			which = "the oldest of " + session + "'s record"
		}
		out = append(out, fmt.Sprintf("%s The %s lines before this one, %s, are not in this document, "+
			"to keep it within the size it was given; they are verbatim in the whole record.", LeftOut, text.Commas(int64(run)), which), "")
	}
	return strings.Join(out, "\n"), gone
}

// StripMarks is a body without its marks.
func StripMarks(body string) string {
	if !strings.ContainsAny(body, LadderOpen+LadderClose+SessionMark) {
		return body
	}
	return strings.Join(slices.DeleteFunc(strings.Split(body, "\n"), IsMark), "\n")
}
