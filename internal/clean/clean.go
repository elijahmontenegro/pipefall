// Package clean makes the text of a message readable before the transcript
// prints it. It unwraps the envelopes the harness puts around text, labels
// the files a message carries inline, drops the CLI's own tags, and repairs
// what a terminal or the wrong codec did to it; and it cuts a program
// embedded in a shell command down to the command that ran it.
package clean

import (
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/elijahmontenegro/pipefall/internal/text"
)

// Ellipsis stands where content was cut out of a tool call: one character,
// no measurements.
const Ellipsis = "\U00002026"

// Tags strips the CLI's own tags out of a message's text: a file attached
// inline becomes a label, a system reminder goes whole, the inline tags of
// shell input and output go and keep what they hold, and every envelope is
// unwrapped. Then the text is repaired.
func Tags(s string) string {
	s = LabelAttachments(s)
	s = dropReminders(s)
	s = dropInlineTags(s)
	return Repair(Unwrap(s))
}

// dropReminders takes each system reminder out whole, with the white space
// after it.
func dropReminders(s string) string {
	const open, close = "<system-reminder>", "</system-reminder>"
	var b strings.Builder
	last := 0
	for from := 0; ; {
		i := strings.Index(s[from:], open)
		if i < 0 {
			break
		}
		i += from
		j := strings.Index(s[i+len(open):], close)
		if j < 0 {
			break
		}
		end := i + len(open) + j + len(close)
		end = len(s) - len(strings.TrimLeftFunc(s[end:], text.IsSpace))
		b.WriteString(s[last:i])
		last, from = end, end
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// inlineTags are tags that sit inside a line, where Unwrap would not reach
// them: they go, and what they hold stays.
var inlineTags = []string{"bash-input", "bash-stdout", "bash-stderr", "tool_use_error", "local-command-stdout", "local-command-caveat"}

func dropInlineTags(s string) string {
	var b strings.Builder
	last := 0
	for i := 0; i < len(s); i++ {
		if s[i] != '<' {
			continue
		}
		j := i + 1
		if j < len(s) && s[j] == '/' {
			j++
		}
		for _, name := range inlineTags {
			if strings.HasPrefix(s[j:], name) && strings.HasPrefix(s[j+len(name):], ">") {
				b.WriteString(s[last:i])
				last = j + len(name) + 1
				i = last - 1
				break
			}
		}
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// Unwrap takes the harness's envelopes off text and keeps everything they
// hold. An envelope is known by its shape, not its name: a tag whose name is
// lower-case words joined by "-" or "_", opening a line outside a fenced
// code block, with a matching close tag ending a line somewhere in the text.
// Its open tags at the starts of lines go, and its close tags at the ends of
// lines, with the spaces after them.
func Unwrap(s string) string {
	if !strings.Contains(s, "<") {
		return s
	}
	fences := fencesOf(s)
	var names []string
	checked := map[string]bool{}
	for i := 0; i < len(s); {
		if name, end, ok := tagAt(s, i); ok {
			if sort.SearchInts(fences, i)%2 == 0 && !checked[name] {
				checked[name] = true
				if _, ok := closeAt(s, name, 0); ok {
					names = append(names, name)
				}
			}
			i = end
		}
		next := strings.IndexByte(s[i:], '\n')
		if next < 0 {
			break
		}
		i += next + 1
	}
	for _, name := range names {
		s = dropOpens(s, name)
		s = dropCloses(s, name)
	}
	return s
}

// fencesOf are the byte offsets of the "```" runs in s, read left to right
// without overlapping.
func fencesOf(s string) []int {
	var out []int
	for i := 0; ; {
		j := strings.Index(s[i:], "```")
		if j < 0 {
			return out
		}
		out = append(out, i+j)
		i += j + 3
	}
}

func isLower(c byte) bool { return 'a' <= c && c <= 'z' }
func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// tagAt reads an envelope's open tag at s[i]: "<" and a name, then ">", or
// white space and up to 400 characters other than ">" and "\n" before the
// ">". It gives the name and where the tag ends.
func tagAt(s string, i int) (name string, end int, ok bool) {
	if i+1 >= len(s) || s[i] != '<' || !isLower(s[i+1]) {
		return "", 0, false
	}
	j := i + 2
	for j < len(s) && (isLower(s[j]) || isDigit(s[j])) {
		j++
	}
	for j+1 < len(s) && (s[j] == '-' || s[j] == '_') && (isLower(s[j+1]) || isDigit(s[j+1])) {
		j += 2
		for j < len(s) && (isLower(s[j]) || isDigit(s[j])) {
			j++
		}
	}
	if j >= len(s) {
		return "", 0, false
	}
	if s[j] == '>' {
		return s[i+1 : j], j + 1, true
	}
	r, w := utf8.DecodeRuneInString(s[j:])
	if !text.IsSpace(r) {
		return "", 0, false
	}
	k := j + w
	for n := 0; n < 400 && k < len(s) && s[k] != '>' && s[k] != '\n'; n++ {
		_, w := utf8.DecodeRuneInString(s[k:])
		k += w
	}
	if k < len(s) && s[k] == '>' {
		return s[i+1 : j], k + 1, true
	}
	return "", 0, false
}

// closeAt finds the first close tag of name at or after from that ends its
// line, with only spaces and tabs after it. It gives where the tag starts.
func closeAt(s, name string, from int) (int, bool) {
	tag := "</" + name + ">"
	for {
		i := strings.Index(s[from:], tag)
		if i < 0 {
			return 0, false
		}
		i += from
		e := i + len(tag)
		for e < len(s) && (s[e] == ' ' || s[e] == '\t') {
			e++
		}
		if e == len(s) || s[e] == '\n' {
			return i, true
		}
		from = i + 1
	}
}

// dropOpens takes out each open tag of name that starts a line.
func dropOpens(s, name string) string {
	var b strings.Builder
	last := 0
	for i := 0; i < len(s); {
		if n, end, ok := tagAt(s, i); ok && n == name {
			b.WriteString(s[last:i])
			last, i = end, end
		}
		next := strings.IndexByte(s[i:], '\n')
		if next < 0 {
			break
		}
		i += next + 1
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// dropCloses takes out each close tag of name that ends a line, with the
// spaces and tabs after it.
func dropCloses(s, name string) string {
	var b strings.Builder
	last := 0
	tag := "</" + name + ">"
	for from := 0; ; {
		i, ok := closeAt(s, name, from)
		if !ok {
			break
		}
		e := i + len(tag)
		for e < len(s) && (s[e] == ' ' || s[e] == '\t') {
			e++
		}
		b.WriteString(s[last:i])
		last, from = e, e
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// LabelAttachments puts a label in place of each file attached inline, as
// Claude Code delivers one: "<attachment ... name="NAME" ...>BODY</attachment>"
// becomes "[attachment: NAME, N bytes]", N being the body's characters.
func LabelAttachments(s string) string {
	const open = "<attachment"
	if !strings.Contains(s, open) {
		return s
	}
	var b strings.Builder
	last := 0
	for from := 0; ; {
		p := strings.Index(s[from:], open)
		if p < 0 {
			break
		}
		p += from
		name, body, end, ok := attachmentAt(s, p+len(open))
		if !ok {
			from = p + 1
			continue
		}
		b.WriteString(s[last:p])
		b.WriteString("[attachment: " + name + ", " + text.Commas(int64(text.Len(body))) + " bytes]")
		last, from = end, end
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// attachmentAt reads the rest of an attachment whose "<attachment" ends at
// q: the first attribute "name=" in its tag, after a character that is no
// part of a word, quoted; the tag's ">"; and the body up to the first
// "</attachment>".
func attachmentAt(s string, q int) (name, body string, end int, ok bool) {
	if r, _ := utf8.DecodeRuneInString(s[q:]); q < len(s) && text.IsWord(r) {
		return "", "", 0, false
	}
	gt := strings.IndexByte(s[q:], '>')
	if gt < 0 {
		return "", "", 0, false
	}
	for k := q; k <= q+gt; k++ {
		if !strings.HasPrefix(s[k:], "name=") {
			continue
		}
		if r, _ := utf8.DecodeLastRuneInString(s[:k]); text.IsWord(r) {
			continue
		}
		qa := k + len("name=")
		if qa >= len(s) || s[qa] != '"' && s[qa] != '\'' {
			continue
		}
		qe := strings.IndexAny(s[qa+1:], "\"'")
		if qe <= 0 {
			continue
		}
		qe += qa + 1
		tagEnd := strings.IndexByte(s[qe+1:], '>')
		if tagEnd < 0 {
			continue
		}
		start := qe + 1 + tagEnd + 1
		closing := strings.Index(s[start:], "</attachment>")
		if closing < 0 {
			continue
		}
		return s[qa+1 : qe], s[start : start+closing], start + closing + len("</attachment>"), true
	}
	return "", "", 0, false
}

// mojibakePairs are UTF-8 read as cp1252, longest first: the three-character
// forms share their starts with the two-character ones.
var mojibakePairs = [][2]string{
	{"\U000000e2\U000020ac\U00002122", "\U00002019"},
	{"\U000000e2\U000020ac\U00000153", "\U0000201c"},
	{"\U000000e2\U000020ac\U0000009d", "\U0000201d"},
	{"\U000000e2\U000020ac\U0000201d", "\U00002014"},
	{"\U000000e2\U000020ac\U0000201c", "\U00002013"},
	{"\U000000e2\U000020ac\U000002dc", "\U00002018"},
	{"\U000000e2\U000020ac\U000000a6", "\U00002026"},
	{"\U000000e2\U000020ac\U000000a2", "\U00002022"},
	{"\U000000c2\U000000a0", "\U000000a0"},
	{"\U000000c3\U000000a9", "\U000000e9"},
	{"\U000000c3\U000000a8", "\U000000e8"},
	{"\U000000c3\U000000a1", "\U000000e1"},
	{"\U000000c3\U000000ad", "\U000000ed"},
	{"\U000000c3\U000000b3", "\U000000f3"},
	{"\U000000c3\U000000ba", "\U000000fa"},
	{"\U000000c3\U000000b1", "\U000000f1"},
	{"\U000000c3\U000000bc", "\U000000fc"},
	{"\U000000c3\U000000b6", "\U000000f6"},
	{"\U000000c3\U000000a4", "\U000000e4"},
}

// Repair undoes the damage that makes text unreadable: a terminal's escape
// sequences go; UTF-8 that was read as cp1252 is read again; a run of six or
// more control characters or replacement characters, binary that reached
// the output, is said to be there; and a lone control character goes, or,
// where the text around it reads as prose, becomes the punctuation it was
// cut from (U+2014 cut to its low byte is 0x14).
func Repair(s string) string {
	if s == "" {
		return s
	}
	s = dropEscapes(s)
	if strings.ContainsAny(s, "\U000000c2\U000000c3\U000000e2") {
		for _, p := range mojibakePairs {
			s = strings.ReplaceAll(s, p[0], p[1])
		}
	}
	if !strings.ContainsFunc(s, inBinary) {
		return s
	}
	s = sayBinary(s)
	rs := []rune(s)
	out := make([]rune, 0, len(rs))
	for i, r := range rs {
		switch {
		case !isControl(r):
			out = append(out, r)
		case r >= 0x10 && cleanWindow(rs, i):
			out = append(out, 0x2000+r)
		}
	}
	return string(out)
}

// isControl reports whether r is a control character other than a tab or a
// line end.
func isControl(r rune) bool { return r < 0x20 && r != '\t' && r != '\n' && r != '\r' }

// window is how many characters on each side of a control character decide
// whether it sits in prose.
const window = 30

// cleanWindow reports whether the text around rs[i] reads as prose: no
// replacement character, no control character below 0x10, at most four
// others between 0x10 and 0x1F, and nine in ten of the rest printable.
func cleanWindow(rs []rune, i int) bool {
	lo, hi := max(0, i-window), min(len(rs), i+window+1)
	n := hi - lo - 1
	if n <= 0 {
		return false
	}
	others, printable := 0, 0
	for j := lo; j < hi; j++ {
		if j == i {
			continue
		}
		c := rs[j]
		if c == utf8.RuneError {
			return false
		}
		if isControl(c) {
			if c < 0x10 {
				return false
			}
			if others++; others > 4 {
				return false
			}
		}
		if unicode.IsPrint(c) || c == '\t' || c == '\n' || c == '\r' {
			printable++
		}
	}
	return float64(printable)/float64(n) >= 0.90
}

// inBinary reports whether r belongs to a run of binary: a control
// character other than a tab, a line feed or a carriage return, or a
// replacement character.
func inBinary(r rune) bool { return isControl(r) || r == utf8.RuneError }

// sayBinary puts "[N bytes of binary output]" in place of each run of six or
// more characters of binary, N being the run's length in characters.
func sayBinary(s string) string {
	var b strings.Builder
	last, start, n := 0, -1, 0
	flush := func(end int) {
		if n >= 6 {
			b.WriteString(s[last:start])
			b.WriteString("[" + strconv.Itoa(n) + " bytes of binary output]")
			last = end
		}
		start, n = -1, 0
	}
	for i, r := range s {
		if inBinary(r) {
			if start < 0 {
				start = i
			}
			n++
			continue
		}
		if start >= 0 {
			flush(i)
		}
	}
	if start >= 0 {
		flush(len(s))
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// dropEscapes takes out a terminal's escape sequences: control sequences
// ("ESC [" ...), operating system commands ("ESC ]" ... up to BEL or
// "ESC \"), and two-character escapes.
func dropEscapes(s string) string {
	if strings.IndexByte(s, 0x1b) < 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for i := 0; i < len(s); i++ {
		if s[i] != 0x1b {
			continue
		}
		if end := escapeAt(s, i); end > 0 {
			b.WriteString(s[last:i])
			last, i = end, end-1
		}
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// escapeAt is where the escape sequence starting at s[i] ends, or 0 when
// none does.
func escapeAt(s string, i int) int {
	j := i + 1
	if j >= len(s) {
		return 0
	}
	switch c := s[j]; {
	case c == '[':
		k := j + 1
		for k < len(s) && (isDigit(s[k]) || s[k] == ';' || s[k] == '?') {
			k++
		}
		for k < len(s) && s[k] >= 0x20 && s[k] <= 0x2f {
			k++
		}
		if k < len(s) && s[k] >= 0x40 && s[k] <= 0x7e {
			return k + 1
		}
		return 0
	case c == ']':
		k := j + 1
		for k < len(s) && s[k] != 0x07 && s[k] != 0x1b {
			k++
		}
		if k < len(s) && s[k] == 0x07 {
			return k + 1
		}
		if k+1 < len(s) && s[k] == 0x1b && s[k+1] == '\\' {
			return k + 2
		}
		return j + 1
	case c >= 0x40 && c <= 0x5a, c >= 0x5c && c <= 0x5f:
		return j + 1
	}
	return 0
}
