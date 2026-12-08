package clean

import (
	"strings"
	"unicode/utf8"

	"github.com/elijahmontenegro/pipefall/internal/text"
)

// MinEmbeddedLines is how many lines a program embedded in a command needs
// before it is cut.
const MinEmbeddedLines = 10

// Embedded is a shell command with each multi-line program embedded in it
// cut, keeping the invocation: a heredoc of ten lines or more becomes " ..."
// (an ellipsis), its delimiters going with its body, and a quoted argument
// of ten lines or more after a short option ("-c", "-e", "-m") becomes the
// option and an ellipsis. Heredocs are cut first, then quoted arguments.
func Embedded(command string) string { return inlineScripts(heredocs(command)) }

// heredocs cuts each heredoc of MinEmbeddedLines lines or more. A heredoc is
// "<<", maybe "-", then a delimiter word, maybe quoted, ending its line; its
// body runs to the first line that starts, after spaces and tabs, with the
// word. A heredoc left whole is not looked into again.
func heredocs(s string) string {
	if !strings.Contains(s, "<<") {
		return s
	}
	var b strings.Builder
	last := 0
	for from := 0; ; {
		p := strings.Index(s[from:], "<<")
		if p < 0 {
			break
		}
		p += from
		body, end, ok := heredocAt(s, p)
		if !ok {
			from = p + 1
			continue
		}
		if strings.Count(body, "\n")+1 >= MinEmbeddedLines {
			b.WriteString(s[last:p])
			b.WriteString(" " + Ellipsis)
			last = end
		}
		from = end
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func isLetter(c byte) bool { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }

// heredocAt reads a heredoc whose "<<" is at s[p]: its body, and where its
// closing word ends.
func heredocAt(s string, p int) (body string, end int, ok bool) {
	blank := func(k int) int {
		for k < len(s) && (s[k] == ' ' || s[k] == '\t') {
			k++
		}
		return k
	}
	quote := func(k int) int {
		if k < len(s) && (s[k] == '"' || s[k] == '\'') {
			k++
		}
		return k
	}
	k := p + 2
	if k < len(s) && s[k] == '-' {
		k++
	}
	k = quote(blank(k))
	start := k
	if k >= len(s) || !isLetter(s[k]) && s[k] != '_' {
		return "", 0, false
	}
	for k++; k < len(s) && (isLetter(s[k]) || isDigit(s[k]) || s[k] == '_'); k++ {
	}
	word := s[start:k]
	k = blank(quote(k))
	if k >= len(s) || s[k] != '\n' {
		return "", 0, false
	}
	open := k + 1
	for at := open; ; {
		nl := strings.IndexByte(s[at:], '\n')
		if nl < 0 {
			return "", 0, false
		}
		nl += at
		e := blank(nl + 1)
		if strings.HasPrefix(s[e:], word) {
			return s[open:nl], e + len(word), true
		}
		at = nl + 1
	}
}

// inlineScripts cuts each quoted argument of MinEmbeddedLines lines or more
// that follows a short option: white space, "-", a word, maybe spaces or
// tabs, then a quote, and the text up to the same quote again holding a line
// break. An argument left whole is not looked into again.
func inlineScripts(s string) string {
	var b strings.Builder
	last := 0
	for i := 0; i < len(s); {
		r, w := utf8.DecodeRuneInString(s[i:])
		if text.IsSpace(r) {
			if q, end, ok := inlineAt(s, i+w); ok {
				if strings.Count(s[q+1:end-1], "\n")+1 >= MinEmbeddedLines {
					b.WriteString(s[last:q])
					b.WriteString(Ellipsis)
					last = end
				}
				i = end
				continue
			}
		}
		i += w
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// inlineAt reads an option and its quoted argument from s[j], just after
// white space: where the opening quote is, and where the closing one ends.
func inlineAt(s string, j int) (q, end int, ok bool) {
	if j >= len(s) || s[j] != '-' {
		return 0, 0, false
	}
	k := j + 1
	for k < len(s) {
		r, w := utf8.DecodeRuneInString(s[k:])
		if !text.IsWord(r) {
			break
		}
		k += w
	}
	if k == j+1 {
		return 0, 0, false
	}
	for k < len(s) && (s[k] == ' ' || s[k] == '\t') {
		k++
	}
	if k >= len(s) || s[k] != '"' && s[k] != '\'' {
		return 0, 0, false
	}
	c := strings.IndexByte(s[k+1:], s[k])
	if c < 0 || !strings.Contains(s[k+1:k+1+c], "\n") {
		return 0, 0, false
	}
	return k, k + 1 + c + 1, true
}
