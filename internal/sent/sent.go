// Package sent reads what Claude Code sent the model, from the request
// records a session's log keeps (api-request-blob: the request's text), and
// keeps the join Claude Code puts between hooks' added contexts as last seen
// there.
//
// Claude Code puts an event's hooks' added contexts into the model's input as
// one block: a heading of its own, then the texts, joined. Pipefall cuts a
// transcript for that join, so that the block is the transcript exactly. The
// join was one line end when measured (Claude Code 2.1.340), and is that until
// a request record shows another: then the next parts are cut for the join
// seen (Joiner), and the person is told.
package sent

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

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

// Block is the model's text for one hooks' added context, as a request record
// holds it.
type Block struct {
	// Heading is Claude Code's own text before the first item: from the
	// blank line before it, or the start of the text.
	Heading string
	// After is the text from the first item on, to the end of the request
	// text that holds it.
	After string
}

// Find reads a log from offset for the first request record whose text holds
// first, the first item of a hooks' added context, and gives the block there.
// ok is false where no record holds it, as in logs of a Claude Code that kept
// none.
func Find(log string, offset int64, first string) (Block, bool) {
	if first == "" {
		return Block{}, false
	}
	f, err := os.Open(log)
	if err != nil {
		return Block{}, false
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return Block{}, false
	}
	reader := bufio.NewReaderSize(f, 1<<20)
	for read := int64(0); read < 512<<20; {
		line, err := reader.ReadBytes('\n')
		read += int64(len(line))
		if bytes.Contains(line, []byte(`"api-request-blob"`)) {
			if d, derr := ordered.Decode(bytes.TrimSpace(line)); derr == nil && d.Get("type").Str() == "api-request-blob" {
				var found Block
				ok := false
				texts(d.Get("message"), func(s string) bool {
					if i := strings.Index(s, first); i >= 0 {
						start := strings.LastIndex(s[:i], "\n\n")
						if start < 0 {
							start = 0
						} else {
							start += 2
						}
						found, ok = Block{Heading: s[start:i], After: s[i:]}, true
						return true
					}
					return false
				})
				if ok {
					return found, true
				}
			}
		}
		if err != nil {
			break
		}
	}
	return Block{}, false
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

// Observed is the join between the items as the block holds them, when every
// two in a row are joined the same way; ok is false with fewer than two items
// or no one join.
func Observed(after string, items []string) (string, bool) {
	if len(items) < 2 || !strings.HasPrefix(after, items[0]) {
		return "", false
	}
	pos := len(items[0])
	joiner, known := "", false
	for _, item := range items[1:] {
		i := strings.Index(after[pos:], item)
		if i < 0 {
			return "", false
		}
		gap := after[pos : pos+i]
		if known && gap != joiner {
			return "", false
		}
		joiner, known = gap, true
		pos += i + len(item)
	}
	return joiner, true
}

// Compare says whether the model's text after the heading is the transcript,
// byte for byte: where the block ends the record doesn't say, so whatever
// Claude Code put after it may follow. It gives the first byte that differs,
// or -1.
func Compare(after, transcript string) (bool, int) {
	n := min(len(after), len(transcript))
	for i := range n {
		if after[i] != transcript[i] {
			return false, i
		}
	}
	if len(after) < len(transcript) {
		return false, n
	}
	return true, -1
}
