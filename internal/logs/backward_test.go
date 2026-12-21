package logs

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBackwardGivesTheLinesLastFirst: every line of a log, whatever its
// length against what is read at a time, comes once, the last first, with
// where it ends; from a place in the file, the line cut short there is left
// out; and it stops when asked.
func TestBackwardGivesTheLinesLastFirst(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	random := rand.New(rand.NewPCG(1, 2))
	lengths := []int{0, 1, 2, 80, 4000, 256 << 10, 256<<10 - 1, 256<<10 + 1, 700 << 10}
	for round := range 40 {
		var lines []string
		for k := range 1 + random.IntN(30) {
			n := random.IntN(200)
			if random.IntN(6) == 0 {
				n = lengths[random.IntN(len(lengths))]
			}
			lines = append(lines, (fmt.Sprint(k, " ") + strings.Repeat("x", n))[:max(n, 0)])
		}
		content := strings.Join(lines, "\n")
		if round%2 == 0 {
			content += "\n"
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		// From the end, and from places inside.
		for _, from := range []int64{0, int64(len(content)), int64(random.IntN(len(content) + 1)), int64(random.IntN(len(content) + 1))} {
			whole := content
			if from > 0 && from < int64(len(content)) {
				whole = content[:from]
				if !strings.HasSuffix(whole, "\n") {
					whole = whole[:strings.LastIndexByte(whole, '\n')+1]
				}
			}
			var want []string
			var ends []int64
			end := int64(0)
			for _, l := range strings.SplitAfter(whole, "\n") {
				if l == "" {
					continue
				}
				end += int64(len(l))
				want, ends = append(want, strings.TrimSuffix(l, "\n")), append(ends, end)
			}
			n := len(want)
			err := Backward(path, from, func(line []byte, end int64) bool {
				n--
				if n < 0 || string(line) != want[n] || end != ends[n] {
					t.Fatalf("round %d from %d of %d: line %d of %d is %d bytes ending at %d", round, from, len(content), n, len(want), len(line), end)
				}
				return true
			})
			if err != nil || n != 0 {
				t.Fatalf("round %d from %d of %d: %d of %d lines never came: %v", round, from, len(content), n, len(want), err)
			}
		}
	}
	calls := 0
	Backward(path, 0, func([]byte, int64) bool { calls++; return false })
	if calls != 1 {
		t.Errorf("it went on %d times after it was told to stop", calls-1)
	}
	if err := Backward(filepath.Join(t.TempDir(), "none"), 0, func([]byte, int64) bool { return true }); err == nil {
		t.Error("a log that isn't there gives no error")
	}
}
