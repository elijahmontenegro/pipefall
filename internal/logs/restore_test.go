package logs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/ordered"
)

func TestALimitedLogIsReadAsFarAsItsWholeRecords(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "s.jsonl")
	first := `{"type":"user","uuid":"a"}`
	second := `{"type":"user","uuid":"b"}`
	read := func() []string {
		var uuids []string
		Each(log, func(r Record) error {
			if r.Value.Kind == ordered.Missing {
				uuids = append(uuids, "unparseable")
			} else {
				uuids = append(uuids, r.Value.Get("uuid").Str())
			}
			return nil
		})
		return uuids
	}
	for _, c := range []struct {
		name, text string
		size       int
		want       string
	}{
		{"at a line's end", first + "\n" + second + "\n", len(first) + 1, "a"},
		{"inside the next record", first + "\n" + second + "\n", len(first) + 5, "a"},
		{"a whole record without its line end", first + "\n" + second, len(first) + 1 + len(second), "a b"},
		{"past the end", first + "\n", 1000, "a"},
		{"inside the first record", first + "\n", 5, ""},
		{"nothing", first + "\n", 0, ""},
	} {
		os.WriteFile(log, []byte(c.text), 0o644)
		undo, err := Limit(log, int64(c.size))
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(read(), " "); got != c.want {
			t.Errorf("%s: read %q", c.name, got)
		}
		undo()
		if got := read(); len(got) == 0 {
			t.Errorf("%s: still limited once undone", c.name)
		}
	}
	// The limit holds however the path is written.
	os.WriteFile(log, []byte(first+"\n"+second+"\n"), 0o644)
	undo, _ := Limit(filepath.Join(dir, ".", "s.jsonl"), int64(len(first)+1))
	defer undo()
	if got := strings.Join(read(), " "); got != "a" {
		t.Errorf("another spelling of the path: %q", got)
	}
}
