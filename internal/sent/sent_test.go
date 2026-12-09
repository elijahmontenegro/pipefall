package sent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// blob is a request record holding text.
func blob(text string) string {
	data, _ := json.Marshal(map[string]any{"type": "api-request-blob", "hash": "h", "message": map[string]any{
		"role": "user", "content": []any{map[string]any{"type": "text", "text": text}}}})
	return string(data)
}

func TestTheBlockIsFoundAfterItsHeading(t *testing.T) {
	log := filepath.Join(t.TempDir(), "s.jsonl")
	text := "An earlier note.\n\nSubagentStart hook additional context: first part\nsecond part\n\nThe next attachment."
	os.WriteFile(log, []byte(blob("unrelated")+"\n"+blob(text)+"\n"), 0o644)
	b, ok := Find(log, 0, "first part")
	if !ok || b.Heading != "SubagentStart hook additional context: " || !strings.HasPrefix(b.After, "first part\nsecond part") {
		t.Errorf("%v %+v", ok, b)
	}
	if _, ok := Find(log, 0, "not there"); ok {
		t.Error("a text no record holds was found")
	}
	if _, ok := Find(log, int64(len(blob("unrelated")+"\n"+blob(text))), "first part"); ok {
		t.Error("a record before the offset was read")
	}
}

func TestTheJoinIsReadBetweenTheItems(t *testing.T) {
	items := []string{"one\n", "two", "three"}
	for _, joiner := range []string{"\n", "", "\n\n", " | "} {
		after := strings.Join(items, joiner) + "\n\nnext"
		if got, ok := Observed(after, items); !ok || got != joiner {
			t.Errorf("%q: %q %v", joiner, got, ok)
		}
	}
	if _, ok := Observed("one\ntwo--three", []string{"one", "two", "three"}); ok {
		t.Error("two joins were taken for one")
	}
	if _, ok := Observed("one", []string{"one"}); ok {
		t.Error("a join read from one item")
	}
}

func TestTheComparisonSaysWhereItDiffers(t *testing.T) {
	for _, c := range []struct {
		after, transcript string
		same              bool
		at                int
	}{
		{"abc\n\nnext", "abc", true, -1},
		{"abc", "abc", true, -1},
		{"abd", "abc", false, 2},
		{"ab", "abc", false, 2},
	} {
		if same, at := Compare(c.after, c.transcript); same != c.same || at != c.at {
			t.Errorf("%q against %q: %v %d", c.after, c.transcript, same, at)
		}
	}
}

func TestTheJoinIsLearnedAndKept(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	if Joiner() != "\n" {
		t.Fatalf("with nothing seen: %q", Joiner())
	}
	if changed, err := Learn("\n", "a.jsonl"); changed || err != nil {
		t.Errorf("the same join: %v %v", changed, err)
	}
	if changed, err := Learn("", "a.jsonl"); !changed || err != nil || Joiner() != "" {
		t.Errorf("no join: %v %v %q", changed, err, Joiner())
	}
	if changed, _ := Learn("", "b.jsonl"); changed {
		t.Error("the join kept was learned again")
	}
}
