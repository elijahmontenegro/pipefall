package main

import (
	"fmt"
	"hash/fnv"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/elijahmontenegro/pipefall/internal/text"
)

// A document is read as a list of blocks, each a part a reader would point
// at: a session's header, a summary, a heading, a prompt, what the
// assistant said, a tool call and what it returned, an event such as an
// interruption or a compaction, a gap of days, the resume line an older
// build ended a document with, a line of the log that could not be read. A line that opens none of these, blank lines
// included, goes on with the block before it.
//
// Two documents are compared block by block, their text exactly, and what
// is reported is what a reader would notice: a block missing, one extra, one
// moved, an elision made in one and not the other, words that differ,
// spacing that differs, or a difference in the document's structure.
type block struct {
	kind   string
	line   int // the file's line number of the block's first line
	text   string
	elided bool
}

// The marks around what a hook appended to a transcript it inserted.
const appendixOpen, appendixClose = "\U0000E003", "\U0000E004"

// The kinds of block.
const (
	header  = "header"
	summary = "summary"
	heading = "heading"
	prompt  = "prompt"
	speech  = "speech"
	call    = "call"
	result  = "result"
	event   = "event"
	gap     = "gap"
	resume  = "resume"
	broken  = "unparseable"
	other   = "text"
)

// structural kinds are counted, and a difference in their counts is a
// difference in the document's structure.
var structural = []string{header, summary, heading, gap, event, resume, broken}

// events are the lines that begin with the corner mark (U+23BF) and mark
// something that happened rather than a call.
var events = []string{"Interrupted", "Session compacted", "Context limit", "[inserted"}

// parse reads the lines of a document's body into blocks. first is the
// file's line number of lines[0].
func parse(lines []string, first int) []block {
	var out []block
	inHeader := false
	for i, line := range lines {
		n := first + i
		kind := ""
		body := line
		switch {
		case strings.HasPrefix(line, "# "):
			kind = header
		case strings.HasPrefix(line, "### "):
			kind = summary
		case strings.HasPrefix(line, "## "):
			kind = heading
		case strings.HasPrefix(line, "\U0000276F"):
			kind, body = prompt, strings.TrimPrefix(line, "\U0000276F")
		case strings.HasPrefix(line, "\U000025CF "):
			kind, body = speech, strings.TrimPrefix(line, "\U000025CF ")
		case strings.HasPrefix(line, "\U000023BF "):
			kind, body = call, strings.TrimPrefix(line, "\U000023BF ")
			for _, e := range events {
				if strings.HasPrefix(body, e) {
					kind = event
				}
			}
		case strings.HasPrefix(line, "  \U000023BF") && !inHeader:
			kind, body = result, strings.TrimPrefix(line, "  \U000023BF")
		case strings.HasPrefix(line, "--- ") && strings.HasSuffix(line, " ---"):
			kind = gap
		case line == "[Claude Resuming...]":
			kind = resume
		case strings.HasPrefix(line, "[unparseable line ") && strings.HasSuffix(line, "]"):
			kind = broken
		}
		if line == "" {
			inHeader = false
		}
		if kind == "" {
			if len(out) == 0 {
				if strings.TrimSpace(line) == "" {
					continue
				}
				out = append(out, block{kind: other, line: n})
			}
			out[len(out)-1].text += "\n" + line
			continue
		}
		inHeader = kind == header
		out = append(out, block{kind: kind, line: n, text: body})
	}
	for i := range out {
		b := &out[i]
		switch b.kind {
		case prompt, speech, call, result, other:
			b.elided = strings.Contains(b.text, "\U00002026") || strings.Contains(b.text, "[... elided")
		}
	}
	return out
}

// words is a block's text with its spacing evened out.
func (b block) words() string { return strings.Join(strings.Fields(b.text), " ") }

// key is what makes two blocks the same: their kind and their text.
func (b block) key() uint64 {
	h := fnv.New64a()
	h.Write([]byte(b.kind))
	h.Write([]byte{0})
	h.Write([]byte(b.text))
	return h.Sum64()
}

// ident is what makes two blocks the same block written differently: their
// kind and how their text begins, before anything an elision could cut.
func (b block) ident() string {
	t := b.words()
	if i := strings.IndexAny(t, "\U00002026["); i >= 0 {
		t = t[:i]
	}
	return b.kind + "\x00" + text.Head(t, 24)
}

// finding is one kind of difference, counted, with where it first is on
// each side.
type finding struct {
	what  string
	count int
	lineA int // 0 when the side has no such block
	lineB int
	shown []string
	// why says where the first pair of blocks first differs, by position
	// and code point only.
	why string
	// near is, for a block on one side only, the line of the other side's
	// next matched block, before which it would stand; 0 at the end.
	near int
}

