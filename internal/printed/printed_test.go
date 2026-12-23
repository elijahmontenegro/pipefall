package printed

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWhatIsNotedIsFoundForItsNameAndEvent(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	for k, text := range []string{"one", "two"} {
		if err := Note("a1", Print{Kind: "handover", Event: "SubagentStart", Part: k + 1, Parts: 40}, text); err != nil {
			t.Fatal(err)
		}
	}
	var b Book
	if p, ok := b.Find([]string{"", "s1", "a1"}, "SubagentStart", "two", time.Time{}); !ok || p.Part != 2 || p.Kind != "handover" || p.Hash != Hash("two") {
		t.Errorf("found %+v, %v", p, ok)
	}
	for name, ask := range map[string]struct {
		names       []string
		event, text string
	}{
		"another name":  {[]string{"a2"}, "SubagentStart", "one"},
		"another event": {[]string{"a1"}, "SessionStart", "one"},
		"another text":  {[]string{"a1"}, "SubagentStart", "three"},
		"no name":       {nil, "SubagentStart", "one"},
	} {
		if p, ok := b.Find(ask.names, ask.event, ask.text, time.Time{}); ok {
			t.Errorf("%s: found %+v", name, p)
		}
	}
}

// TestTheNewestNoteOfATextIsFound: a text that went in twice is found as
// its newest note says.
func TestTheNewestNoteOfATextIsFound(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	Note("s1", Print{Kind: "restore", Event: "SessionStart", Part: 3, Parts: 40, At: time.Now().Add(-time.Hour)}, "same")
	Note("s1", Print{Kind: "restore", Event: "SessionStart", Part: 1, Parts: 40}, "same")
	var b Book
	if p, ok := b.Find([]string{"s1"}, "SessionStart", "same", time.Time{}); !ok || p.Part != 1 {
		t.Errorf("found %+v, %v", p, ok)
	}
}

// TestATextThatWentInTwiceIsFoundByWhen: a session restored twice was given the same text
// as part 3 and then as part 1. Each time it's the part it was then, seconds before the
// log says it went in.
func TestATextThatWentInTwiceIsFoundByWhen(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	first := time.Now().Add(-time.Hour)
	for part, at := range map[int]time.Time{3: first, 1: first.Add(20 * time.Minute)} {
		Note("s1", Print{Kind: "restore", Event: "SessionStart", Part: part, Parts: 40, At: at}, "same")
	}
	var b Book
	for part, in := range map[int]time.Time{3: first.Add(8 * time.Second), 1: first.Add(20*time.Minute + 8*time.Second)} {
		if p, ok := b.Find([]string{"s1"}, "SessionStart", "same", in); !ok || p.Part != part {
			t.Errorf("for the restore of part %d: found %+v, %v", part, p, ok)
		}
	}
}

// TestANameThatCouldReachOutsideIsNotUsed: only an id names a record's file.
func TestANameThatCouldReachOutsideIsNotUsed(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	for _, name := range []string{"", "../a1", `a\b`, "a/b", "a.b", "a b"} {
		if err := Note(name, Print{Kind: "handover", Event: "SubagentStart", Part: 1}, "x"); err != nil {
			t.Error(err)
		}
	}
	if entries, _ := os.ReadDir(Folder()); len(entries) != 0 {
		t.Errorf("written: %v", entries)
	}
	var b Book
	if _, ok := b.Find([]string{"../a1"}, "SubagentStart", "x", time.Time{}); ok {
		t.Error("found through a path")
	}
}

// TestARecordNotWrittenToForKeepGoes: the first part's note takes away the
// records not written to for Keep, and leaves the rest.
func TestARecordNotWrittenToForKeepGoes(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	Note("old", Print{Kind: "handover", Event: "SubagentStart", Part: 1}, "x")
	Note("recent", Print{Kind: "handover", Event: "SubagentStart", Part: 1}, "x")
	past := time.Now().Add(-Keep - time.Hour)
	os.Chtimes(filepath.Join(Folder(), "old.jsonl"), past, past)
	Note("new", Print{Kind: "handover", Event: "SubagentStart", Part: 2}, "y")
	if _, err := os.Stat(filepath.Join(Folder(), "old.jsonl")); err != nil {
		t.Error("a part after the first pruned")
	}
	Note("new", Print{Kind: "handover", Event: "SubagentStart", Part: 1}, "z")
	for name, want := range map[string]bool{"old.jsonl": false, "recent.jsonl": true, "new.jsonl": true} {
		if _, err := os.Stat(filepath.Join(Folder(), name)); (err == nil) != want {
			t.Errorf("%s there: %v", name, err == nil)
		}
	}
}
