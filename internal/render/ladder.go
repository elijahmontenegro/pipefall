package render

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/elijahmontenegro/pipefall/internal/text"
)

// The passes below run over a whole document: they say each thing a ladder
// or a hook's appendix repeats once, newest copy kept; bring the document
// to around a size by leaving out older summaries; and number the
// summaries once for the document.

const (
	// repeatedRung is what a rung says when a later one repeats all of it;
	// its heading stays, so the numbering still agrees.
	repeatedRung = "*Everything in this summary is repeated in a later one.*"
	// repeatedAppendix is what a hook's appendix says when a later start's
	// repeats all of it.
	repeatedAppendix = "*Everything the hook added here is repeated at a later start.*"
	// cappedNote opens the line that stands for summaries left out for
	// length.
	cappedNote = "**Summaries left out for length.**"
)

// mdBlock is a span of a rung's lines, [s, e): a list item with what is
// indented under it, a fenced code block, a heading, or a paragraph.
type mdBlock struct {
	s, e int
	kids []mdBlock
	head bool
}

// skipSpace is the index of the first rune at or after i that is not white
// space.
func skipSpace(s string, i int) int {
	for i < len(s) {
		r, w := utf8.DecodeRuneInString(s[i:])
		if !text.IsSpace(r) {
			break
		}
		i += w
	}
	return i
}

// itemEnd is where a list item's marker and the white space after it end,
// and whether the line opens one: "-", "*", "+", or digits and "." or ")".
func itemEnd(l string) (int, bool) {
	i := skipSpace(l, 0)
	switch {
	case i < len(l) && (l[i] == '-' || l[i] == '*' || l[i] == '+'):
		i++
	default:
		j := i
		for j < len(l) {
			r, w := utf8.DecodeRuneInString(l[j:])
			if !unicode.IsDigit(r) {
				break
			}
			j += w
		}
		if j == i || j >= len(l) || l[j] != '.' && l[j] != ')' {
			return 0, false
		}
		i = j + 1
	}
	k := skipSpace(l, i)
	if k == i {
		return 0, false
	}
	return k, true
}

func isItem(l string) bool { _, ok := itemEnd(l); return ok }

// isFence reports whether a line opens or closes a fenced code block.
func isFence(l string) bool {
	s := l[skipSpace(l, 0):]
	return strings.HasPrefix(s, "```") || strings.HasPrefix(s, "~~~")
}

// hashes is how many #s open s, and whether white space follows them.
func hashes(s string) (int, bool) {
	n := 0
	for n < len(s) && s[n] == '#' {
		n++
	}
	if n == 0 || n > 6 || n == len(s) {
		return n, false
	}
	r, _ := utf8.DecodeRuneInString(s[n:])
	return n, text.IsSpace(r)
}

// isHeading reports whether a line is a heading, or a line in bold alone,
// maybe with a colon after it.
func isHeading(l string) bool {
	s := l[skipSpace(l, 0):]
	if _, ok := hashes(s); ok {
		return true
	}
	if !strings.HasPrefix(s, "**") || len(s) == 2 {
		return false
	}
	c, w := utf8.DecodeRuneInString(s[2:])
	if c == '*' {
		return false
	}
	u := strings.TrimRightFunc(s, text.IsSpace)
	closing := -1
	switch {
	case strings.HasSuffix(u, "**:"):
		closing = len(u) - 3
	case strings.HasSuffix(u, "**"):
		closing = len(u) - 2
	}
	return closing >= 2+w
}

// indent is how many spaces and tabs open a line.
func indent(l string) int { return len(l) - len(strings.TrimLeft(l, " \t")) }

func blank(l string) bool { return text.TrimSpace(l) == "" }

