package restore

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"

	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/ordered"
)

// Stats is what Measure found in a log.
type Stats struct {
	// Tokens is the newest reply's usage: the context it was given and what
	// it wrote, about what the session held when it compacted. Claude Code's
	// own replies (the model "<synthetic>") report none and are passed over.
	Tokens int64
	// Boundary is the newest compaction's figure for what the session held.
	Boundary int64
	// Restores are the earlier restores in the log: each one line in the
	// rendering.
	Restores int
}

var (
	prefixMark   = []byte(Prefix)
	usageMark    = []byte(`"usage":{`)
	boundaryMark = []byte(`"subtype":"compact_boundary"`)
)

// Measure reads a log's first size bytes for what the session held and for
// its earlier restores. A last line cut short is passed over.
func Measure(log string, size int64) (Stats, error) {
	var st Stats
	f, err := os.Open(log)
	if err != nil {
		return st, err
	}
	defer f.Close()
	reader := bufio.NewReaderSize(io.LimitReader(f, size), 1<<20)
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 && (line[len(line)-1] == '\n' || json.Valid(line)) {
			if bytes.Contains(line, prefixMark) {
				if d, err := ordered.Decode(bytes.TrimSpace(line)); err == nil {
					if _, ok := logs.RestoreOf(d); ok {
						st.Restores++
					}
				}
			} else {
				st.track(line)
			}
		}
		if readErr == io.EOF {
			return st, nil
		}
		if readErr != nil {
			return st, readErr
		}
	}
}

// track notes a record's figures: a reply's usage, or a compaction's.
func (st *Stats) track(line []byte) {
	if bytes.Contains(line, boundaryMark) {
		var r struct {
			Subtype string `json:"subtype"`
			Compact struct {
				PreTokens int64 `json:"preTokens"`
			} `json:"compactMetadata"`
		}
		if json.Unmarshal(line, &r) == nil && r.Subtype == "compact_boundary" && r.Compact.PreTokens > 0 {
			st.Boundary = r.Compact.PreTokens
		}
		return
	}
	if !bytes.Contains(line, usageMark) {
		return
	}
	var r struct {
		Type    string `json:"type"`
		Message struct {
			Usage struct {
				Input   int64 `json:"input_tokens"`
				Created int64 `json:"cache_creation_input_tokens"`
				Read    int64 `json:"cache_read_input_tokens"`
				Output  int64 `json:"output_tokens"`
			} `json:"usage"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &r) != nil || r.Type != "assistant" {
		return
	}
	u := r.Message.Usage
	if sum := u.Input + u.Created + u.Read + u.Output; sum > 0 {
		st.Tokens = sum
	}
}

// Items are the texts of an added context's content: a list of them, or one.
func Items(content json.RawMessage) []string {
	var list []any
	if json.Unmarshal(content, &list) == nil {
		var items []string
		for _, item := range list {
			if s, ok := item.(string); ok {
				items = append(items, s)
			}
		}
		return items
	}
	var one string
	if json.Unmarshal(content, &one) == nil && one != "" {
		return []string{one}
	}
	return nil
}
