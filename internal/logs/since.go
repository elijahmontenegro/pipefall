package logs

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
)

var (
	boundaryMark = []byte(`"subtype":"compact_boundary"`)
	replyMark    = []byte(`"type":"assistant"`)
)

// IsBoundary reports whether a line of a log is a compaction's boundary, which
// Claude Code writes where a session, or an agent, compacted.
func IsBoundary(line []byte) bool { return bytes.Contains(line, boundaryMark) }

// Since is what the log at path recorded after its first offset bytes: whether
// the session, or the agent, went on, and until then, how many compactions. It
// went on when a reply is there. Claude Code records none while a session
// compacts: over 655 compactions recorded as they happened, none was, and the
// last had come 2 s or more before. A log shorter than offset is another than
// the one asked about.
func Since(path string, offset int64) (compactions int, wentOn bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || info.Size() < offset {
		return 0, err == nil
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return 0, false
	}
	reader := bufio.NewReaderSize(f, 1<<16)
	for {
		line, err := reader.ReadBytes('\n')
		switch {
		case IsBoundary(line):
			compactions++
		case bytes.Contains(line, replyMark):
			var r struct {
				Type    string `json:"type"`
				Message struct {
					Model string `json:"model"`
				} `json:"message"`
			}
			if json.Unmarshal(line, &r) == nil && r.Type == "assistant" && r.Message.Model != "<synthetic>" {
				return compactions, true
			}
		}
		if err != nil {
			return compactions, false
		}
	}
}