// parseBlocks are the markdown blocks of lines[s:e]: structure, not section
// names, so it holds for any summary.
func parseBlocks(lines []string, s, e int) []mdBlock {
	var out []mdBlock
	for i := s; i < e; {
		line := lines[i]
		switch {
		case blank(line):
			i++
		case isFence(line):
			j := i + 1
			for j < e && !isFence(lines[j]) {
				j++
			}
			j = min(j+1, e)
			out = append(out, mdBlock{s: i, e: j})
			i = j
		case isItem(line):
			ind, j, fence := indent(line), i+1, false
			for j < e {
				lj := lines[j]
				if fence {
					fence = !isFence(lj)
					j++
					continue
				}
				if !blank(lj) && indent(lj) <= ind {
					break
				}
				if isFence(lj) {
					fence = true
				}
				j++
			}
			for j > i+1 && blank(lines[j-1]) {
				j--
			}
			out = append(out, mdBlock{s: i, e: j, kids: parseBlocks(lines, i+1, j)})
			i = j
		case isHeading(line):
			out = append(out, mdBlock{s: i, e: i + 1, head: true})
			i++
		default:
			j := i + 1
			for j < e && !blank(lines[j]) && !isItem(lines[j]) && !isFence(lines[j]) && !isHeading(lines[j]) {
				j++
			}
			out = append(out, mdBlock{s: i, e: j})
			i = j
		}
	}
	return out
}

// norm is a block's words, ignoring indentation, list markers and case: an
// item renumbered in a later summary is the same item.
func norm(lines []string, b mdBlock) string {
	var rows []string
	for _, l := range lines[b.s:b.e] {
		if end, ok := itemEnd(l); ok {
			l = l[end:]
		}
		if r := text.Lower(strings.Join(text.Fields(l), " ")); r != "" {
			rows = append(rows, r)
		}
	}
	return strings.Join(rows, "\n")
}

// labelText is a line without white space at its ends and the asterisks of
// bold at its end.
func labelText(l string) string {
	return strings.TrimRightFunc(strings.TrimRight(text.TrimSpace(l), "*"), text.IsSpace)
}

// isLabel reports whether a block only introduces what follows it: a
// heading, or a line ending in a colon with nothing under it.
func isLabel(lines []string, b mdBlock) bool {
	if b.head {
		return true
	}
	return len(b.kids) == 0 && strings.HasSuffix(labelText(lines[b.e-1]), ":")
}

func dropRepeats(lines []string, blocks []mdBlock, later map[string]bool, gone map[int]bool) {
	for _, b := range blocks {
		if isLabel(lines, b) {
			continue
		}
		if later[norm(lines, b)] {
			for k := b.s; k < b.e; k++ {
				gone[k] = true
			}
			continue
		}
		if len(b.kids) > 0 {
			dropRepeats(lines, b.kids, later, gone)
		}
	}
}

func everyNorm(lines []string, blocks []mdBlock, acc map[string]bool) {
	for _, b := range blocks {
		acc[norm(lines, b)] = true
		everyNorm(lines, b.kids, acc)
	}
}

// labelRank is how strong a label is, lower stronger, and whether the line
// is one: a heading by its level, then a list item's label by its indent,
// then a bare or bold label line.
func labelRank(l string) (int, bool) {
	if n, ok := hashes(l[skipSpace(l, 0):]); ok {
		return n, true
	}
	if !strings.HasSuffix(labelText(l), ":") {
		return 0, false
	}
	if isItem(l) {
		return 7 + indent(l), true
	}
	return 8 + indent(l), true
}

// dropHollowLabels takes out each label with nothing left under it before
// the next label as strong or stronger.
func dropHollowLabels(lines []string) []string {
	out := append([]string(nil), lines...)
	for i := 0; i < len(out); {
		r, ok := labelRank(out[i])
		if !ok {
			i++
			continue
		}
		has := false
		for _, m := range out[i+1:] {
			if blank(m) {
				continue
			}
			rm, ok := labelRank(m)
			if !ok {
				has = true
				break
			}
			if rm <= r {
				break
			}
		}
		if has {
			i++
		} else {
			out = append(out[:i], out[i+1:]...)
			i = max(0, i-1)
		}
	}
	return out
}

// spans are the [open, close) line pairs of marked stretches, matched by
// is; an open mark with no close runs to the end.
func spans(lines []string, open, close func(string) bool) [][2]int {
	var out [][2]int
	for i := 0; i < len(lines); {
		if !open(lines[i]) {
			i++
			continue
		}
		j := i + 1
		for j < len(lines) && !close(lines[j]) {
			j++
		}
		out = append(out, [2]int{i, j})
		i = j + 1
	}
	return out
}

