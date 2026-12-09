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
