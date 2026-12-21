package logs

import (
	"bytes"
	"io"
	"os"
)

// Upto is a log as far as it counts: its first Size bytes, as it stood at some
// time, or the whole of it with Size 0.
type Upto struct {
	Path string `json:"path"`
	Size int64  `json:"size,omitempty"`
}

// Backward calls fn with the lines of the log at path, the last first, without
// their line ends, and where each ends in the file, its line end included.
// from is where to start: at that many bytes into the file, or at its end when
// it is 0 or past it. A line cut short there is left out, unless the file ends
// with it. It stops when fn returns false.
func Backward(path string, from int64, fn func(line []byte, end int64) bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	size := info.Size()
	if from <= 0 || from > size {
		from = size
	}
	const chunk = 256 << 10
	// held is what has been read and not given: the end of a line whose start
	// lies before at. end is where held ends.
	var held []byte
	at, end := from, from
	first := true
	for at > 0 {
		start := max(0, at-chunk)
		buf := make([]byte, at-start, at-start+int64(len(held)))
		if _, err := f.ReadAt(buf, start); err != nil && err != io.EOF {
			return err
		}
		held = append(buf, held...)
		at = start
		for {
			// A line end that closes held belongs to its last line.
			body := held
			if n := len(body); n > 0 && body[n-1] == '\n' {
				body = body[:n-1]
			} else if first && from < size {
				// Started in the middle of a line: it is left out.
				i := bytes.LastIndexByte(held, '\n')
				if i < 0 {
					break
				}
				held, end, first = held[:i+1], end-int64(len(held)-i-1), false
				continue
			}
			i := bytes.LastIndexByte(body, '\n')
			if i < 0 {
				break
			}
			first = false
			if !fn(body[i+1:], end) {
				return nil
			}
			end -= int64(len(held) - i - 1)
			held = held[:i+1]
		}
	}
	if len(held) > 0 && !(first && from < size && held[len(held)-1] != '\n') {
		fn(bytes.TrimSuffix(held, []byte("\n")), end)
	}
	return nil
}
