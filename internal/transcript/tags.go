package transcript

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/ordered"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// DropTags are the tags whose contents are machinery rather than anything
// anyone said, and go whole. Every other tag shaped like the harness's is
// only unwrapped, which cannot lose a word.
var DropTags = []string{"system-reminder"}

// Tags counts the XML-like tags in the sessions' messages, so that new
// vocabulary shows. Names are ranked by how many sessions they appear in,
// then by how often: the harness's words turn up across unrelated sessions,
// where a name that spikes inside one session is someone's own content.
// qual% is the share of a name's uses that wrap a whole message the way the
// harness's envelopes do: such a name is unwrapped when rendered.
func Tags(project string, all bool, limit int, stdout, stderr io.Writer) int {
	found := logs.FindSessions(project, all)
	if len(found) == 0 {
		return noSessions(stderr)
	}
	var c census
	for _, l := range found {
		f, err := os.Open(l.Path)
		if err != nil {
			continue
		}
		session := filepath.Base(l.Path)
		text.EachLine(f, func(line []byte, _ int) error {
			if !opensTag(line) {
				return nil
			}
			d, err := ordered.Decode(line)
			if err != nil {
				return nil
			}
			msg := d.Get("message")
			if t := d.Get("type").Str(); msg.Kind != ordered.Object || t != "user" && t != "assistant" {
				return nil
			}
			content := msg.Get("content")
			blocks := content.Arr
			if content.Kind == ordered.String {
				blocks = []ordered.Value{{Kind: ordered.Object, Obj: []ordered.Member{{Key: "text", Value: content}}}}
			}
			for _, b := range blocks {
				if b.Kind != ordered.Object {
					continue
				}
				// The text, or when there is none a result's text.
				s := b.Get("text").Str()
				if !logs.Truthy(b.Get("text")) {
					s = b.Get("content").Str()
				}
				if strings.Contains(s, "<") {
					c.add(s, session)
				}
			}
			return nil
		})
		f.Close()
	}
	fmt.Fprintf(stdout, "%d sessions scanned, %s distinct tag names\n\n", len(found), text.Commas(int64(len(c.order))))
	fmt.Fprintf(stdout, "%s %s %s %s  treated as\n", text.PadRight("tag", 32), text.PadLeft("sessions", 8), text.PadLeft("uses", 8), text.PadLeft("qual%", 6))
	ranked := slices.Clone(c.order)
	slices.SortStableFunc(ranked, func(a, b string) int {
		if d := len(c.sessions[b]) - len(c.sessions[a]); d != 0 {
			return d
		}
		return c.uses[b] - c.uses[a]
	})
	for _, name := range ranked[:head(len(ranked), limit)] {
		rate := float64(c.qual[name]) / float64(c.uses[name])
		how := "left alone"
		switch {
		case slices.Contains(DropTags, name):
			how = "dropped"
		case rate >= 0.5:
			how = "unwrapped"
		}
		fmt.Fprintf(stdout, "%s %s %s %s  %s\n",
			text.PadRight(text.Head(name, 32), 32),
			text.PadLeft(strconv.Itoa(len(c.sessions[name])), 8),
			text.PadLeft(text.Commas(int64(c.uses[name])), 8),
			text.PadLeft(strconv.FormatFloat(rate*100, 'f', 0, 64)+"%", 5),
			how)
	}
	return 0
}

// census counts tag names, in the order each was first seen.
type census struct {
	order    []string
	uses     map[string]int
	qual     map[string]int
	sessions map[string]map[string]bool
}

func (c *census) add(s, session string) {
	if c.uses == nil {
		c.uses, c.qual, c.sessions = map[string]int{}, map[string]int{}, map[string]map[string]bool{}
	}
	env := envelopes(s)
	openingTags(s, func(name string) {
		if _, seen := c.uses[name]; !seen {
			c.order = append(c.order, name)
			c.sessions[name] = map[string]bool{}
		}
		c.uses[name]++
		c.sessions[name][session] = true
		if env[name] {
			c.qual[name]++
		}
	})
}

// opensTag reports whether a line of a log holds a "<" with a letter or a
// "/" after it, before it is read: a line without one holds no tag.
func opensTag(line []byte) bool {
	for i := bytes.IndexByte(line, '<'); i >= 0 && i+1 < len(line); {
		if c := line[i+1]; c == '/' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' {
			return true
		}
		j := bytes.IndexByte(line[i+1:], '<')
		if j < 0 {
			return false
		}
		i += 1 + j
	}
	return false
}

