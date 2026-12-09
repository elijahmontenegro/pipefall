package render

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/elijahmontenegro/pipefall/internal/clean"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/ordered"
	"github.com/elijahmontenegro/pipefall/internal/paste"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// tagged finds the first <name>...</name> in s from byte from, the tags in
// any case, and gives where the element starts and ends and what it holds.
func tagged(s string, from int, name string) (start, end int, inner string, ok bool) {
	open, close := "<"+name+">", "</"+name+">"
	i := text.IndexFold(s[from:], open)
	if i < 0 {
		return 0, 0, "", false
	}
	start = from + i
	body, _ := text.FoldAt(s, start, open)
	j := text.IndexFold(s[body:], close)
	if j < 0 {
		return 0, 0, "", false
	}
	end, _ = text.FoldAt(s, body+j, close)
	return start, end, s[body : body+j], true
}

// grab is what the first <name> element of body holds, trimmed, or "".
func grab(name, body string) string {
	_, _, inner, ok := tagged(body, 0, name)
	if !ok {
		return ""
	}
	return text.TrimSpace(inner)
}

// simplifyTaskNotifications makes each background task's notification its
// headline: the summary, or the task's id, with its status; and under it the
// first line of its result, when it has one.
func simplifyTaskNotifications(s string) string {
	var b strings.Builder
	from := 0
	for {
		start, end, body, ok := tagged(s, from, "task-notification")
		if !ok {
			break
		}
		b.WriteString(s[from:start])
		summary := grab("summary", body)
		if summary == "" {
			summary = "Task " + grab("task-id", body)
		}
		head := assistantGlyph + " " + summary
		if status := grab("status", body); status != "" {
			head += " (" + status + ")"
		}
		b.WriteString(head)
		if res := grab("result", body); res != "" {
			first := ""
			if ls := text.Lines(res); len(ls) > 0 {
				first = text.TrimSpace(ls[0])
			}
			if text.Len(first) > 200 {
				first = text.Head(first, 200) + "..."
			}
			b.WriteString("\n" + result + " " + first)
		}
		from = end
	}
	b.WriteString(s[from:])
	return b.String()
}

// companion is what a turn companion says, as one line, and whether it is
// an image; ok is false when another rule has it: a skill's body, or
// nothing left once the harness's tags are gone.
func companion(content ordered.Value) (image bool, line string, ok bool) {
	s := text.TrimSpace(clean.Tags(joinTexts(content, "\n", true)))
	if s == "" || strings.HasPrefix(s, "Base directory for this skill:") {
		return false, "", false
	}
	if rest, ok := strings.CutPrefix(s, "[Image: "); ok {
		if dims, ok := strings.CutPrefix(rest, "original "); ok {
			w, after, okw := leadingDigits(dims)
			if after, okx := strings.CutPrefix(after, "x"); okw && okx {
				if h, _, okh := leadingDigits(after); okh {
					return true, "an image, " + w + " \U000000D7 " + h, true
				}
			}
		} else if src, ok := strings.CutPrefix(rest, "source: "); ok {
			if i := strings.IndexByte(src, ']'); i != 0 && src != "" {
				if i > 0 {
					src = src[:i]
				}
				return true, "an image, " + text.TrimSpace(src), true
			}
		}
	}
	return false, text.Shorten(text.TrimSpace(text.Lines(s)[0]), resultLineMax), true
}

// leadingDigits takes the decimal digits, of any script, off the front of
// s.
func leadingDigits(s string) (string, string, bool) {
	i := 0
	for i < len(s) {
		r, w := utf8.DecodeRuneInString(s[i:])
		if !unicode.IsDigit(r) {
			break
		}
		i += w
	}
	return s[:i], s[i:], i > 0
}

// joinTexts is what a message's content says: the content when it is a
// string, else its blocks' texts joined by sep, only the text blocks' when
// onlyText is set. A text that is not a string says nothing.
func joinTexts(content ordered.Value, sep string, onlyText bool) string {
	switch content.Kind {
	case ordered.String:
		return content.Text
	case ordered.Array:
		var parts []string
		for _, b := range content.Arr {
			if b.Kind != ordered.Object || onlyText && b.Get("type").Str() != "text" {
				continue
			}
			parts = append(parts, b.Get("text").Str())
		}
		return strings.Join(parts, sep)
	}
	return ""
}

