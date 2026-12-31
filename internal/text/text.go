// Package text holds the small text rules pipefall shares: lengths and cuts
// counted in runes, so that a limit means the same for any script, lines,
// numbers grouped by thousands, and reading a log line by line; and, in
// rules.go, the exact rules its hooks read, cut and write text by.
package text

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Len is the number of runes in s.
func Len(s string) int { return utf8.RuneCountInString(s) }

// Head is the first n runes of s, or all of s when it has no more.
func Head(s string, n int) string {
	if n <= 0 {
		return ""
	}
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

// Tail is the last n runes of s, or all of s when it has no more.
func Tail(s string, n int) string {
	if n <= 0 {
		return ""
	}
	i := len(s)
	for ; n > 0 && i > 0; n-- {
		_, w := utf8.DecodeLastRuneInString(s[:i])
		i -= w
	}
	return s[i:]
}

// Lines splits s into lines at "\n", "\r\n" or a lone "\r", the line ends
// text may carry. A line end at the very end of s does not start another,
// empty line, so "a\n" is one line and "" is none.
func Lines(s string) []string {
	var lines []string
	for s != "" {
		i := strings.IndexAny(s, "\r\n")
		if i < 0 {
			lines = append(lines, s)
			break
		}
		lines = append(lines, s[:i])
		if s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n' {
			i++
		}
		s = s[i+1:]
	}
	return lines
}

// IsSpace reports whether r is white space: Unicode's, and the four
// separators U+001C to U+001F.
func IsSpace(r rune) bool { return unicode.IsSpace(r) || r >= 0x1c && r <= 0x1f }

// IsWord reports whether r is part of a word: a letter, a number or "_".
func IsWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) }

// TrimSpace is s without the white space at either end.
func TrimSpace(s string) string { return strings.TrimFunc(s, IsSpace) }

// Fields are the words of s between runs of white space.
func Fields(s string) []string { return strings.FieldsFunc(s, IsSpace) }

// Squeeze is s's words joined by single spaces: every run of white space,
// line ends included, made one space, and none at the ends.
func Squeeze(s string) string { return strings.Join(Fields(s), " ") }

// Shorten is s cut to n runes, with an ellipsis (U+2026) after the cut when
// it cut anything.
func Shorten(s string, n int) string {
	if Len(s) <= n {
		return s
	}
	return Head(s, n) + "\U00002026"
}

// PadRight is s with spaces after it to make n runes, or s when it has as
// many already.
func PadRight(s string, n int) string {
	if k := Len(s); k < n {
		return s + strings.Repeat(" ", n-k)
	}
	return s
}

// PadLeft is s with spaces before it to make n runes.
func PadLeft(s string, n int) string {
	if k := Len(s); k < n {
		return strings.Repeat(" ", n-k) + s
	}
	return s
}

// Commas writes n with a comma between each group of three digits:
// 1234567 is "1,234,567".
func Commas(n int64) string {
	s := strconv.FormatInt(n, 10)
	sign := ""
	if n < 0 {
		sign, s = "-", s[1:]
	}
	if len(s) <= 3 {
		return sign + s
	}
	var b strings.Builder
	b.WriteString(sign)
	head := len(s) % 3
	if head == 0 {
		head = 3
	}
	b.WriteString(s[:head])
	for i := head; i < len(s); i += 3 {
		b.WriteByte(',')
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

// ErrStop, returned by EachLine's function, ends the reading without an
// error.
var ErrStop = errors.New("text: stop")

// EachLine calls fn with each line of r, without its "\n" or "\r\n", and the
// line's number from 1. The bytes are r's own, undecoded, and fn may keep
// them only until it returns. A line may be of any length. EachLine returns
// fn's error, or nil when fn returns ErrStop.
func EachLine(r io.Reader, fn func(line []byte, n int) error) error {
	br := bufio.NewReaderSize(r, 1<<20)
	var long []byte
	for n := 1; ; n++ {
		line, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			long = append(long[:0], line...)
			for errors.Is(err, bufio.ErrBufferFull) {
				line, err = br.ReadSlice('\n')
				long = append(long, line...)
			}
			line = long
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if len(line) == 0 && errors.Is(err, io.EOF) {
			return nil
		}
		line = bytes.TrimSuffix(line, []byte("\n"))
		line = bytes.TrimSuffix(line, []byte("\r"))
		if ferr := fn(line, n); ferr != nil {
			if errors.Is(ferr, ErrStop) {
				return nil
			}
			return ferr
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
	}
}

// Ago is how long ago something was, in the largest unit that fits in it at least once:
// "26 seconds ago".
func Ago(d time.Duration) string {
	for _, unit := range []struct {
		of   time.Duration
		name string
	}{{24 * time.Hour, "day"}, {time.Hour, "hour"}, {time.Minute, "minute"}, {time.Second, "second"}} {
		switch n := int64(d / unit.of); {
		case n == 1:
			return "1 " + unit.name + " ago"
		case n > 1:
			return fmt.Sprintf("%d %ss ago", n, unit.name)
		}
	}
	return "just now"
}
