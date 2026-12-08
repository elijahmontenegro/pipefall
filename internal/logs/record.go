package logs

import (
	"bytes"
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

// PreambleHeads are the first lines of the transcript documents a hook may
// insert into a session: an insertion is one of them only when its first
// 2,000 runes hold one of these.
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
func Each(path string, fn func(Record) error) error {
	return each(path, Normalize, fn)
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

// Normalize gives a record in Claude Code's shape. A transcript a hook
// inserted becomes a user message marked hookContext, so that it meets every
// rule a pasted one meets. A summary the harness flags is made to open with
// its phrase. A claude.ai export's message becomes a user or assistant
// record, its files reduced to their names and its compaction carried as
// compactionSummary. Anything else is given back as it is.
func Normalize(d ordered.Value) ordered.Value {
	if d.Kind != ordered.Object {
		return d
	}
	if inserted, ok := InsertedTranscript(d); ok {
		hook := d.Get("attachment").Get("hookEvent")
		if !Truthy(hook) {
			hook = ordered.Str("a")
		}
		out := With(d, "type", ordered.Str("user"))
		out = With(out, "hookContext", hook)
		return With(out, "message", message("user", ordered.Value{Kind: ordered.Array, Arr: []ordered.Value{textBlock(inserted)}}))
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
	out.Set("message", message(role, ordered.Value{Kind: ordered.Array, Arr: content}))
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

// InsertedTranscript is the text of a transcript document a hook put into
// the session as additional context, and whether the record is one. A hook
// that splits a document into labelled parts has its labels after the first
// dropped where the parts join: a part's first line goes when it is the first
// part's label with its numbers ignored. A restore's parts are not one: they
// are the session's own record, which a rendering of the session holds
// already (see RestoreOf).
func InsertedTranscript(d ordered.Value) (string, bool) {
	a := d.Get("attachment")
	if d.Get("type").Str() != "attachment" || a.Kind != ordered.Object || a.Get("type").Str() != "hook_additional_context" {
		return "", false
	}
	parts := insertedTexts(a.Get("content"))
	if len(parts) > 1 && text.TrimSpace(parts[0]) != "" {
		label := numbersHashed(text.TrimSpace(firstLine(parts[0])))
		for k := 1; k < len(parts); k++ {
			first, rest, _ := strings.Cut(parts[k], "\n")
			if numbersHashed(text.TrimSpace(first)) == label {
				parts[k] = rest
			}
		}
	}
	joined := strings.Join(parts, "\n")
	start := text.Head(joined, 2000)
	for _, head := range PreambleHeads {
		if strings.Contains(start, head) {
			return joined, true
		}
	}
	return "", false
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
