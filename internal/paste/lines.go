package paste

import (
	"strings"
	"unicode/utf8"

	"github.com/elijahmontenegro/pipefall/internal/text"
)

// StripToolLines takes the tool lines out of a pasted conversation: a call
// or an outcome in the glyphs this tool and the terminal share (U+23BF,
// U+273B, U+25CF before a background command or a tool's name and "("),
// and the terminal's collapsed lines, which end "(ctrl+o to expand)".
func StripToolLines(s string) string {
	var keep []string
	for _, l := range text.Lines(s) {
		if !toolLine(l) {
			keep = append(keep, l)
		}
	}
	return strings.Join(keep, "\n")
}

func toolLine(line string) bool {
	if strings.HasSuffix(strings.TrimRightFunc(line, text.IsSpace), "(ctrl+o to expand)") {
		return true
	}
	s := strings.TrimLeftFunc(line, text.IsSpace)
	r, w := utf8.DecodeRuneInString(s)
	switch r {
	case 0x23bf, 0x273b:
		return true
	case 0x25cf:
		rest := strings.TrimLeftFunc(s[w:], text.IsSpace)
		if len(rest) == len(s)-w {
			return false
		}
		if after, ok := strings.CutPrefix(rest, "Background command"); ok {
			r, _ := utf8.DecodeRuneInString(after)
			if after == "" || !text.IsWord(r) {
				return true
			}
		}
		n := 0
		for n < len(rest) && (isLetter(rest[n]) || rest[n] == '_') {
			n++
		}
		return n > 0 && n < len(rest) && rest[n] == '('
	}
	return false
}

func isLetter(c byte) bool { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }

// StripPreamble takes a transcript document's preamble out of a paste: from
// its first line to the next heading, which is that transcript's own
// header and stays. A first line with no heading after it stays.
func StripPreamble(s string) string {
	lines := text.Lines(s)
	var out []string
	for i := 0; i < len(lines); {
		if isHead(text.TrimSpace(lines[i])) {
			j := i + 1
			for j < len(lines) && !heading(text.TrimSpace(lines[j])) {
				j++
			}
			if j < len(lines) {
				i = j
				continue
			}
		}
		out = append(out, lines[i])
		i++
	}
	return strings.Join(out, "\n")
}

// seams are what a seam's text holds: a compaction summary's opening, or
// what Claude Code says when a session runs out of room. A transcript is
// only ever pasted at the start of a session or just after a compaction.
var seams = []string{
	"this session is being continued from a previous conversation",
	"prompt is too long",
	"context limit reached",
	"compacted (ctrl",
}

// IsSeam reports whether s holds one of seams, in any case.
func IsSeam(s string) bool {
	for i := 0; i < len(s); i++ {
		for _, p := range seams {
			if foldsAt(s, i, p) {
				return true
			}
		}
	}
	return false
}

// foldsAt reports whether s at i holds p, a lower-case ASCII phrase, in any
// case. Besides an ASCII letter's capital, an "i" may be a dotted capital I
// or a dotless i, and an "s" a long s.
func foldsAt(s string, i int, p string) bool {
	for k := 0; k < len(p); k++ {
		if i >= len(s) {
			return false
		}
		c := s[i]
		if c < utf8.RuneSelf {
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != p[k] {
				return false
			}
			i++
			continue
		}
		r, w := utf8.DecodeRuneInString(s[i:])
		switch {
		case p[k] == 'i' && (r == 0x130 || r == 0x131), p[k] == 's' && r == 0x17f:
			i += w
		default:
			return false
		}
	}
	return true
}
