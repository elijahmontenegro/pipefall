// Package sent reads what Claude Code sent the model, from the request
// records a session's log keeps (api-request-blob: the request's text), and
// keeps the join Claude Code puts between hooks' added contexts as last seen
// there.
//
// Claude Code puts an event's hooks' added contexts into the model's input as
// one block: a heading of its own, then the texts, joined. Pipefall cuts a
// transcript for that join, so that the block is the transcript exactly, but for
// one thing: where a text names Claude Code's own reminder tag, Claude Code writes
// its bracket another way (Written). The join was one line end when measured
// (Claude Code 2.1.340), and is that until a request record shows another: then
// the next parts are cut for the join seen (Joiner), and the person is told.
package sent

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/ordered"
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/parts"
)

// Default is the join measured on Claude Code 2.1.340: one line end.
const Default = parts.Joiner

// seen is the join as last seen, in pipefall's state.
type seen struct {
	Joiner string    `json:"joiner"`
	At     time.Time `json:"at"`
	Log    string    `json:"log"`
}

func statePath() string { return filepath.Join(own.State(), "join.json") }

// Joiner is the join Claude Code puts between hooks' added contexts, as a
// request record last showed it, else Default.
func Joiner() string {
	var s seen
	data, err := os.ReadFile(statePath())
	if err != nil || json.Unmarshal(data, &s) != nil {
		return Default
	}
	return s.Joiner
}

// Learn keeps a join seen in a request record, and reports whether it differs
// from the one the parts were being cut for.
func Learn(joiner, log string) (bool, error) {
	before := Joiner()
	if joiner == before {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(statePath()), 0o755); err != nil {
		return false, err
	}
	data, _ := json.Marshal(seen{Joiner: joiner, At: time.Now().UTC(), Log: log})
	staging := statePath() + ".tmp"
	if err := os.WriteFile(staging, data, 0o644); err != nil {
		return false, err
	}
	return true, os.Rename(staging, statePath())
}

// Changed is the line the person is told when the join changed.
func Changed(before, now string) string {
	return "pipefall: Claude Code now joins hooks' texts with " + quoted(now) + ", not " + quoted(before) +
		"; the next handovers and restores are cut for it."
}

func quoted(s string) string {
	data, _ := json.Marshal(s)
	return string(data)
}

// between is what may stand in the reminder tag before its name, on either side of
// the slash: white space, control characters, and private-use ones of the basic
// plane.
const between = `[\pZ\p{Cc}\x{FEFF}\x{E000}-\x{F8FF}]*`

// tag is Claude Code's reminder tag, opening or closing, as far as its name. The
// name's letters are spelled out in both cases, for (?i) would take a long s too.
var tag = regexp.MustCompile("<" + between + "/?" + between + `[Ss][Yy][Ss][Tt][Ee][Mm]-[Rr][Ee][Mm][Ii][Nn][Dd][Ee][Rr]\b`)

// Written is a text of hooks as Claude Code writes it into the model's input, and
// how many reminder tags in it that changed. <system-reminder> is the tag it marks its
// own notes to the model with, so a hook's text may hold none: the bracket of each,
// opening or closing, is written "&lt;", once the texts are joined, and nothing else is
// changed. (Measured on Claude Code 2.1.355, with every kind of character; the request
// records of 2.1.337 and 2.1.354 hold the same.)
func Written(s string) (written string, tags int) {
	written = tag.ReplaceAllStringFunc(s, func(t string) string {
		tags++
		return "&lt;" + t[1:]
	})
	return written, tags
}

// Block is the model's text for one hooks' added context, as a request record
// holds it.
type Block struct {
	// Heading is Claude Code's own text before the first hook's: from the
	// blank line before it, or the start of the text.
	Heading string
	// After is the text from the first hook's on, to the end of the request
	// text that holds it, and Own is as much of that as starts with pipefall's
	// first: another hook's text can stand before it.
	After, Own string
}

