package logs

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"

	"github.com/elijahmontenegro/pipefall/internal/ordered"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// HandedFrom is the log whose transcript pipefall's handover inserted into
// the log at path, and whether it is on disk. The first handover decides: its
// last "- session:" line names the newest session it holds. An agent's log
// sits beside its predecessor's; any other is looked for everywhere.
func HandedFrom(path string) (string, bool) {
	f, err := open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	found, ok := "", false
	stop := errStop
	var hooks Hooks
	text.EachLine(f, func(line []byte, _ int) error {
		// Only lines that spell a hook record's type out are read, a cheap
		// test before parsing; a type written with escapes is passed over.
		if !bytes.Contains(line, []byte("hook_additional_context")) && !bytes.Contains(line, []byte("hook_success")) {
			return nil
		}
		line = bytes.TrimFunc(line, text.IsSpace)
		d, err := ordered.Decode(line)
		if err != nil || d.Kind != ordered.Object {
			return nil
		}
		in, is := hooks.Read(d)
		if !is || in.Kind != HandoverKind {
			return nil
		}
		ids := sessionLines(in.Text())
		if len(ids) == 0 {
			return stop
		}
		id := ids[len(ids)-1]
		if !strings.ContainsAny(id, `/\`) {
			sibling := filepath.Join(filepath.Dir(path), id+".jsonl")
			if st, err := os.Stat(sibling); err == nil && st.Mode().IsRegular() {
				found, ok = sibling, true
				return stop
			}
		}
		found, ok = Resolve(id, "", true)
		return stop
	})
	return found, ok
}

var errStop = errorString("stop")

type errorString string

func (e errorString) Error() string { return string(e) }

// sessionLines are the ids of a document's "- session: `ID`" lines, each at
// the start of a line. An id runs to the next backquote, line ends included.
func sessionLines(doc string) []string {
	const head = "- session: `"
	var ids []string
	// at is always a line's start; a match may run over line ends, and the
	// next starts at the first line start after it.
	for at := 0; at < len(doc); {
		from := at
		if strings.HasPrefix(doc[at:], head) {
			rest := doc[at+len(head):]
			if end := strings.IndexByte(rest, '`'); end > 0 {
				ids = append(ids, rest[:end])
				from = at + len(head) + end + 1
			}
		}
		nl := strings.IndexByte(doc[from:], '\n')
		if nl < 0 {
			break
		}
		at = from + nl + 1
	}
	return ids
}

// UncompactedTurns counts the turns after a log's last compaction: what it
// still holds live. Zero means it compacted and then stopped; a log that
// never compacted counts every turn. A turn is a prompt the user typed, or
// an assistant message that says something or makes a call.
func UncompactedTurns(path string) int {
	since := 0
	Each(path, func(r Record) error {
		d := r.Value
		if d.Kind != ordered.Object {
			return nil
		}
		msg := d.Get("message")
		kind := d.Get("type").Str()
		if msg.Kind != ordered.Object || Truthy(d.Get("isMeta")) || kind != "user" && kind != "assistant" {
			return nil
		}
		content := msg.Get("content")
		var blocks []ordered.Value
		switch content.Kind {
		case ordered.String:
			b := ordered.Value{Kind: ordered.Object}
			b.Set("type", ordered.Str("text"))
			b.Set("text", content)
			blocks = []ordered.Value{b}
		case ordered.Array:
			blocks = content.Arr
		}
		var texts []string
		for _, b := range blocks {
			if b.Kind == ordered.Object && b.Get("type").Str() == "text" {
				texts = append(texts, b.Get("text").Str())
			}
		}
		joined := strings.Join(texts, "\n")
		if Truthy(d.Get("compactionSummary")) {
			since = 0
		}
		if msg.Get("role").Str() == "user" {
			if IsCompactionSummary(joined) {
				since = 0
				return nil
			}
			t := text.TrimSpace(joined)
			if SkipUserMessage(content) || t == "" || strings.EqualFold(t, "/compact") || strings.EqualFold(t, "/clear") || strings.HasPrefix(t, Interrupted) {
				return nil
			}
		} else if !hasBlock(blocks, "text", "tool_use") {
			return nil
		}
		since++
		return nil
	})
	return since
}

func hasBlock(blocks []ordered.Value, kinds ...string) bool {
	for _, b := range blocks {
		if b.Kind != ordered.Object {
			continue
		}
		for _, k := range kinds {
			if b.Get("type").Str() == k {
				return true
			}
		}
	}
	return false
}
