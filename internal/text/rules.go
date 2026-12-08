package text

// The rules pipefall's hooks read, cut and write text by: a text file's line
// ends, where a line ends, the white space trimmed (IsSpace and TrimSpace),
// the digits of a whole number, and the escapes of a JSON string.

import (
	"fmt"
	"os"
	"strings"
	"unicode/utf8"
)

// ReadFile reads a UTF-8 text file: bytes that are not UTF-8 are an error,
// and "\r\n" and a lone "\r" read as "\n".
func ReadFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("%s is not UTF-8", path)
	}
	return Newlines(string(data)), nil
}

// Newlines makes every "\r\n" and lone "\r" a "\n".
func Newlines(s string) string {
	if !strings.Contains(s, "\r") {
		return s
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// endsLine reports whether r ends a line: a line feed, carriage return,
// line tabulation or form feed; the separators U+001C to U+001E; next line,
// U+0085; or the line and paragraph separators, U+2028 and U+2029.
func endsLine(r rune) bool {
	switch r {
	case '\n', '\r', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
		return true
	}
	return false
}

// SplitLines splits s at every line end endsLine names, keeping each line's
// end when keepends is true. "\r\n" is one line end, and a last line end
// starts no empty line after it.
func SplitLines(s string, keepends bool) []string {
	var lines []string
	start := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if !endsLine(r) {
			i += size
			continue
		}
		end := i + size
		if r == '\r' && end < len(s) && s[end] == '\n' {
			end++
		}
		if keepends {
			lines = append(lines, s[start:end])
		} else {
			lines = append(lines, s[start:i])
		}
		start, i = end, end
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}

// ParseInt reads a whole number as a definition holds one: white space
// around it, a sign, ASCII digits, and single underscores between them.
// Digits of other scripts, and values beyond an int, are refused.
func ParseInt(s string) (int, bool) {
	s = TrimSpace(s)
	negative := false
	if s != "" && (s[0] == '+' || s[0] == '-') {
		negative = s[0] == '-'
		s = s[1:]
	}
	if s == "" || s[0] == '_' || s[len(s)-1] == '_' {
		return 0, false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '_' {
			if s[i-1] == '_' {
				return 0, false
			}
			continue
		}
		if c < '0' || c > '9' {
			return 0, false
		}
		if n > (1<<62)/10 {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	if negative {
		n = -n
	}
	return n, true
}

// QuoteJSON writes s as a JSON string with every character outside printable
// ASCII escaped: the quote, the backslash and five controls by their short
// escapes, the rest as \uXXXX in lower case, with a surrogate pair beyond
// U+FFFF.
func QuoteJSON(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			switch {
			case r >= 0x20 && r <= 0x7e:
				b.WriteByte(byte(r))
			case r < 0x10000:
				fmt.Fprintf(&b, `\u%04x`, r)
			default:
				r -= 0x10000
				fmt.Fprintf(&b, `\u%04x\u%04x`, 0xd800+(r>>10), 0xdc00+(r&0x3ff))
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
