package sent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/logs"
)

// blob is a request record holding text.
func blob(text string) string {
	data, _ := json.Marshal(map[string]any{"type": "api-request-blob", "hash": "h", "message": map[string]any{
		"role": "user", "content": []any{map[string]any{"type": "text", "text": text}}}})
	return string(data)
}

// insertion is pipefall's, of these texts, recorded at a place in its log.
func insertion(at int, texts ...string) logs.Insertion {
	return logs.Insertion{Items: texts, All: texts, At: int64(at)}
}

func TestTheBlockIsFoundAfterItsHeading(t *testing.T) {
	log := filepath.Join(t.TempDir(), "s.jsonl")
	text := "An earlier note.\n\nSubagentStart hook additional context: first part\nsecond part\n\nThe next attachment."
	os.WriteFile(log, []byte(blob("unrelated")+"\n"+blob(text)+"\n"), 0o644)
	b, ok := Find(log, insertion(0, "first part", "second part"))
	if !ok || b.Heading != "SubagentStart hook additional context: " || !strings.HasPrefix(b.After, "first part\nsecond part") {
		t.Errorf("%v %+v", ok, b)
	}
	if _, ok := Find(log, insertion(0, "not there")); ok {
		t.Error("a text no record holds was found")
	}
	if _, ok := Find(log, insertion(0, "")); ok {
		t.Error("an empty text was found")
	}
	if _, ok := Find(log, logs.Insertion{}); ok {
		t.Error("an insertion of nothing was found")
	}
	if _, ok := Find(log, insertion(len(blob("unrelated")+"\n"+blob(text)), "first part")); ok {
		t.Error("a record before the insertion was read")
	}
	// What another hook printed first is in the block, and no part of the heading.
	in := insertion(0, "first part", "second part")
	in.Items = in.Items[1:]
	if b, ok := Find(log, in); !ok || b.Heading != "SubagentStart hook additional context: " ||
		!strings.HasPrefix(b.After, "first part\nsecond part") || !strings.HasPrefix(b.Own, "second part") {
		t.Errorf("%v %+v", ok, b)
	}
}

// TestAReminderTagIsWrittenAsClaudeCodeWritesIt: what Claude Code 2.1.355 did with
// each of these in a hook's text.
func TestAReminderTagIsWrittenAsClaudeCodeWritesIt(t *testing.T) {
	for _, s := range []string{"<system-reminder>", "</system-reminder>", `<system-reminder id="1">`, `</system-reminder id="1">`,
		"<system-reminder", "<system-reminder-x>", "<System-Reminder>", "</SYSTEM-REMINDER>", "< system-reminder>", "</ system-reminder>",
		"<\n  /\n\tsystem-reminder>", "<\x00\u007F\U0000FEFF\U000000A0\U00002028\U0000E000\U0000F8FFsystem-reminder>", "<system-reminder\U000000E9>"} {
		if got, n := Written("a " + s + " <b>"); got != "a &lt;"+s[1:]+" <b>" || n != 1 {
			t.Errorf("%q is written %q, %d changed", s, got, n)
		}
	}
	for _, s := range []string{"<system-reminders>", "<system-reminder_x>", "<system-reminder1>", "<//system-reminder>", "<system_reminder>",
		"&lt;system-reminder>", "system-reminder>", "<\U0000200Bsystem-reminder>", "<\U000F0000system-reminder>", "<\U0000017Fystem-reminder>", "a < b && c > d"} {
		if got, n := Written(s); got != s || n != 0 {
			t.Errorf("%q is written %q, %d changed", s, got, n)
		}
	}
	if got, n := Written("<<system-reminder></system-reminder>"); got != "<&lt;system-reminder>&lt;/system-reminder>" || n != 2 {
		t.Errorf("two are written %q, %d changed", got, n)
	}
}

// TestABlockWithAReminderTagIsFound: in its first text, so that the block is known by
// what Claude Code wrote, and the join between the texts with it.
func TestABlockWithAReminderTagIsFound(t *testing.T) {
	items := []string{"first, on <system-reminder> tags", "second, </system-reminder> closed", "third"}
	log := filepath.Join(t.TempDir(), "s.jsonl")
	model := "first, on &lt;system-reminder> tags | second, &lt;/system-reminder> closed | third\n\nnext"
	os.WriteFile(log, []byte(blob("a heading: "+model)+"\n"), 0o644)
	b, ok := Find(log, insertion(0, items...))
	if !ok || b.Heading != "a heading: " || b.After != model {
		t.Fatalf("%v %+v", ok, b)
	}
	if joiner, ok := Observed(b.After, items); !ok || joiner != " | " {
		t.Errorf("the join was read as %q, %v", joiner, ok)
	}
}

// TestTheBlockIsTheOneThatGoesOnAsItsFirstText: a request can hold other texts that
// open the same, as a person's paste of a transcript does, and the block's own first
// text may differ from what the hook printed, which is for Compare to say. The request
// after the next reply is another's.
func TestTheBlockIsTheOneThatGoesOnAsItsFirstText(t *testing.T) {
	const opens = "# Context for continuing this work\n\nThis is "
	log := filepath.Join(t.TempDir(), "s.jsonl")
	reply := `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"a reply"}]}}`
	records := []string{
		`{"type":"attachment","attachment":{"type":"hook_additional_context"}}`,
		blob("a paste: " + opens + "of another session"),
		blob("a heading: " + opens + "of this session, CHANGED here"),
		blob("a paste again: " + opens + "of a third"),
		reply,
		blob("a later heading: " + opens + "of this session, printed here"),
	}
	os.WriteFile(log, []byte(strings.Join(records, "\n")+"\n"), 0o644)
	first := opens + "of this session, printed here"
	b, ok := Find(log, insertion(0, first))
	if _, at, _ := Compare(b.Own, first); !ok || b.Heading != "a heading: " || at != len(opens+"of this session, ") {
		t.Errorf("%v, a difference at %d, %+v", ok, at, b)
	}
	if b, ok = Find(log, insertion(len(strings.Join(records[:5], "\n"))+1, first)); !ok || b.Heading != "a later heading: " {
		t.Errorf("read from the later insertion: %v %+v", ok, b)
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
		at, tags          int
	}{
		{"abc\n\nnext", "abc", true, -1, 0},
		{"abc", "abc", true, -1, 0},
		{"abd", "abc", false, 2, 0},
		{"ab", "abc", false, 2, 0},
		{"a &lt;system-reminder> b &lt;/system-reminder>\n\nnext", "a <system-reminder> b </system-reminder>", true, -1, 2},
		{"a &lt;system-reminder> c", "a <system-reminder> b", false, 23, 1}, // beside a tag, a difference is one
		{"a <system-reminder> b", "a <system-reminder> b", false, 2, 1},
		{"a &lt;b> c", "a <b> c", false, 2, 0}, // another tag is not written so
	} {
		if same, at, tags := Compare(c.after, c.transcript); same != c.same || at != c.at || tags != c.tags {
			t.Errorf("%q against %q: %v %d, %d tags", c.after, c.transcript, same, at, tags)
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