// whereDiffer says where two texts first differ: the line and rune within
// the block, and the code point and its category on each side, or the end
// of one. It names no word.
func whereDiffer(a, b string) string {
	line, col := 1, 1
	for {
		ra, wa := utf8.DecodeRuneInString(a)
		rb, wb := utf8.DecodeRuneInString(b)
		if wa == 0 || wb == 0 || ra != rb {
			return fmt.Sprintf("line %d of the block, rune %d: A %s, B %s", line, col, codePoint(ra, wa), codePoint(rb, wb))
		}
		if ra == '\n' {
			line, col = line+1, 0
		}
		col++
		a, b = a[wa:], b[wb:]
	}
}

func codePoint(r rune, w int) string {
	if w == 0 {
		return "its end"
	}
	for _, c := range []struct {
		name string
		t    *unicode.RangeTable
	}{{"Lu", unicode.Lu}, {"Ll", unicode.Ll}, {"Lo", unicode.Lo}, {"Nd", unicode.Nd}, {"Zs", unicode.Zs}, {"Cc", unicode.Cc}, {"Cf", unicode.Cf}, {"Co", unicode.Co}, {"P", unicode.P}, {"S", unicode.S}, {"M", unicode.M}} {
		if unicode.Is(c.t, r) {
			return fmt.Sprintf("U+%04X (%s)", r, c.name)
		}
	}
	return fmt.Sprintf("U+%04X", r)
}

// compareBlocks aligns two documents' blocks and says how they differ.
func compareBlocks(a, b []block, show bool) []*finding {
	ka := make([]uint64, len(a))
	kb := make([]uint64, len(b))
	for i := range a {
		ka[i] = a[i].key()
	}
	for i := range b {
		kb[i] = b[i].key()
	}
	pairs := align(ka, kb)

	found := map[string]*finding{}
	var order []string
	// note counts a finding; near is the line on the side that lacks the
	// block where it would stand, for a block on one side only.
	note := func(what string, ia, ib, near int) {
		f := found[what]
		if f == nil {
			f = &finding{what: what}
			found[what] = f
			order = append(order, what)
		}
		f.count++
		if f.count == 1 {
			if ia >= 0 {
				f.lineA = a[ia].line
			}
			if ib >= 0 {
				f.lineB = b[ib].line
			}
			if ia >= 0 && ib >= 0 {
				f.why = whereDiffer(a[ia].text, b[ib].text)
			}
			f.near = near
		}
		if show && len(f.shown) < 3 {
			s := "   "
			if ia >= 0 {
				s += fmt.Sprintf(" A:%d %q", a[ia].line, a[ia].text)
			}
			if ib >= 0 {
				s += fmt.Sprintf(" B:%d %q", b[ib].line, b[ib].text)
			}
			f.shown = append(f.shown, s)
		}
	}

	// What lies between two matched blocks is settled in four passes. On
	// each side of a stretch, blocks that begin alike are one block written
	// differently; then a block whose twin is left anywhere on the other side
	// has moved; then blocks of one kind in one stretch, in order, are one
	// block reworded; and what is left is missing or extra.
	type stretch struct {
		a, b       []int
		endA, endB int // the matched blocks after the stretch
	}
	var stretches []stretch
	pa, pb := 0, 0
	for _, p := range append(pairs, [2]int{len(a), len(b)}) {
		s := stretch{endA: p[0], endB: p[1]}
		for ; pa < p[0]; pa++ {
			s.a = append(s.a, pa)
		}
		for ; pb < p[1]; pb++ {
			s.b = append(s.b, pb)
		}
		if len(s.a)+len(s.b) > 0 {
			stretches = append(stretches, s)
		}
		pa, pb = p[0]+1, p[1]+1
	}
	lineOf := func(bs []block, i int) int {
		if i < len(bs) {
			return bs[i].line
		}
		return 0
	}
	usedA, usedB := map[int]bool{}, map[int]bool{}
	pairUp := func(s stretch, same func(i, j int) bool, what func(i, j int) string) {
		for _, i := range s.a {
			if usedA[i] {
				continue
			}
			for _, j := range s.b {
				if !usedB[j] && same(i, j) {
					usedA[i], usedB[j] = true, true
					note(what(i, j), i, j, 0)
					break
				}
			}
		}
	}
	reworded := func(i, j int) string {
		switch {
		case a[i].words() == b[j].words():
			return "spacing differs (" + a[i].kind + ")"
		case a[i].elided != b[j].elided:
			return "elision differs (" + a[i].kind + ")"
		}
		return "text differs (" + a[i].kind + ")"
	}
	for _, s := range stretches {
		pairUp(s, func(i, j int) bool { return a[i].ident() == b[j].ident() }, reworded)
	}
	waiting := map[uint64][]int{}
	for _, s := range stretches {
		for _, j := range s.b {
			if !usedB[j] {
				waiting[kb[j]] = append(waiting[kb[j]], j)
			}
		}
	}
	for _, s := range stretches {
		for _, i := range s.a {
			if js := waiting[ka[i]]; !usedA[i] && len(js) > 0 {
				waiting[ka[i]] = js[1:]
				usedA[i], usedB[js[0]] = true, true
				note("moved ("+a[i].kind+")", i, js[0], 0)
			}
		}
	}
	for _, s := range stretches {
		pairUp(s, func(i, j int) bool { return a[i].kind == b[j].kind }, reworded)
	}
	for _, s := range stretches {
		for _, i := range s.a {
			if !usedA[i] {
				note("missing on B ("+a[i].kind+")", i, -1, lineOf(b, s.endB))
			}
		}
		for _, j := range s.b {
			if !usedB[j] {
				note("extra on B ("+b[j].kind+")", -1, j, lineOf(a, s.endA))
			}
		}
	}

	// The structure: how many of each structural block each side has.
	for _, kind := range structural {
		na, nb := count(a, kind), count(b, kind)
		if na != nb {
			what := fmt.Sprintf("structure: %d %s blocks against %d", na, kind, nb)
			found[what] = &finding{what: what, count: 1}
			order = append(order, what)
		}
	}
	out := make([]*finding, 0, len(order))
	for _, w := range order {
		out = append(out, found[w])
	}
	return out
}