// keepNew is a marked stretch without the blocks a later one repeats, and
// it adds its own blocks to later. It gives the lines kept and how many
// lines it took out.
func keepNew(body []string, later map[string]bool) ([]string, int) {
	blocks := parseBlocks(body, 0, len(body))
	gone := map[int]bool{}
	dropRepeats(body, blocks, later, gone)
	everyNorm(body, blocks, later)
	removed := 0
	for k := range gone {
		if !blank(body[k]) {
			removed++
		}
	}
	var kept []string
	for k, l := range body {
		// A removed block leaves the blank lines around it; one is enough.
		if gone[k] || blank(l) && (len(kept) == 0 || blank(kept[len(kept)-1])) {
			continue
		}
		kept = append(kept, l)
	}
	if len(gone) > 0 {
		kept = dropHollowLabels(kept)
		var again []string
		for k, l := range kept {
			if !blank(l) || k > 0 && !blank(kept[k-1]) {
				again = append(again, l)
			}
		}
		kept = again
	}
	for len(kept) > 0 && blank(kept[len(kept)-1]) {
		kept = kept[:len(kept)-1]
	}
	return kept, removed
}

func anyWords(lines []string) bool {
	for _, l := range lines {
		if !blank(l) {
			return true
		}
	}
	return false
}

// DedupeLadders says each thing once: a block a later rung repeats word for
// word goes from the earlier one, and a rung a later one repeats whole
// keeps its heading and says so. It gives the text, its rungs' marks kept
// under keepMarks, the lines taken out and the rungs emptied.
func DedupeLadders(doc string, keepMarks bool) (string, int, int) {
	lines := strings.Split(doc, "\n")
	sp := spans(lines, func(l string) bool { return l == LadderOpen }, func(l string) bool { return l == LadderClose })
	later := map[string]bool{}
	repl := map[int][]string{}
	removed, emptied := 0, 0
	for k := len(sp) - 1; k >= 0; k-- {
		s, e := sp[k][0], sp[k][1]
		head := lines[min(s+1, len(lines)):min(s+2, len(lines))]
		var body []string
		if s+2 < e {
			body = lines[s+2 : e]
		}
		kept, n := keepNew(body, later)
		removed += n
		r := append([]string(nil), head...)
		if anyWords(kept) {
			r = append(append(r, ""), kept...)
		} else {
			r = append(r, "", repeatedRung)
			emptied++
		}
		repl[s] = r
	}
	return splice(lines, sp, repl, keepMarks, func(l string) bool { return l == LadderOpen || l == LadderClose }), removed, emptied
}

// splice puts each span's replacement in place of it, between its marks
// under keepMarks, and drops stray marks.
func splice(lines []string, sp [][2]int, repl map[int][]string, keepMarks bool, mark func(string) bool) string {
	ends := map[int]int{}
	for _, s := range sp {
		ends[s[0]] = s[1]
	}
	var out []string
	for i := 0; i < len(lines); {
		if e, ok := ends[i]; ok {
			if keepMarks {
				out = append(out, LadderOpen)
				out = append(out, repl[i]...)
				out = append(out, LadderClose)
			} else {
				out = append(out, repl[i]...)
			}
			i = e + 1
			continue
		}
		if !mark(lines[i]) {
			out = append(out, lines[i])
		}
		i++
	}
	return strings.Join(out, "\n")
}

// DedupeAppendices says once what a hook added at each start: a block a
// later copy repeats goes from the earlier one. The marks sit inside
// indented blocks, so they are matched trimmed.
func DedupeAppendices(doc string) string {
	lines := strings.Split(doc, "\n")
	isOpen := func(l string) bool { return text.TrimSpace(l) == appendixOpen }
	isClose := func(l string) bool { return text.TrimSpace(l) == appendixClose }
	sp := spans(lines, isOpen, isClose)
	later := map[string]bool{}
	repl := map[int][]string{}
	for k := len(sp) - 1; k >= 0; k-- {
		s, e := sp[k][0], sp[k][1]
		kept, _ := keepNew(lines[s+1:e], later)
		if !anyWords(kept) {
			kept = []string{"  " + repeatedAppendix}
		}
		repl[s] = kept
	}
	return splice(lines, sp, repl, false, func(l string) bool { return isOpen(l) || isClose(l) })
}

// Fewest, as FitLadders' size, leaves out every summary it can.
const Fewest = -1

