package text

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// The renderer tests a few ASCII phrases in any case, in two ways that part
// on a handful of letters. A case-blind pattern lets
// an "i" be a capital I with a dot or a dotless i, an "s" a long s, and a
// "k" the Kelvin sign; lowering the text first turns the capital I with a
// dot into an "i" and a combining dot, so it matches no "i" but the last.

// foldsTo reports whether r matches c, an ASCII lower-case letter or other
// ASCII character, in a case-blind pattern.
func foldsTo(r rune, c byte) bool {
	if r < utf8.RuneSelf {
		if 'A' <= r && r <= 'Z' {
			r += 'a' - 'A'
		}
		return r == rune(c)
	}
	return unicode.ToLower(r) == rune(c) || c == 'i' && r == 0x131 || c == 's' && r == 0x17f
}

// FoldAt reports whether s at byte i holds p, an ASCII phrase in lower case,
// as a case-blind pattern matches it, and gives the byte after it.
func FoldAt(s string, i int, p string) (int, bool) {
	for k := 0; k < len(p); k++ {
		if i >= len(s) {
			return 0, false
		}
		r, w := utf8.DecodeRuneInString(s[i:])
		if !foldsTo(r, p[k]) {
			return 0, false
		}
		i += w
	}
	return i, true
}

// IndexFold is the byte index of the first place s holds p, an ASCII phrase
// in lower case, as a case-blind pattern finds it, or -1.
func IndexFold(s, p string) int {
	for i := 0; i < len(s); {
		if _, ok := FoldAt(s, i, p); ok {
			return i
		}
		_, w := utf8.DecodeRuneInString(s[i:])
		i += w
	}
	return -1
}

// HasPrefixLower reports whether s, lowered, opens with p, an ASCII phrase
// in lower case.
func HasPrefixLower(s, p string) bool {
	i := 0
	for k := 0; k < len(p); k++ {
		if i >= len(s) {
			return false
		}
		r, w := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == 0x130:
			// Lowered, it is an "i" and a combining dot above.
			if p[k] != 'i' || k != len(p)-1 {
				return false
			}
		case r < utf8.RuneSelf:
			if 'A' <= r && r <= 'Z' {
				r += 'a' - 'A'
			}
			if r != rune(p[k]) {
				return false
			}
		case unicode.ToLower(r) != rune(p[k]):
			return false
		}
		i += w
	}
	return true
}

// Lower is s in lower case, each character by its own lower case, except
// that U+0130, a capital I with a dot above, becomes two: an i and a
// combining dot above. A capital sigma becomes U+03C3 even at a word's end,
// never the final form U+03C2.
func Lower(s string) string {
	return strings.ToLower(strings.ReplaceAll(s, "\U00000130", "i\U00000307"))
}