// Find reads a log from an insertion of pipefall's on, for the request that gave it
// to the model, and gives the block there. Claude Code records that request before
// the reply to it, so the reading ends at the next reply. The block is known by
// pipefall's first text: it opens as that does, and where several do, it goes on as
// it the longest. So a difference in that text is found as one too (Compare). ok is
// false where no request holds it, as in the logs of a Claude Code that kept none.
func Find(log string, in logs.Insertion) (found Block, ok bool) {
	if len(in.Items) == 0 {
		return Block{}, false
	}
	f, err := os.Open(log)
	if err != nil {
		return Block{}, false
	}
	defer f.Close()
	if _, err := f.Seek(in.At, io.SeekStart); err != nil {
		return Block{}, false
	}
	own, _ := Written(in.Items[0])
	first, _ := Written(in.All[0])
	opening, longest := own[:min(len(own), 32)], 0
	reader := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := reader.ReadBytes('\n')
		if bytes.Contains(line, requestMark) || bytes.Contains(line, replyMark) {
			d, _ := ordered.Decode(bytes.TrimSpace(line))
			switch d.Get("type").Str() {
			case "assistant":
				return found, longest > 0
			case "api-request-blob":
				texts(d.Get("message"), func(s string) bool {
					for from := 0; longest < len(own); from++ {
						i := strings.Index(s[from:], opening)
						if i < 0 {
							return false
						}
						from += i
						if n := common(s[from:], own); n > longest {
							found, longest = block(s, from, first, own), n
						}
					}
					return true
				})
			}
		}
		if err != nil || longest == len(own) {
			return found, longest > 0
		}
	}
}

// block is the block in s, where pipefall's own text is at a place, and the first of
// all, the same or another hook's before it, is first.
func block(s string, at int, first, own string) Block {
	start := at
	if first != own {
		if i := strings.LastIndex(s[:at], first); i >= 0 {
			start = i
		}
	}
	heading := 0
	if i := strings.LastIndex(s[:start], "\n\n"); i >= 0 {
		heading = i + 2
	}
	return Block{Heading: s[heading:start], After: s[start:], Own: s[at:]}
}

var (
	requestMark = []byte(`"api-request-blob"`)
	replyMark   = []byte(`"type":"assistant"`)
)

// common is how many bytes two texts have in common, from their start.
func common(a, b string) int {
	n := min(len(a), len(b))
	for i := range n {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}

// texts calls fn with each string in v, depth first, until fn says stop.
func texts(v ordered.Value, fn func(string) bool) bool {
	switch v.Kind {
	case ordered.String:
		return fn(v.Text)
	case ordered.Array:
		for _, x := range v.Arr {
			if texts(x, fn) {
				return true
			}
		}
	case ordered.Object:
		for _, m := range v.Obj {
			if texts(m.Value, fn) {
				return true
			}
		}
	}
	return false
}

// Observed is the join between the items as a block (After) holds them, when every
// two in a row are joined the same way; ok is false with fewer than two items
// or no one join.
func Observed(after string, items []string) (joiner string, ok bool) {
	if len(items) < 2 {
		return "", false
	}
	pos := 0
	for i, item := range items {
		item, _ = Written(item)
		at := strings.Index(after[pos:], item)
		gap := after[pos : pos+max(0, at)]
		if at < 0 || i == 0 && at > 0 || i > 1 && gap != joiner {
			return "", false
		}
		joiner = gap
		pos += at + len(item)
	}
	return joiner, true
}

// Compare says whether the model's text, from pipefall's first on (Block.Own), is the
// transcript as Claude Code writes it, byte for byte: where the block ends the record doesn't
// say, so whatever Claude Code put after it may follow. It gives the first byte of
// the model's text that differs, or -1, and how many reminder tags in the transcript
// Claude Code writes its own way.
func Compare(own, transcript string) (same bool, at, tags int) {
	transcript, tags = Written(transcript)
	if at = common(own, transcript); at < len(transcript) {
		return false, at, tags
	}
	return true, -1, tags
}
