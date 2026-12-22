package check

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/ordered"
)

// session checks a session's last restore: the newest its log records, and the
// hook failures around it.
func (c checker) session(id, log string) int {
	found, err := scanRestore(log)
	if err != nil {
		fmt.Fprintf(c.stderr, "pipefall check: %v\n", err)
		return 1
	}
	if !c.show {
		fmt.Fprintf(c.stdout, "session %s: compactions in its log: %d\n", id, found.compactions)
	}
	c.restore(found, id, log)
	if c.show {
		return 0
	}
	failed := fmt.Sprint(len(found.failures))
	if len(found.failures) > 0 {
		failed += " (" + strings.Join(found.failures, ", ") + ")"
	}
	fmt.Fprintf(c.stdout, "hook errors around it: %s; pipefall errors for it: %s\n", failed, c.failures(id))
	return 0
}

// restore says how the newest restore of the conversation id went in.
func (c checker) restore(found restoreFound, id, log string) {
	if !found.restored {
		fmt.Fprintln(c.stdout, "restore: NONE was inserted")
		return
	}
	if !c.show {
		fmt.Fprintf(c.stdout, "restore inserted at %s\n", found.at)
	}
	c.holds(found.in, id)
	c.report("restore", found.in, id, log)
}

// restoreFound is what a session's or an agent's log says of its newest restore.
type restoreFound struct {
	in          logs.Insertion // the restore, as its hooks' records say
	restored    bool
	at          string // when it went in
	compactions int
	failures    []string // the hooks that failed around it, by their records
}

var (
	failureMark = []byte(`"hook_non_blocking_error"`)
	contextMark = []byte(`"hook_additional_context"`)
	successMark = []byte(`"hook_success"`)
	replyMark   = []byte(`"type":"assistant"`)
)

// scanRestore reads a log for its newest restore, and for the hook
// failures recorded between the compaction before it and the reply after it.
// Claude Code records a compaction's SessionStart hooks after the compaction
// itself, so they lie in that stretch. With no restore, the stretch is the one
// after the newest compaction.
func scanRestore(log string) (restoreFound, error) {
	var found restoreFound
	f, err := os.Open(log)
	if err != nil {
		return found, err
	}
	defer f.Close()
	type failure struct {
		index int
		name  string
	}
	var failures []failure
	var replies []int
	// The newest compaction so far, the restore, and the compaction before it.
	boundary, restored, from := -1, -1, -1
	var hooks logs.Hooks
	reader := bufio.NewReaderSize(f, 1<<20)
	read := int64(0)
	for index := 0; ; index++ {
		line, readErr := reader.ReadBytes('\n')
		at := read
		read += int64(len(line))
		switch {
		case logs.IsBoundary(line):
			var r struct {
				Subtype string `json:"subtype"`
			}
			if json.Unmarshal(line, &r) == nil && r.Subtype == "compact_boundary" {
				found.compactions++
				boundary = index
			}
		case bytes.Contains(line, failureMark):
			var r struct {
				Type       string `json:"type"`
				Attachment struct {
					Type string `json:"type"`
					Hook string `json:"hookName"`
				} `json:"attachment"`
			}
			if json.Unmarshal(line, &r) == nil && r.Type == "attachment" && r.Attachment.Type == "hook_non_blocking_error" {
				failures = append(failures, failure{index, cmp.Or(r.Attachment.Hook, "?")})
			}
		case bytes.Contains(line, successMark) || bytes.Contains(line, contextMark):
			d, err := ordered.Decode(bytes.TrimSpace(line))
			if err != nil {
				break
			}
			if in, ok := hooks.Read(d); ok && in.Kind == logs.RestoreKind && in.Hook == "SessionStart" {
				in.At = at
				found.in, found.restored, found.at = in, true, d.Get("timestamp").Str()
				restored, from = index, boundary
			}
		case bytes.Contains(line, replyMark):
			var r struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(line, &r) == nil && r.Type == "assistant" {
				replies = append(replies, index)
			}
		}
		if readErr != nil {
			break
		}
	}
	if !found.restored {
		if from = boundary; from < 0 {
			return found, nil
		}
	}
	until := -1
	if i := sort.SearchInts(replies, max(from, restored)+1); i < len(replies) {
		until = replies[i]
	}
	for _, failure := range failures {
		if failure.index > from && (until < 0 || failure.index < until) {
			found.failures = append(found.failures, failure.name)
		}
	}
	return found, nil
}