// standIn replaces the transcript document a hook inserted with a line
// saying where the sessions it renders are: those this document renders
// are here, the others a command away. The document stays whole when a log
// it names is gone, as the one account of that session left. An older
// document ends at its resume line, and what the hook put after it is its
// own, and stays, between appendix marks; a document without one runs to
// the end.
func (r *renderer) standIn(s string) (string, bool) {
	lines := strings.Split(s, "\n")
	start := -1
	for i, l := range lines {
		if isPreambleHead(text.TrimSpace(l)) {
			start = i
			break
		}
	}
	if start < 0 {
		return s, false
	}
	end := len(lines) - 1
	for i := len(lines) - 1; i > start; i-- {
		if text.TrimSpace(lines[i]) == paste.Resuming {
			end = i
			break
		}
	}
	doc := strings.Join(lines[start:end+1], "\n")
	ids := sessionIDs(doc)
	if len(ids) == 0 {
		return s, false
	}
	var here, away []string
	found := map[string]string{}
	for _, id := range ids {
		if r.rendering[id] {
			here = append(here, id)
			continue
		}
		p, ok := r.locate(id)
		if !ok {
			return s, false
		}
		away = append(away, id)
		found[id] = p
	}
	var said []string
	if len(here) > 0 {
		said = append(said, strings.Join(here, ", ")+" "+isAre(len(here))+" in this document")
	}
	if len(away) > 0 {
		var quoted []string
		for _, id := range away {
			quoted = append(quoted, "\""+found[id]+"\"")
		}
		them := "them"
		if len(away) == 1 {
			them = "it"
		}
		said = append(said, fmt.Sprintf("%s %s not: `transcript %s --last %d` renders %s",
			strings.Join(away, ", "), isAre(len(away)), strings.Join(quoted, " "), len(away), them))
	}
	plural := ""
	if len(ids) > 1 {
		plural = "s"
	}
	note := fmt.Sprintf("[the transcript of %d session%s it was handed, %s lines, is not repeated here: %s]",
		len(ids), plural, text.Commas(int64(strings.Count(doc, "\n")+1)), strings.Join(said, "; "))
	after := lines[end+1:]
	for len(after) > 0 && text.TrimSpace(after[0]) == "" {
		after = after[1:]
	}
	for _, l := range after {
		if text.TrimSpace(l) != "" {
			after = append(append([]string{appendixOpen}, after...), appendixClose)
			break
		}
	}
	out := append(append(append([]string{}, lines[:start]...), note), after...)
	return strings.Join(out, "\n"), true
}

func isPreambleHead(s string) bool {
	for _, h := range logs.PreambleHeads {
		if s == h {
			return true
		}
	}
	return false
}

func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

// locate finds the log of a session an inserted document names: beside
// this one, or anywhere a session id is looked for.
func (r *renderer) locate(id string) (string, bool) {
	if !strings.ContainsAny(id, "/\\") && id != "" && id != "." {
		sibling := filepath.Join(filepath.Dir(r.path), id+".jsonl")
		if st, err := os.Stat(sibling); err == nil && st.Mode().IsRegular() {
			return sibling, true
		}
	}
	return logs.Resolve(id, "", true)
}

// sessionIDs are the ids a document's "- session:" lines name, each once,
// in order.
func sessionIDs(doc string) []string {
	const lead = "- session: `"
	var ids []string
	seen := map[string]bool{}
	end := 0
	for pos := 0; pos < len(doc); {
		if pos >= end && strings.HasPrefix(doc[pos:], lead) {
			rest := doc[pos+len(lead):]
			if j := strings.IndexByte(rest, '`'); j > 0 {
				id := rest[:j]
				if !seen[id] {
					seen[id] = true
					ids = append(ids, id)
				}
				end = pos + len(lead) + j + 1
			}
		}
		k := strings.IndexByte(doc[pos:], '\n')
		if k < 0 {
			break
		}
		pos += k + 1
	}
	return ids
}

