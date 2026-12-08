// Package jsonedit changes a JSON document in place. It parses the document
// keeping each value's byte offsets, and splices new text in, so that
// everything it doesn't change keeps its order, spacing and line endings.
package jsonedit

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Kind is a JSON value's kind.
type Kind int

const (
	Object Kind = iota
	Array
	String
	Number
	Bool
	Null
)

// Value is one parsed value: its bytes are doc[Start:End].
type Value struct {
	Kind       Kind
	Start, End int
	Members    []Member // an object's, in order
	Elems      []*Value // an array's
	Text       string   // a string's decoded text
}

// Member is one member of an object.
type Member struct {
	Key              string
	KeyStart, KeyEnd int // the key's bytes, quotes included
	Value            *Value
}

// Get is the value of an object's member, the last one when a key repeats,
// as JavaScript reads it; nil when there is none.
func (v *Value) Get(key string) *Value {
	if v == nil || v.Kind != Object {
		return nil
	}
	for i := len(v.Members) - 1; i >= 0; i-- {
		if v.Members[i].Key == key {
			return v.Members[i].Value
		}
	}
	return nil
}

// Parse parses a whole document.
func Parse(doc []byte) (*Value, error) {
	p := &parser{doc: doc}
	p.space()
	v, err := p.value(0)
	if err != nil {
		return nil, err
	}
	p.space()
	if p.i != len(doc) {
		return nil, p.errorf("text after the document")
	}
	return v, nil
}

type parser struct {
	doc []byte
	i   int
}

func (p *parser) errorf(format string, args ...any) error {
	return fmt.Errorf("JSON at byte %d: %s", p.i, fmt.Sprintf(format, args...))
}

func (p *parser) space() {
	for p.i < len(p.doc) {
		switch p.doc[p.i] {
		case ' ', '\t', '\n', '\r':
			p.i++
		default:
			return
		}
	}
}

func (p *parser) value(depth int) (*Value, error) {
	if depth > 200 {
		return nil, p.errorf("nested too deep")
	}
	if p.i >= len(p.doc) {
		return nil, p.errorf("a value was expected")
	}
	start := p.i
	switch c := p.doc[p.i]; {
	case c == '{':
		v := &Value{Kind: Object, Start: start}
		p.i++
		p.space()
		if p.i < len(p.doc) && p.doc[p.i] == '}' {
			p.i++
			v.End = p.i
			return v, nil
		}
		for {
			p.space()
			if p.i >= len(p.doc) || p.doc[p.i] != '"' {
				return nil, p.errorf("a key was expected")
			}
			keyStart := p.i
			key, err := p.str()
			if err != nil {
				return nil, err
			}
			keyEnd := p.i
			p.space()
			if p.i >= len(p.doc) || p.doc[p.i] != ':' {
				return nil, p.errorf("':' was expected")
			}
			p.i++
			p.space()
			member, err := p.value(depth + 1)
			if err != nil {
				return nil, err
			}
			v.Members = append(v.Members, Member{Key: key.Text, KeyStart: keyStart, KeyEnd: keyEnd, Value: member})
			p.space()
			if p.i < len(p.doc) && p.doc[p.i] == ',' {
				p.i++
				continue
			}
			if p.i < len(p.doc) && p.doc[p.i] == '}' {
				p.i++
				v.End = p.i
				return v, nil
			}
			return nil, p.errorf("',' or '}' was expected")
		}
	case c == '[':
		v := &Value{Kind: Array, Start: start}
		p.i++
		p.space()
		if p.i < len(p.doc) && p.doc[p.i] == ']' {
			p.i++
			v.End = p.i
			return v, nil
		}
		for {
			p.space()
			elem, err := p.value(depth + 1)
			if err != nil {
				return nil, err
			}
			v.Elems = append(v.Elems, elem)
			p.space()
			if p.i < len(p.doc) && p.doc[p.i] == ',' {
				p.i++
				continue
			}
			if p.i < len(p.doc) && p.doc[p.i] == ']' {
				p.i++
				v.End = p.i
				return v, nil
			}
			return nil, p.errorf("',' or ']' was expected")
		}
	case c == '"':
		return p.str()
	case c == 't' || c == 'f' || c == 'n':
		for _, word := range []string{"true", "false", "null"} {
			if strings.HasPrefix(string(p.doc[p.i:min(len(p.doc), p.i+5)]), word) {
				p.i += len(word)
				kind := Bool
				if word == "null" {
					kind = Null
				}
				return &Value{Kind: kind, Start: start, End: p.i, Text: word}, nil
			}
		}
		return nil, p.errorf("a value was expected")
	case c == '-' || c >= '0' && c <= '9':
		for p.i < len(p.doc) && strings.IndexByte("+-0123456789.eE", p.doc[p.i]) >= 0 {
			p.i++
		}
		var n json.Number
		if err := json.Unmarshal(p.doc[start:p.i], &n); err != nil {
			return nil, p.errorf("a bad number")
		}
		return &Value{Kind: Number, Start: start, End: p.i, Text: string(n)}, nil
	default:
		return nil, p.errorf("unexpected %q", c)
	}
}