// FitLadders brings a document to around `around` lines by leaving out
// older summaries, while each one left out brings it nearer the size: never
// the record after the cut, the document's first summary, or a session's newest,
// which is all it has of its work before its record. With a size of 0
// none goes. It expects the rungs' marks, and gives the text without them and
// how many summaries it left out.
func FitLadders(doc string, around int) (string, int) {
	return fitLadders(doc, around, false)
}

// FitLaddersMarked is FitLadders with the marks of the summaries it keeps
// left in, for FitSize.
func FitLaddersMarked(doc string, around int) (string, int) {
	return fitLadders(doc, around, true)
}

func fitLadders(doc string, around int, keepMarks bool) (string, int) {
	lines := strings.Split(doc, "\n")
	sp := spans(lines, func(l string) bool { return l == LadderOpen }, func(l string) bool { return l == LadderClose })
	// A session's ladder is a run of rungs with only blank lines between.
	group := make([]int, len(sp))
	g := 0
	for k := range sp {
		if k > 0 && anyWords(lines[min(sp[k-1][1]+1, sp[k][0]):sp[k][0]]) {
			g++
		}
		group[k] = g
	}
	after := func(e int) int {
		if e+1 < len(lines) && blank(lines[e+1]) {
			return 1
		}
		return 0
	}
	total := 0
	for _, l := range lines {
		if !IsMark(l) {
			total++
		}
	}
	drop := map[int]bool{}
	if (around == Fewest || around > 0 && total > around) && len(sp) > 2 {
		for k := 1; k < len(sp)-1; k++ {
			if group[k+1] != group[k] {
				continue
			}
			s, e := sp[k][0], sp[k][1]
			opens := !drop[k-1] || group[k-1] != group[k]
			without := total - (e - s - 1) - after(e)
			if opens {
				without += 2
			}
			if around != Fewest && abs(without-around) >= abs(total-around) {
				break
			}
			total = without
			drop[k] = true
		}
	}
	starts := map[int]int{}
	for k, s := range sp {
		starts[s[0]] = k
	}
	size := "around " + text.Commas(int64(around)) + " lines"
	if around == Fewest {
		size = "within the size it was given"
	}
	var out []string
	for i := 0; i < len(lines); {
		if k, ok := starts[i]; ok && drop[k] {
			if !drop[k-1] || group[k-1] != group[k] {
				run := 1
				for drop[k+run] && group[k+run] == group[k] {
					run++
				}
				out = append(out, fmt.Sprintf("%s %d of the %d summaries the session headers count are not in this document, to keep it %s; the stretches they stood in for are verbatim in the whole record.",
					cappedNote, run, len(sp), size), "")
			}
			i = sp[k][1] + 1 + after(sp[k][1])
			continue
		}
		if keepMarks || !IsMark(lines[i]) {
			out = append(out, lines[i])
		}
		i++
	}
	return strings.Join(out, "\n"), len(drop)
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// RenumberSummaries numbers the summaries once for the document, not once
// per session: every "### N of M" line, when there are two or more.
func RenumberSummaries(doc string) string {
	var at [][2]int
	for i := 0; i < len(doc); {
		if end, ok := summaryHeading(doc, i); ok {
			at = append(at, [2]int{i, end})
		}
		nl := strings.IndexByte(doc[i:], '\n')
		if nl < 0 {
			break
		}
		i += nl + 1
	}
	if len(at) < 2 {
		return doc
	}
	var b strings.Builder
	prev := 0
	for n, a := range at {
		b.WriteString(doc[prev:a[0]])
		fmt.Fprintf(&b, "### %d of %d", n+1, len(at))
		prev = a[1]
	}
	b.WriteString(doc[prev:])
	return b.String()
}

// summaryHeading is the end of a "### N of M" line starting at i, and
// whether one does: digits of any script, and nothing after on the line.
func summaryHeading(doc string, i int) (int, bool) {
	digits := func(j int) int {
		k := j
		for k < len(doc) {
			r, w := utf8.DecodeRuneInString(doc[k:])
			if !unicode.IsDigit(r) {
				break
			}
			k += w
		}
		return k
	}
	if !strings.HasPrefix(doc[i:], "### ") {
		return 0, false
	}
	j := i + 4
	k := digits(j)
	if k == j || !strings.HasPrefix(doc[k:], " of ") {
		return 0, false
	}
	j = k + 4
	k = digits(j)
	if k == j || k < len(doc) && doc[k] != '\n' {
		return 0, false
	}
	return k, true
}
