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
	// Restores are the earlier restores in the log: each one line in the
	// rendering.
	Restores int
}

var (
	boundaryMark = []byte(`"subtype":"compact_boundary"`)
	successMark  = []byte(`"hook_success"`)
	contextMark  = []byte(`"hook_additional_context"`)
)

// Measure reads a log's first size bytes for its earlier restores, known by
// the hooks that put them in (logs.Hooks). A last line cut short is passed
// over.
func Measure(log string, size int64) (Stats, error) {
	var st Stats
	f, err := os.Open(log)
	if err != nil {
		return st, err
	}
	defer f.Close()
	var hooks logs.Hooks
	reader := bufio.NewReaderSize(io.LimitReader(f, size), 1<<20)
	for {
		line, readErr := reader.ReadBytes('\n')
		whole := len(line) > 0 && (line[len(line)-1] == '\n' || json.Valid(line))
		if whole && (bytes.Contains(line, successMark) || bytes.Contains(line, contextMark)) {
			if d, err := ordered.Decode(bytes.TrimSpace(line)); err == nil {
				if in, ok := hooks.Read(d); ok && in.Kind == logs.RestoreKind {
					st.Restores++
				}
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