// queued is a message that arrived while the session was busy, as the user
// record it is, and whether the record was one. A background task's notice
// is not one, nor a message also written as an ordinary one; of a queue
// entry holding several, only the lines no ordinary message holds are
// left. A report from another agent is marked as one.
func (r *renderer) queued(d ordered.Value) (ordered.Value, bool) {
	a := d.Get("attachment")
	if d.Get("type").Str() != "attachment" || a.Kind != ordered.Object || a.Get("type").Str() != "queued_command" || a.Get("prompt").Kind != ordered.String {
		return d, false
	}
	s := text.TrimSpace(a.Get("prompt").Text)
	if s == "" || text.HasPrefixLower(s, "<task-notification>") {
		return d, false
	}
	if r.sent == nil {
		r.sent = userTexts(r.path)
	}
	framed := "\n" + s + "\n"
	if r.sent.has[s] {
		return d, false
	}
	var small []string
	for _, u := range r.sent.order {
		if text.Len(u) < paste.MinPaste {
			small = append(small, u)
		}
	}
	for _, u := range small {
		if strings.Contains("\n"+u+"\n", framed) {
			return d, false
		}
	}
	for _, u := range small {
		if f := "\n" + u + "\n"; strings.Contains(framed, f) {
			framed = strings.Replace(framed, f, "\n", 1)
		}
	}
	s = text.TrimSpace(framed)
	if s == "" {
		return d, false
	}
	block := ordered.Value{Kind: ordered.Object}
	block.Set("type", ordered.Str("text"))
	block.Set("text", ordered.Str(s))
	msg := ordered.Value{Kind: ordered.Object}
	msg.Set("role", ordered.Str("user"))
	msg.Set("content", ordered.Value{Kind: ordered.Array, Arr: []ordered.Value{block}})
	out := logs.With(d, "type", ordered.Str("user"))
	out = logs.With(out, "message", msg)
	if a.Get("origin").Get("kind").Str() == "peer" {
		out = logs.With(out, "turnOrigin", ordered.Str("peer"))
	}
	return out, true
}

// texts is a set of texts that remembers the order they were first seen.
type texts struct {
	has   map[string]bool
	order []string
}

func (t *texts) add(s string) {
	if !t.has[s] {
		t.has[s] = true
		t.order = append(t.order, s)
	}
}

// userTexts are the texts of every user message in the log, as written,
// trimmed, to know a queued copy when it recurs.
func userTexts(path string) *texts {
	t := &texts{has: map[string]bool{}}
	logs.EachRaw(path, func(rec logs.Record) error {
		d := rec.Value
		if d.Get("type").Str() != "user" {
			return nil
		}
		c := d.Get("message").Get("content")
		var all []string
		switch c.Kind {
		case ordered.String:
			all = []string{c.Text}
		case ordered.Array:
			for _, b := range c.Arr {
				if b.Kind == ordered.Object && b.Get("type").Str() == "text" {
					all = append(all, b.Get("text").Str())
				}
			}
		}
		for _, s := range all {
			if s = text.TrimSpace(s); s != "" {
				t.add(s)
			}
		}
		return nil
	})
	return t
}

// wordedMessages are the assistant messages that have words of their own,
// by message id: a message is written as several records, its thinking,
// its text and its calls, so whether it said anything beyond its thinking
// is known only across them.
func wordedMessages(path string) map[string]bool {
	found := map[string]bool{}
	logs.Each(path, func(rec logs.Record) error {
		d := rec.Value
		if d.Get("type").Str() != "assistant" {
			return nil
		}
		m := d.Get("message")
		c := m.Get("content")
		worded := false
		switch c.Kind {
		case ordered.String:
			worded = text.TrimSpace(c.Text) != ""
		case ordered.Array:
			for _, b := range c.Arr {
				if b.Kind == ordered.Object && b.Get("type").Str() == "text" && text.TrimSpace(b.Get("text").Str()) != "" {
					worded = true
					break
				}
			}
		}
		if worded {
			found[messageKey(d, m)] = true
		}
		return nil
	})
	return found
}

// messageKey is what names an assistant message across its records: its
// id, else the record's uuid.
func messageKey(d, m ordered.Value) string {
	if id := m.Get("id"); truthy(id) {
		return idKey(id)
	}
	return idKey(d.Get("uuid"))
}

// The wrapper Claude Code puts around a compaction summary: a header that
// restates the preamble, and a footer addressed to a model resuming then.
const (
	summaryOpen  = "\nSummary:\n"
	summaryClose = "If you need specific details from before compaction"
)

// summaryBody is a compaction summary without the harness's wrapper. A
// claude.ai summary opens instead with a run of bracketed lines, which go.
func summaryBody(s string) string {
	if _, after, ok := strings.Cut(s, summaryOpen); ok {
		s = after
	} else {
		lines := text.Lines(s)
		cut := 0
		for _, l := range lines {
			t := text.TrimSpace(l)
			if t == "" || strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
				cut++
				continue
			}
			break
		}
		if cut > 0 && cut < len(lines) {
			s = strings.Join(lines[cut:], "\n")
		}
	}
	before, _, _ := strings.Cut(s, summaryClose)
	return text.TrimSpace(before)
}
