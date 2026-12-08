package logs

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// limits are the logs read only so far, by key: a restore renders a session's
// log as it stood when the compaction began, while Claude Code goes on
// writing it.
var limits sync.Map

// Limit has every reading of the log at path stop at size bytes, or at the
// end of the last whole record before them, until undo is called. A record
// cut short there, still being written, is left out.
func Limit(path string, size int64) (undo func(), err error) {
	end, err := wholeRecords(path, size)
	if err != nil {
		return nil, err
	}
	key := limitKey(path)
	limits.Store(key, end)
	return func() { limits.Delete(key) }, nil
}

// open opens a log for reading, as far as its limit allows.
func open(path string) (io.ReadCloser, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if end, ok := limits.Load(limitKey(path)); ok {
		return limited{io.LimitReader(f, end.(int64)), f}, nil
	}
	return f, nil
}

type limited struct {
	io.Reader
	io.Closer
}

// limitKey names a log however its path is written: on Windows, without
// regard to case.
func limitKey(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	path = filepath.Clean(path)
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	return path
}

// wholeRecords is where the log's whole records end within its first size
// bytes: at size when a line ends there, or when what follows the last line
// end is a whole record; else just after the last line end.
func wholeRecords(path string, size int64) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	size = max(0, min(size, info.Size()))
	const chunk = 1 << 20
	for from := size; from > 0; {
		start := max(0, from-chunk)
		buf := make([]byte, from-start)
		if _, err := f.ReadAt(buf, start); err != nil && err != io.EOF {
			return 0, err
		}
		if i := bytes.LastIndexByte(buf, '\n'); i >= 0 {
			lineEnd := start + int64(i) + 1
			if lineEnd == size {
				return size, nil
			}
			return lineEnd + tail(f, lineEnd, size), nil
		}
		from = start
	}
	return tail(f, 0, size), nil
}

// tail is how much of the stretch from start to end a reading keeps: all of
// it when it is a whole record, else none.
func tail(f *os.File, start, end int64) int64 {
	buf := make([]byte, end-start)
	if _, err := f.ReadAt(buf, start); err != nil && err != io.EOF {
		return 0
	}
	if t := bytes.TrimSpace(buf); len(t) > 0 && json.Valid(t) {
		return end - start
	}
	return 0
}
