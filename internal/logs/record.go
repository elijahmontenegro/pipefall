package logs

import (
	"bytes"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/elijahmontenegro/pipefall/internal/ordered"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// Continued is how a compaction summary opens, in lower case: Claude Code
// starts every one with it.
const Continued = "this session is being continued from a previous conversation"

// Interrupted opens the line Claude Code records when the user stops a turn.
const Interrupted = "[Request interrupted"

// HandsBack reports whether a call to a tool hands an agent's work back to what
// started it, and so ends it: its report, or its answer to a workflow.
func HandsBack(tool string) bool { return tool == "SubagentHandback" || tool == "StructuredOutput" }

// PreambleHeads are the first lines of a transcript document: where a
// transcript pipefall inserted, or a person pasted, begins.
var PreambleHeads = []string{"# Context for continuing this work"}

// Record is one line of a log as read.
type Record struct {
	// Line is the line's number in the file, from 1.
	Line int
	// Value is the record, normalised; Missing when the line is not JSON.
	Value ordered.Value
}

// Each calls fn with each record of the log at path, in the file's order,
// normalised, skipping lines that hold only white space. fn's error, other
// than text.ErrStop, ends the reading and is returned.
//
// What pipefall put into the session, known by the hook that put it in
// (Hooks), comes normalised too: a handover is a user message marked
// hookContext, holding the transcript, so that it meets every rule a pasted
// one meets; a restore stays an attachment, and RestoreOf reads it. So does a
// handover that can't name what it holds: the line said in place of one, or one
// whose first part never went in.
func Each(path string, fn func(Record) error) error {
	var hooks Hooks
	return each(path, func(d ordered.Value) ordered.Value {
		in, ok := hooks.Read(d)
		switch {
		case !ok:
			return Normalize(d)
		case in.Kind == HandoverKind && len(in.Items) > 0 && slices.Min(in.Parts) <= 1:
			return inserted(d, in)
		}
		return With(d, restoredKey, restoreValue(in.AsRestore()))
	}, fn)
}

// EachRaw is Each with the records as written, not normalised.
func EachRaw(path string, fn func(Record) error) error {
	return each(path, func(v ordered.Value) ordered.Value { return v }, fn)
}

func each(path string, norm func(ordered.Value) ordered.Value, fn func(Record) error) error {
	f, err := open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return text.EachLine(f, func(line []byte, n int) error {
		line = bytes.TrimFunc(line, text.IsSpace)
		if len(line) == 0 {
			return nil
		}
		v, err := ordered.Decode(line)
		if err != nil {
			return fn(Record{Line: n})
		}
		return fn(Record{Line: n, Value: norm(v)})
	})
}

// inserted is a handover pipefall put into the session, as a user message
// marked hookContext with the hook's event, holding the transcript.
func inserted(d ordered.Value, in Insertion) ordered.Value {
	out := With(d, "type", ordered.Str("user"))
	out = With(out, "hookContext", ordered.Str(in.Hook))
	return With(out, "message", message("user", ordered.Value{Kind: ordered.Array, Arr: []ordered.Value{textBlock(in.Text())}}))
}

// Normalize gives a record in Claude Code's shape. A summary the harness
// flags is made to open with its phrase. A claude.ai export's message becomes
// a user or assistant record, its files reduced to their names and its
// compaction carried as compactionSummary. Anything else is given back as it
// is. What pipefall put into a session needs the records before it, which
// Each reads.
func Normalize(d ordered.Value) ordered.Value {
	if d.Kind != ordered.Object {
		return d
	}
	if Truthy(d.Get("isCompactSummary")) {
		return leadWithSummary(d)
	}
	if t := d.Get("type").Str(); d.Has("message") || t == "user" || t == "assistant" {
		return d
	}
	sender := d.Get("sender")
	if sender.Kind == ordered.Missing || sender.Kind == ordered.Null || !d.Has("content") {
		return d
	}
	role := "assistant"
	if sender.Kind == ordered.String && sender.Text == "human" {
		role = "user"
	}
	content := elements(d.Get("content"))
	// An attachment is a file, not conversation: like what a Write carries,
	// it is reduced to a name and a size.
	for _, a := range elements(d.Get("attachments")) {
		if a.Kind != ordered.Object {
			continue
		}
		body := a.Get("extracted_content")
		name := or(a.Get("file_name"), "attachment")
		size := a.Get("file_size")
		if !Truthy(size) {
			size = ordered.Int(int64(length(body)))
		}
		if !Truthy(body) && !Truthy(size) {
			continue
		}
		content = append(content, textBlock("[attachment: "+name+", "+grouped(size)+" bytes]"))
	}
	for _, a := range elements(d.Get("files")) {
		if a.Kind != ordered.Object {
			continue
		}
		name := a.Get("file_name")
		if !Truthy(name) {
			name = a.Get("name")
		}
		content = append(content, textBlock("[file: "+or(name, "file")+"]"))
	}
	// The export marks a reply it cut off mid-generation.
	if Truthy(d.Get("truncated")) {
		content = append(content, textBlock(Interrupted+" by user]"))
	}
	out := ordered.Value{Kind: ordered.Object}
	out.Set("type", ordered.Str(role))
	out.Set("uuid", orNull(d.Get("uuid")))
	out.Set("parentUuid", orNull(d.Get("parent_message_uuid")))
	out.Set("timestamp", orNull(d.Get("created_at")))
	said := message(role, ordered.Value{Kind: ordered.Array, Arr: content})
	if role == "assistant" && !Truthy(d.Get("truncated")) {
		said.Set("stop_reason", ordered.Str("end_turn")) // a reply there is a whole turn
	}
	out.Set("message", said)
	// claude.ai hangs a compaction's summary on the assistant record that
	// answered first after it, which carries its own reply too.
	if cs := d.Get("compaction_summary"); cs.Kind == ordered.Array {
		var b strings.Builder
		for _, x := range cs.Arr {
			b.WriteString(x.Get("text").Str())
		}
		if s := b.String(); text.TrimSpace(s) != "" {
			out.Set("compactionSummary", ordered.Str(s))
		}
	}
	return out
}

// IsCompactionSummary reports whether text is a compaction summary: it opens
// with the phrase, where a paste merely holds it.
func IsCompactionSummary(s string) bool {
	s = strings.TrimLeftFunc(s, text.IsSpace)
	return len(s) >= len(Continued) && equalFold(s[:len(Continued)], Continued)
}

// leadWithSummary opens a summary the harness flags with the summary's
// phrase. A newer Claude Code puts a notice before it; the notice moves to the
// end, its self-closing tags dropped.
func leadWithSummary(d ordered.Value) ordered.Value {
	msg := d.Get("message")
	if msg.Kind != ordered.Object {
		msg = ordered.Value{Kind: ordered.Object}
	}
	content := msg.Get("content")
	switch content.Kind {
	case ordered.String:
		content = ordered.Str(fixSummary(content.Text))
	case ordered.Array:
		blocks := make([]ordered.Value, len(content.Arr))
		for i, b := range content.Arr {
			if b.Kind == ordered.Object && b.Get("type").Str() == "text" {
				b = With(b, "text", ordered.Str(fixSummary(b.Get("text").Str())))
			}
			blocks[i] = b
		}
		content = ordered.Value{Kind: ordered.Array, Arr: blocks}
	case ordered.Missing:
		content = ordered.Value{Kind: ordered.Null}
	}
	return With(d, "message", With(msg, "content", content))
}

func fixSummary(s string) string {
	at := indexFold(s, Continued)
	if at <= 0 {
		return s
	}
	notice := text.TrimSpace(dropSelfClosing(s[:at]))
	out := strings.TrimRightFunc(s[at:], text.IsSpace)
	if notice != "" {
		out += "\n\n" + notice
	}
	return out
}

// indexFold is the byte index of the first place s holds word, an ASCII
// phrase, in any case of its letters, or -1.
func indexFold(s, word string) int {
	for i := 0; i+len(word) <= len(s); i++ {
		if equalFold(s[i:i+len(word)], word) {
			return i
		}
	}
	return -1
}

// equalFold reports whether a and b are the same bytes, ASCII letters in
// either case. Only ASCII letters fold: a letter elsewhere never lowers into
// the ASCII phrases this compares with.
func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// dropSelfClosing is s without its self-closing tags: a "<", then at least
// one character that is neither "<" nor ">", then "/>".
func dropSelfClosing(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '<' {
			j := i + 1
			for j < len(s) && s[j] != '<' && s[j] != '>' {
				j++
			}
			if j < len(s) && s[j] == '>' && j >= i+3 && s[j-1] == '/' {
				i = j + 1
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// firstLine is s up to its first line end, "\n" or "\r".
func firstLine(s string) string {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return s[:i]
	}
	return s
}

// numbersHashed is s with every run of digits made "#".
func numbersHashed(s string) string {
	var b strings.Builder
	digits := false
	for _, r := range s {
		if unicode.IsDigit(r) {
			if !digits {
				b.WriteByte('#')
			}
			digits = true
			continue
		}
		digits = false
		b.WriteRune(r)
	}
	return b.String()
}

// Truthy reports whether a value counts as set: not missing, null, false,
// zero, or empty.
func Truthy(v ordered.Value) bool {
	switch v.Kind {
	case ordered.Bool:
		return v.Bool
	case ordered.Number:
		f, err := strconv.ParseFloat(v.Text, 64)
		return err != nil || f != 0
	case ordered.String:
		return v.Text != ""
	case ordered.Array:
		return len(v.Arr) > 0
	case ordered.Object:
		return len(v.Obj) > 0
	}
	return false
}

// With is a copy of the object v with key set to x: in its place if v has
// it, else at the end. v itself is left as it was.
func With(v ordered.Value, key string, x ordered.Value) ordered.Value {
	out := ordered.Value{Kind: ordered.Object, Obj: make([]ordered.Member, len(v.Obj), len(v.Obj)+1)}
	copy(out.Obj, v.Obj)
	out.Set(key, x)
	return out
}

// elements are what a value holds when walked as a list: an array's items,
// a string's characters, an object's keys; nothing for anything else.
func elements(v ordered.Value) []ordered.Value {
	if !Truthy(v) {
		return nil
	}
	switch v.Kind {
	case ordered.Array:
		return append([]ordered.Value(nil), v.Arr...)
	case ordered.String:
		var out []ordered.Value
		for _, r := range v.Text {
			out = append(out, ordered.Str(string(r)))
		}
		return out
	case ordered.Object:
		var out []ordered.Value
		for _, m := range v.Obj {
			out = append(out, ordered.Str(m.Key))
		}
		return out
	}
	return nil
}

// length is how long a value is: a string's runes, a list's items.
func length(v ordered.Value) int {
	switch v.Kind {
	case ordered.String:
		return text.Len(v.Text)
	case ordered.Array:
		return len(v.Arr)
	case ordered.Object:
		return len(v.Obj)
	}
	return 0
}

// or is a value as text when it is set, else otherwise.
func or(v ordered.Value, otherwise string) string {
	if !Truthy(v) {
		return otherwise
	}
	return plain(v)
}

// plain is a value as text: a string as itself, anything else as its JSON.
func plain(v ordered.Value) string {
	if v.Kind == ordered.String {
		return v.Text
	}
	return v.String()
}

// grouped is a number with its whole part's digits grouped by commas.
func grouped(v ordered.Value) string {
	if v.Kind != ordered.Number {
		return plain(v)
	}
	if n, err := strconv.ParseInt(v.Text, 10, 64); err == nil {
		return text.Commas(n)
	}
	return v.Text
}

func orNull(v ordered.Value) ordered.Value {
	if v.Kind == ordered.Missing {
		return ordered.Value{Kind: ordered.Null}
	}
	return v
}

func message(role string, content ordered.Value) ordered.Value {
	m := ordered.Value{Kind: ordered.Object}
	m.Set("role", ordered.Str(role))
	m.Set("content", content)
	return m
}

func textBlock(s string) ordered.Value {
	b := ordered.Value{Kind: ordered.Object}
	b.Set("type", ordered.Str("text"))
	b.Set("text", ordered.Str(s))
	return b
}
