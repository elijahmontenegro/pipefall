package paste

import (
	"strings"
	"unicode/utf8"

	"github.com/elijahmontenegro/pipefall/internal/text"
)

// QuotedTurns counts the turns of a pasted conversation in s: each place
// where, from the start of a line and past any white space, line ends
// included, a turn's mark stands (see quotedTurn). Marks reached from one
// line's start count once.
func QuotedTurns(s string) int {
	n, end := 0, 0
	for pos := 0; pos <= len(s); {
		if pos >= end {
			i := pos
			for i < len(s) {
				r, w := utf8.DecodeRuneInString(s[i:])
				if !text.IsSpace(r) {
					break
				}
				i += w
			}
			if j, ok := turnMarkAt(s, i); ok {
				n++
				end = j
			}
		}
		k := strings.IndexByte(s[pos:], '\n')
		if k < 0 {
			break
		}
		pos += k + 1
	}
	return n
}

// turnMarkAt reports whether a turn's mark starts at byte i of s, and gives
// the byte after it. White space inside a mark may cross line ends.
func turnMarkAt(s string, i int) (int, bool) {
	rest := s[i:]
	for _, g := range []string{"\U0000276F", "\U000025CF", "\U000023BF", "\U0000273B", "\U0000203B"} {
		if strings.HasPrefix(rest, g) {
			return i + len(g), true
		}
	}
	then := func(j int, words ...string) (int, bool) {
		for j < len(s) {
			r, w := utf8.DecodeRuneInString(s[j:])
			if !text.IsSpace(r) {
				break
			}
			j += w
		}
		for _, w := range words {
			if strings.HasPrefix(s[j:], w) {
				return j + len(w), true
			}
		}
		return 0, false
	}
	switch {
	case strings.HasPrefix(rest, "#"):
		h := 0
		for h < len(rest) && rest[h] == '#' {
			h++
		}
		if h > 4 {
			return 0, false
		}
		return then(i+h, "\U0001F464", "\U0001F916")
	case strings.HasPrefix(rest, ">"):
		return then(i+1, "\U0001F4AD")
	case strings.HasPrefix(rest, "\U00002705"):
		return then(i+len("\U00002705"), "Result")
	case strings.HasPrefix(rest, "\U0001F4C4"):
		return then(i+len("\U0001F4C4"), "Create file")
	case strings.HasPrefix(rest, "**\U0001F527"):
		return i + len("**\U0001F527"), true
	}
	return 0, false
}