func count(bs []block, kind string) int {
	n := 0
	for _, b := range bs {
		if b.kind == kind {
			n++
		}
	}
	return n
}

// align matches equal keys of a and b in order, as a patience diff does:
// the common ends first, then the keys found once on each side as anchors,
// the longest run of them in order, and the same again between anchors.
// Where nothing is unique it falls back to the longest common subsequence
// when that is small enough to compute, and to no match when not.
func align(a, b []uint64) [][2]int {
	var out [][2]int
	var walk func(a0, a1, b0, b1 int)
	walk = func(a0, a1, b0, b1 int) {
		for a0 < a1 && b0 < b1 && a[a0] == b[b0] {
			out = append(out, [2]int{a0, b0})
			a0, b0 = a0+1, b0+1
		}
		var tail [][2]int
		for a1 > a0 && b1 > b0 && a[a1-1] == b[b1-1] {
			a1, b1 = a1-1, b1-1
			tail = append(tail, [2]int{a1, b1})
		}
		defer func() {
			slices.Reverse(tail)
			out = append(out, tail...)
		}()
		if a0 == a1 || b0 == b1 {
			return
		}
		anchors := unique(a, b, a0, a1, b0, b1)
		if len(anchors) == 0 {
			out = append(out, lcs(a, b, a0, a1, b0, b1)...)
			return
		}
		pa, pb := a0, b0
		for _, p := range anchors {
			walk(pa, p[0], pb, p[1])
			out = append(out, p)
			pa, pb = p[0]+1, p[1]+1
		}
		walk(pa, a1, pb, b1)
	}
	walk(0, len(a), 0, len(b))
	return out
}

// unique is the longest run, in order on both sides, of the keys that occur
// once in a[a0:a1] and once in b[b0:b1].
func unique(a, b []uint64, a0, a1, b0, b1 int) [][2]int {
	type seen struct{ na, nb, ia, ib int }
	m := map[uint64]*seen{}
	for i := a0; i < a1; i++ {
		s := m[a[i]]
		if s == nil {
			s = &seen{}
			m[a[i]] = s
		}
		s.na++
		s.ia = i
	}
	for j := b0; j < b1; j++ {
		if s := m[b[j]]; s != nil {
			s.nb++
			s.ib = j
		}
	}
	var cand [][2]int
	for _, s := range m {
		if s.na == 1 && s.nb == 1 {
			cand = append(cand, [2]int{s.ia, s.ib})
		}
	}
	sort.Slice(cand, func(i, j int) bool { return cand[i][0] < cand[j][0] })
	// The longest increasing run of b's positions, by patience sorting.
	var piles []int
	prev := make([]int, len(cand))
	for k, c := range cand {
		at := sort.Search(len(piles), func(p int) bool { return cand[piles[p]][1] >= c[1] })
		if at > 0 {
			prev[k] = piles[at-1]
		} else {
			prev[k] = -1
		}
		if at == len(piles) {
			piles = append(piles, k)
		} else {
			piles[at] = k
		}
	}
	if len(piles) == 0 {
		return nil
	}
	run := make([][2]int, len(piles))
	for k, i := len(piles)-1, piles[len(piles)-1]; k >= 0; k, i = k-1, prev[i] {
		run[k] = cand[i]
	}
	return run
}

// lcsLimit is the largest table lcs computes: past it, a stretch with no
// anchor in it is left unmatched.
const lcsLimit = 4_000_000

func lcs(a, b []uint64, a0, a1, b0, b1 int) [][2]int {
	n, m := a1-a0, b1-b0
	if n*m > lcsLimit {
		return nil
	}
	t := make([][]int32, n+1)
	for i := range t {
		t[i] = make([]int32, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[a0+i] == b[b0+j] {
				t[i][j] = t[i+1][j+1] + 1
			} else {
				t[i][j] = max(t[i+1][j], t[i][j+1])
			}
		}
	}
	var out [][2]int
	for i, j := 0, 0; i < n && j < m; {
		switch {
		case a[a0+i] == b[b0+j]:
			out = append(out, [2]int{a0 + i, b0 + j})
			i, j = i+1, j+1
		case t[i+1][j] >= t[i][j+1]:
			i++
		default:
			j++
		}
	}
	return out
}
