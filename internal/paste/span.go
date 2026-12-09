package paste

import (
	"strings"
	"unicode/utf8"

	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// ElidedNote opens the line that stands in for a pasted conversation.
const ElidedNote = "[pasted transcript elided"

// Resuming is the line older transcripts ended with, which a pasted one, or
// one an older hook inserted, still holds. Transcripts no longer have it.
const Resuming = "[Claude Resuming...]"

// QuotedMinMarkers is how many turn markers and header lines a paste must
// carry before the span reaches its outermost ones.
const QuotedMinMarkers = 40

// Span is a run of a text's lines to elide, Lo to Hi, counted from 0, and
// how many characters they hold joined by "\n".
type Span struct {
	Lo, Hi, Chars int
}

// Covered is the run of s's lines the session already holds, by corpus,
// and whether there is one. It runs from the first line to the last whose
// shingles the session mostly holds, so that the user's own words around a
// paste stay, and widens over the transcript's own furniture: back to a
// document's first line before it, out to the outermost turn markers when
// there are QuotedMinMarkers of them, and over blank lines, markers and
// header lines at either end.
func Covered(s string, corpus *Set) (Span, bool) {
	lines := text.Lines(s)
	lo, hi := -1, -1
	for i, l := range lines {
		if len(wordsOf(l).ends) < ShingleWords {
			continue
		}
		if g := Shingles(l); len(g) > 0 && corpus.share(g, CoveredLine) {
			if lo < 0 {
				lo = i
			}
			hi = i
		}
	}
	if lo < 0 {
		return Span{}, false
	}
	for i := 0; i < lo; i++ {
		if isHead(text.TrimSpace(lines[i])) {
			lo = i
			break
		}
	}
	var marks []int
	for i, l := range lines {
		if quotedTurn(l) || headerField(l) || text.TrimSpace(l) == Resuming {
			marks = append(marks, i)
		}
	}
	if len(marks) >= QuotedMinMarkers {
		lo, hi = min(lo, marks[0]), max(hi, marks[len(marks)-1])
	}
	furniture := func(l string) bool {
		t := text.TrimSpace(l)
		return t == "" || quotedTurn(l) || headerField(l) || t == Resuming
	}
	for lo > 0 && furniture(lines[lo-1]) {
		lo--
	}
	for hi+1 < len(lines) && furniture(lines[hi+1]) {
		hi++
	}
	return Span{lo, hi, text.Len(strings.Join(lines[lo:hi+1], "\n"))}, true
}

// Elide is s with the span's lines made one note, and how many characters
// the span held. When the span is all of s, nothing is left: a note about a
// copy of what the reader is reading would say nothing.
func Elide(s string, sp Span) (string, int) {
	lines := text.Lines(s)
	if sp.Lo == 0 && sp.Hi >= len(lines)-1 {
		return "", sp.Chars
	}
	note := ElidedNote + " \U00002014 " + text.Commas(int64(sp.Hi-sp.Lo+1)) + " lines already in this transcript]"
	out := append(append(lines[:sp.Lo:sp.Lo], note), lines[min(sp.Hi+1, len(lines)):]...)
	return strings.Join(out, "\n"), sp.Chars
}

// isHead reports whether line is the first line of a transcript document.
func isHead(line string) bool {
	for _, head := range logs.PreambleHeads {
		if line == head {
			return true
		}
	}
	return false
}

// startsWithHead reports whether s opens with a transcript document's first
// line.
func startsWithHead(s string) bool {
	for _, head := range logs.PreambleHeads {
		if strings.HasPrefix(s, head) {
			return true
		}
	}
	return false
}

// hashes counts the "#" s opens with.
func hashes(s string) int {
	n := 0
	for n < len(s) && s[n] == '#' {
		n++
	}
	return n
}

// quotedTurn reports whether line opens a turn of a pasted conversation:
// after white space, one of the glyphs this tool and the terminal write
// (U+276F, U+25CF, U+23BF, U+273B, U+203B), or the headings, bullets and
// emoji other exporters write before a speaker, a thought, a result or a
// file.
func quotedTurn(line string) bool {
	s := strings.TrimLeftFunc(line, text.IsSpace)
	r, w := utf8.DecodeRuneInString(s)
	after := strings.TrimLeftFunc(s[w:], text.IsSpace)
	switch r {
	case 0x276f, 0x25cf, 0x23bf, 0x273b, 0x203b:
		return true
	case '#':
		n := hashes(s)
		if n > 4 {
			return false
		}
		rest := strings.TrimLeftFunc(s[n:], text.IsSpace)
		return strings.HasPrefix(rest, "\U0001f464") || strings.HasPrefix(rest, "\U0001f916")
	case '>':
		return strings.HasPrefix(after, "\U0001f4ad")
	case 0x2705:
		return strings.HasPrefix(after, "Result")
	case 0x1f4c4:
		return strings.HasPrefix(after, "Create file")
	case '*':
		return strings.HasPrefix(s, "**\U0001f527")
	}
	return false
}

// headerFields are the fields of the header this tool writes above a
// session.
var headerFields = []string{"project", "session", "source", "when", "tools used", "skills", "files changed"}

// headerField reports whether line is a markdown heading of one to three
// "#", or a field of a session's header.
func headerField(line string) bool {
	s := strings.TrimLeftFunc(line, text.IsSpace)
	if heading(s) {
		return true
	}
	if rest, ok := strings.CutPrefix(s, "- "); ok {
		for _, f := range headerFields {
			if strings.HasPrefix(rest, f) && strings.HasPrefix(rest[len(f):], ":") {
				return true
			}
		}
	}
	return false
}

// heading reports whether s opens with one to three "#", a space and a
// character that is not white space.
func heading(s string) bool {
	n := hashes(s)
	if n < 1 || n > 3 || n >= len(s) || s[n] != ' ' {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s[n+1:])
	return n+1 < len(s) && !text.IsSpace(r)
}
