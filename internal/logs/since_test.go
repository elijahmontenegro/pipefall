package logs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSinceSaysWhetherASessionWentOn: a reply after the offset says that it did;
// a compaction's boundary, the summary, a prompt, a hook's record, or Claude
// Code's own reply, which it writes for an error, do not. The compactions are
// counted as far as the reply.
func TestSinceSaysWhetherASessionWentOn(t *testing.T) {
	const (
		reply     = `{"type":"assistant","isSidechain":true,"message":{"model":"test-model","content":[]}}`
		synthetic = `{"type":"assistant","isApiErrorMessage":true,"message":{"model":"<synthetic>","content":[]}}`
		boundary  = `{"type":"system","subtype":"compact_boundary"}`
		prompt    = `{"type":"user","message":{"role":"user","content":"what is \"type\":\"assistant\"?"}}`
		blob      = `{"type":"api-request-blob","message":{"content":"{\"type\":\"assistant\"}"}}`
	)
	before := []string{reply, prompt, reply}
	offset := int64(len(strings.Join(before, "\n")) + 1)
	path := filepath.Join(t.TempDir(), "s.jsonl")
	for _, c := range []struct {
		name        string
		after       []string
		offset      int64
		compactions int
		wentOn      bool
	}{
		{"nothing", nil, offset, 0, false},
		{"a compaction", []string{synthetic, boundary, prompt, blob}, offset, 1, false},
		{"two", []string{boundary, boundary}, offset, 2, false},
		{"a reply", []string{prompt, reply}, offset, 0, true},
		{"a compaction, then a reply, then another", []string{boundary, reply, boundary}, offset, 1, true},
		{"from inside the last reply", nil, offset - 10, 0, false},
		{"from the start", nil, 0, 0, true},
		{"a log shorter than it was", nil, offset + 1, 0, true},
	} {
		if err := os.WriteFile(path, []byte(strings.Join(append(append([]string{}, before...), c.after...), "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if compactions, wentOn := Since(path, c.offset); compactions != c.compactions || wentOn != c.wentOn {
			t.Errorf("%s: %d compactions, went on %v", c.name, compactions, wentOn)
		}
	}
	if compactions, wentOn := Since(filepath.Join(t.TempDir(), "none.jsonl"), 0); compactions != 0 || wentOn {
		t.Error("an agent's log that isn't there yet says that it went on")
	}
}
