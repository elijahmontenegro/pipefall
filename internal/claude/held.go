package claude

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
)

var usageMark = []byte(`"usage":{`)

// Held is what an agent held when its log stopped, in tokens: the context its
// last reply was given, as Claude Code records the reply's usage (input, cache
// read and cache creation), among the log's first size bytes. It is 0 when no
// reply there records one: Claude Code's own replies (the model "<synthetic>")
// record none, and are passed over. It reads the log backwards from size, a
// mebibyte at a time, so a long log costs no more than a short one.
func Held(log string, size int64) int64 {
	f, err := os.Open(log)
	if err != nil {
		return 0
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil {
		return 0
	} else if info.Size() < size {
		size = info.Size()
	}
	chunk := int64(1 << 20)
	for end := size; end > 0; {
		start := max(0, end-chunk)
		buf := make([]byte, end-start)
		if n, err := f.ReadAt(buf, start); err != nil && !(errors.Is(err, io.EOF) && n == len(buf)) {
			return 0
		}
		if start == 0 {
			return lastHeld(buf)
		}
		// The first line may begin before the chunk: it is read with the
		// chunk before. A chunk within one line, its only line end at most
		// its last byte, takes a bigger chunk.
		cut := bytes.IndexByte(buf, '\n')
		if cut < 0 || cut == len(buf)-1 {
			chunk *= 2
			continue
		}
		if tokens := lastHeld(buf[cut+1:]); tokens > 0 {
			return tokens
		}
		end = start + int64(cut) + 1
	}
	return 0
}

// lastHeld is what the last reply among whole lines records, or 0.
func lastHeld(buf []byte) int64 {
	for len(buf) > 0 {
		line := buf
		if i := bytes.LastIndexByte(buf[:len(buf)-1], '\n'); i >= 0 {
			line, buf = buf[i+1:], buf[:i+1]
		} else {
			buf = nil
		}
		if !bytes.Contains(line, usageMark) {
			continue
		}
		var r struct {
			Type    string `json:"type"`
			Message struct {
				Usage struct {
					Input   int64 `json:"input_tokens"`
					Created int64 `json:"cache_creation_input_tokens"`
					Read    int64 `json:"cache_read_input_tokens"`
				} `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &r) != nil || r.Type != "assistant" {
			continue
		}
		if u := r.Message.Usage; u.Input+u.Created+u.Read > 0 {
			return u.Input + u.Created + u.Read
		}
	}
	return 0
}
