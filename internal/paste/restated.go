package paste

import (
	"strings"

	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/ordered"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// Block names one block of a message: the record's uuid and the block's
// place in the message's content, from 0.
type Block struct {
	UUID  string
	Index int
}

// Judge finds the blocks of a session that restate what came before them.
// It takes the session's records in the file's order, accumulating what has
// been said, so a block is judged only against what preceded it: the first
// appearance of anything always survives, a transcript of another session
// pasted in to carry context included.
//
// A block restates the session when it is a user's text, MinPaste
// characters long or opening with a transcript document's first line; it
// comes at a seam; Coverage of its shingles were said before; and the run of
// its lines already held (Covered) is MinSpan characters or more. Such a
// block's span goes in Marks.
type Judge struct {
	// Corpus is what has been said: shared by the sessions of one
	// document, so a later session's copies of an earlier one are
	// restatements. It is extended as records come.
	Corpus *Set
	// Dropped are the records a rewind or a regenerated answer left
	// behind. They are no part of the document, so nothing restates
	// them.
	Dropped map[string]bool
	// Marks are the spans to elide, by block.
	Marks map[Block]Span

	// moved is set once the user has said something since the last seam;
	// the top of a log is a seam.
	moved bool
}

// Restated reads the log at path through a Judge and gives its marks.
func Restated(path string, corpus *Set, dropped map[string]bool) (map[Block]Span, error) {
	j := Judge{Corpus: corpus, Dropped: dropped}
	err := logs.Each(path, func(r logs.Record) error {
		j.Add(r.Value)
		return nil
	})
	return j.Marks, err
}

// Add takes the next record of the session, normalised.
func (j *Judge) Add(d ordered.Value) {
	if j.Corpus == nil {
		j.Corpus = &Set{}
	}
	if j.Marks == nil {
		j.Marks = map[Block]Span{}
	}
	msg := d.Get("message")
	u := d.Get("uuid")
	if msg.Kind != ordered.Object || u.Kind == ordered.String && j.Dropped[u.Text] {
		return
	}
	if t := d.Get("type"); t.Kind != ordered.String || t.Text != "user" && t.Text != "assistant" {
		return
	}
	user := msg.Get("role").Str() == "user"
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
	for i, b := range blocks {
		if b.Kind != ordered.Object {
			continue
		}
		s := blockText(b)
		if s == "" {
			continue
		}
		isText := b.Get("type").Str() == "text"
		seam := IsSeam(text.Head(s, 4000))
		if seam {
			j.moved = false
		}
		said := isText && user
		g := Shingles(s)
		if said && (len(s) >= MinPaste && text.Len(s) >= MinPaste || startsWithHead(strings.TrimLeftFunc(s, text.IsSpace))) {
			if !j.moved && len(g) > 0 && j.Corpus.share(g, Coverage) {
				id := Block{u.Str(), i}
				sp, ok := Covered(s, j.Corpus)
				if ok && sp.Chars >= MinSpan {
					j.Marks[id] = sp
				}
			}
		}
		j.Corpus.addAll(g)
		if said && len(s) > 400 && text.Len(s) > 400 && !seam {
			j.moved = true
		}
	}
}

// blockText is what a block says: its text, or else its content when that
// is a string. Text that is set but is not a string says nothing.
func blockText(b ordered.Value) string {
	if t := b.Get("text"); logs.Truthy(t) {
		return t.Str()
	}
	return b.Get("content").Str()
}