// openingTags calls fn with the name of each opening tag in s, in order. A
// tag is "<", then an ASCII letter and any letters, digits, "_", ":" and
// "-", then at most 400 runes on the same line, then ">", which may follow
// one "/" more. A closing tag, "</name ...>", is passed over the same way.
// The search goes on after the ">" of each tag found.
func openingTags(s string, fn func(name string)) {
	for i := 0; i < len(s); {
		j := strings.IndexByte(s[i:], '<')
		if j < 0 {
			return
		}
		i += j
		name, closing, end, ok := tagAt(s, i)
		if !ok {
			i++
			continue
		}
		if !closing {
			fn(name)
		}
		i = end
	}
}

func tagAt(s string, i int) (name string, closing bool, end int, ok bool) {
	k := i + 1
	if k < len(s) && s[k] == '/' {
		closing = true
		k++
	}
	if k >= len(s) || !asciiLetter(s[k]) {
		return "", false, 0, false
	}
	start := k
	k++
	for k < len(s) {
		r, w := utf8.DecodeRuneInString(s[k:])
		if r != ':' && r != '-' && !isWord(r) {
			break
		}
		k += w
	}
	name = s[start:k]
	// Up to the first ">" on the line: at most 400 runes between, or 401
	// when the last of them is the "/" that may come before the ">".
	n, slash := 0, false
	for k < len(s) {
		r, w := utf8.DecodeRuneInString(s[k:])
		switch r {
		case '>':
			if n <= 400 || n == 401 && slash {
				return name, closing, k + 1, true
			}
			return "", false, 0, false
		case '\n':
			return "", false, 0, false
		}
		n++
		if n > 401 {
			return "", false, 0, false
		}
		slash = r == '/'
		k += w
	}
	return "", false, 0, false
}

// envelopes are the names that open a line of s the way the harness wraps a
// message, "<name>" or "<name attributes>", and close one, "</name>" at a
// line's end. A name is lower case: a letter, then letters and digits, in
// parts joined by "-" or "_".
func envelopes(s string) map[string]bool {
	out := map[string]bool{}
	closes := map[string]bool{}
	for p := 0; p < len(s); {
		if name, ok := envelopeAt(s, p); ok {
			if _, done := closes[name]; !done {
				closes[name] = closedAtLineEnd(s, name)
			}
			if closes[name] {
				out[name] = true
			}
		}
		nl := strings.IndexByte(s[p:], '\n')
		if nl < 0 {
			break
		}
		p += nl + 1
	}
	return out
}

func envelopeAt(s string, p int) (string, bool) {
	if p >= len(s) || s[p] != '<' {
		return "", false
	}
	k := p + 1
	if k >= len(s) || !lower(s[k]) {
		return "", false
	}
	k++
	for k < len(s) && (lower(s[k]) || digit(s[k])) {
		k++
	}
	for k+1 < len(s) && (s[k] == '-' || s[k] == '_') && (lower(s[k+1]) || digit(s[k+1])) {
		k += 2
		for k < len(s) && (lower(s[k]) || digit(s[k])) {
			k++
		}
	}
	name := s[p+1 : k]
	if k >= len(s) {
		return "", false
	}
	if s[k] == '>' {
		return name, true
	}
	r, w := utf8.DecodeRuneInString(s[k:])
	if !text.IsSpace(r) {
		return "", false
	}
	k += w
	for n := 0; k < len(s); n++ {
		r, w := utf8.DecodeRuneInString(s[k:])
		switch {
		case r == '>':
			return name, true
		case r == '\n' || n == 400:
			return "", false
		}
		k += w
	}
	return "", false
}

// closedAtLineEnd reports whether s holds "</name>" with nothing after it on
// its line but spaces and tabs.
func closedAtLineEnd(s, name string) bool {
	closing := "</" + name + ">"
	for from := 0; ; {
		i := strings.Index(s[from:], closing)
		if i < 0 {
			return false
		}
		q := from + i + len(closing)
		for q < len(s) && (s[q] == ' ' || s[q] == '\t') {
			q++
		}
		if q == len(s) || s[q] == '\n' {
			return true
		}
		from += i + 1
	}
}

func asciiLetter(c byte) bool { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }
func lower(c byte) bool       { return 'a' <= c && c <= 'z' }
func digit(c byte) bool       { return '0' <= c && c <= '9' }

// isWord reports whether r is a word's character: a letter or a number of
// any script, or "_".
func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) }
