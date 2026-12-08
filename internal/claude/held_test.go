package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// reply is a made-up reply whose usage says what it was given and wrote.
func reply(input, read, created, output int64, model string) map[string]any {
	return map[string]any{"type": "assistant", "message": map[string]any{"model": model, "content": []any{},
		"usage": map[string]any{"input_tokens": input, "cache_read_input_tokens": read,
			"cache_creation_input_tokens": created, "output_tokens": output}}}
}

// said is a made-up message of the person's.
func said(words string) map[string]any {
	return map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": words}}
}

// writeLog writes records as a log and gives its path and each record's end.
func writeLog(t *testing.T, records ...map[string]any) (string, []int64) {
	t.Helper()
	var b strings.Builder
	var ends []int64
	for _, r := range records {
		line, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(line)
		b.WriteByte('\n')
		ends = append(ends, int64(b.Len()))
	}
	path := filepath.Join(t.TempDir(), "agent-made-up.jsonl")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return path, ends
}

// TestHookTypeIsTheTypeTheStartsHookNames: an agent's type, read from its
// log's SubagentStart mark, for when its meta file can't be read.
func TestHookTypeIsTheTypeTheStartsHookNames(t *testing.T) {
	mark := map[string]any{"type": "attachment", "attachment": map[string]any{
		"type": "hook_success", "hookName": "SubagentStart:builder"}}
	log, _ := writeLog(t, said("a step"), mark, reply(1, 2, 3, 4, "test-model"))
	if got := HookType(log); got != "builder" {
		t.Errorf("HookType: %q", got)
	}
	none, _ := writeLog(t, said(`words that say "hookName":"SubagentStart:reviewer" in a message`))
	if got := HookType(none); got != "" {
		t.Errorf("HookType of a log with no start's hook: %q", got)
	}
	if got := HookType(filepath.Join(t.TempDir(), "none.jsonl")); got != "" {
		t.Errorf("HookType of no log: %q", got)
	}
}

func TestHeldIsWhatTheLastReplyWasGiven(t *testing.T) {
	log, ends := writeLog(t,
		reply(10, 2000, 300, 40, "test-model"),
		said(`a message that quotes a reply: {"type":"assistant","message":{"usage":{"input_tokens":999999}}}`),
		reply(5, 600000, 2000, 700, "test-model"),
		said("thank you"),
		reply(0, 0, 0, 0, "<synthetic>"),
	)
	size := ends[len(ends)-1]
	// Input, cache read and cache creation; not what it wrote, and not
	// Claude Code's own reply, which records nothing.
	if got := Held(log, size); got != 602005 {
		t.Errorf("Held: %d, want 602005", got)
	}
	// Only the first size bytes count: the log as it stood then.
	if got := Held(log, ends[1]); got != 2310 {
		t.Errorf("Held up to the second record: %d, want 2310", got)
	}
	// A size cut inside a record reads the whole ones before it.
	if got := Held(log, ends[2]-5); got != 2310 {
		t.Errorf("Held up to a record cut short: %d, want 2310", got)
	}
	if got := Held(log, size+1000); got != 602005 {
		t.Errorf("Held past the end: %d", got)
	}
}

func TestHeldIsNothingWhereNoReplySays(t *testing.T) {
	log, ends := writeLog(t, said("hello"), reply(0, 0, 0, 0, "<synthetic>"),
		said(`"usage":{"input_tokens":5} written by a person`))
	if got := Held(log, ends[len(ends)-1]); got != 0 {
		t.Errorf("Held: %d, want 0", got)
	}
	if got := Held(filepath.Join(t.TempDir(), "none.jsonl"), 100); got != 0 {
		t.Errorf("Held of no log: %d", got)
	}
}

// TestHeldReadsBackPastLongLines: the reply is found behind lines longer than
// the mebibyte it reads at a time, and behind many short ones.
func TestHeldReadsBackPastLongLines(t *testing.T) {
	records := []map[string]any{said("start"), reply(1, 70000, 9, 3, "test-model")}
	records = append(records, said(strings.Repeat("a long line of words ", 150000)))
	for range 40000 {
		records = append(records, said("short"))
	}
	records = append(records, said(strings.Repeat("another long line ", 200000)))
	log, ends := writeLog(t, records...)
	if ends[len(ends)-1] < 6<<20 {
		t.Fatalf("the log should be over 6 MiB: %d", ends[len(ends)-1])
	}
	if got := Held(log, ends[len(ends)-1]); got != 70010 {
		t.Errorf("Held: %d, want 70010", got)
	}
}