// str reads a string, at its opening quote.
func (p *parser) str() (*Value, error) {
	start := p.i
	p.i++
	for p.i < len(p.doc) {
		switch p.doc[p.i] {
		case '\\':
			p.i += 2
		case '"':
			p.i++
			var text string
			if err := json.Unmarshal(p.doc[start:p.i], &text); err != nil {
				return nil, p.errorf("a bad string")
			}
			return &Value{Kind: String, Start: start, End: p.i, Text: text}, nil
		default:
			p.i++
		}
	}
	return nil, p.errorf("a string doesn't end")
}

// Edit replaces doc[Start:End] with Text.
type Edit struct {
	Start, End int
	Text       string
}

// Apply makes the edits, which must not overlap.
func Apply(doc []byte, edits []Edit) ([]byte, error) {
	sorted := append([]Edit(nil), edits...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Start < sorted[j].Start })
	var b strings.Builder
	at := 0
	for _, e := range sorted {
		if e.Start < at || e.End < e.Start || e.End > len(doc) {
			return nil, errors.New("jsonedit: edits overlap")
		}
		b.Write(doc[at:e.Start])
		b.WriteString(e.Text)
		at = e.End
	}
	b.Write(doc[at:])
	return []byte(b.String()), nil
}

// Style is how a document is laid out: its line ending ("" for a document
// on one line) and its indent.
type Style struct {
	Newline, Indent string
}

// StyleOf reads a document's style from its root object.
func StyleOf(doc []byte, root *Value) Style {
	s := Style{Newline: "\n", Indent: "  "}
	if strings.Contains(string(doc), "\r\n") {
		s.Newline = "\r\n"
	}
	if root == nil || root.Kind != Object || len(root.Members) == 0 {
		return s
	}
	gap := string(doc[root.Start+1 : root.Members[0].KeyStart])
	nl := strings.LastIndexByte(gap, '\n')
	if nl < 0 {
		return Style{} // on one line
	}
	if indent := gap[nl+1:]; indent != "" {
		s.Indent = indent
	}
	return s
}

// LineIndent is the indentation of the line holding doc[at].
func LineIndent(doc []byte, at int) string {
	start := at
	for start > 0 && doc[start-1] != '\n' {
		start--
	}
	end := start
	for end < len(doc) && (doc[end] == ' ' || doc[end] == '\t') {
		end++
	}
	return string(doc[start:end])
}

// Remove gives the edits that take some of a container's items out: an
// array's elements, or an object's members, by index. It takes their commas
// and the space before them, and empties the container when it takes them
// all.
func Remove(doc []byte, container *Value, drop map[int]bool) []Edit {
	var starts, ends []int
	switch container.Kind {
	case Array:
		for _, e := range container.Elems {
			starts, ends = append(starts, e.Start), append(ends, e.End)
		}
	case Object:
		for _, m := range container.Members {
			starts, ends = append(starts, m.KeyStart), append(ends, m.Value.End)
		}
	}
	n, lastKept := len(starts), -1
	for i := 0; i < n; i++ {
		if !drop[i] {
			lastKept = i
		}
	}
	if lastKept < 0 {
		if n == 0 {
			return nil
		}
		return []Edit{{container.Start + 1, container.End - 1, ""}}
	}
	var edits []Edit
	for i := 0; i < lastKept; i++ {
		if drop[i] {
			edits = append(edits, Edit{starts[i], starts[i+1], ""})
		}
	}
	if lastKept < n-1 {
		edits = append(edits, Edit{ends[lastKept], ends[n-1], ""})
	}
	return edits
}

// Append gives the edit that adds items, each already laid out, at the end
// of a container: an array's elements, or an object's members as `"key":
// value`. The new items follow the container's own spacing, or, in an empty
// container, the style at this indentation.
func Append(doc []byte, container *Value, items []string, style Style) Edit {
	var firstStart, lastEnd int
	switch container.Kind {
	case Array:
		if len(container.Elems) > 0 {
			firstStart, lastEnd = container.Elems[0].Start, container.Elems[len(container.Elems)-1].End
		}
	case Object:
		if len(container.Members) > 0 {
			firstStart, lastEnd = container.Members[0].KeyStart, container.Members[len(container.Members)-1].Value.End
		}
	}
	if lastEnd == 0 {
		outer := LineIndent(doc, container.Start)
		inner := outer + style.Indent
		if style.Newline == "" {
			return Edit{container.Start + 1, container.End - 1, strings.Join(items, ", ")}
		}
		text := style.Newline + inner + strings.Join(items, ","+style.Newline+inner) + style.Newline + outer
		return Edit{container.Start + 1, container.End - 1, text}
	}
	gap := string(doc[container.Start+1 : firstStart])
	return Edit{lastEnd, lastEnd, "," + gap + strings.Join(items, ","+gap)}
}
