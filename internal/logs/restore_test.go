package logs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/ordered"
	"github.com/elijahmontenegro/pipefall/internal/parts"
)

// restoreDoc is a rendering as a restore cuts it into parts: it names the
// session it renders, as any rendering does.
const restoreDoc = "# Context for continuing this work\n\nmade up\n\n# Session: count fruit\n- session: `sess-1`\n\n" +
	"\U0000276F count the apples\n\U000025CF Seven apples.\n\n[Claude Resuming...]\n"

// sessionStart is a SessionStart hook's added context, as Claude Code records
// it, holding texts.
func sessionStart(texts ...string) string {
	var items []string
	for _, s := range texts {
		items = append(items, quote(s))
	}
	return `{"type":"attachment","uuid":"h1","parentUuid":"s1","attachment":{"type":"hook_additional_context",` +
		`"hookName":"SessionStart","hookEvent":"SessionStart","content":[` + strings.Join(items, ",") + `]}}`
}

// restoreParts are a restore's parts of restoreDoc, cut in two.
func restoreParts() []string {
	cut := strings.Index(restoreDoc, "\U0000276F")
	return []string{parts.RestoreLabel(1, 2) + "\n" + restoreDoc[:cut], parts.RestoreLabel(2, 2) + "\n" + restoreDoc[cut:]}
}

func TestARestoreIsReadAsOneWithItsParts(t *testing.T) {
	p := restoreParts()
	lines := strings.Count(restoreDoc, "\n")
	for _, c := range []struct {
		name string
		line string
		want Restore
		ok   bool
	}{
		{"its parts", sessionStart(p...), Restore{Hook: "SessionStart", Parts: 2, Total: 2, Lines: lines}, true},
		{"the newest part alone", sessionStart(p[1]), Restore{Hook: "SessionStart", Parts: 1, Total: 2, Lines: strings.Count(p[1], "\n") - 1}, true},
		{"beside another hook's context", sessionStart("another hook's words", p[0], p[1]), Restore{Hook: "SessionStart", Parts: 2, Total: 2, Lines: lines}, true},
		{"late", sessionStart(parts.RestoreLate + " Read it later."), Restore{Hook: "SessionStart", Late: true}, true},
		{"failed", sessionStart(parts.RestoreFailed + " The reason is in errors.log."), Restore{Hook: "SessionStart", Failed: true}, true},
		{"a handover", sessionStart(parts.Label(1, 1) + "\n" + restoreDoc), Restore{}, false},
		{"a quote of a label", sessionStart("it said " + p[0]), Restore{}, false},
		{"a user's paste of a part", `{"type":"user","message":{"role":"user","content":` + quote(p[0]) + `}}`, Restore{}, false},
	} {
		got, ok := RestoreOf(decode(t, c.line))
		if got != c.want || ok != c.ok {
			t.Errorf("%s: %+v %v", c.name, got, ok)
		}
	}
}

// TestARestoreIsNoInsertedTranscript: a restore stays an attachment, which no
// reader of messages counts; another hook's transcript beside it is still
// one.
func TestARestoreIsNoInsertedTranscript(t *testing.T) {
	d := decode(t, sessionStart(restoreParts()...))
	if _, ok := InsertedTranscript(d); ok {
		t.Error("a restore was read as an inserted transcript")
	}
	if n := Normalize(d); n.Get("type").Str() != "attachment" || n.Has("hookContext") {
		t.Errorf("a restore was normalised into %s", keys(n))
	}
	other := "# Context for continuing this work\n\nanother hook's\n- session: `sess-0`\n\n[Claude Resuming...]"
	mixed := decode(t, sessionStart(append(restoreParts(), other)...))
	if doc, ok := InsertedTranscript(mixed); !ok || doc != other {
		t.Errorf("another hook's transcript beside a restore: %v %q", ok, doc)
	}
}

// TestARestoreIsNoHandoverLink: the session a restore's rendering names is the
// session itself, never the one it was handed.
func TestARestoreIsNoHandoverLink(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	folder := filepath.Join(dir, "projects", "p")
	os.MkdirAll(folder, 0o755)
	os.WriteFile(filepath.Join(folder, "sess-1.jsonl"), []byte(`{"type":"user","message":{"role":"user","content":"hi"}}`+"\n"), 0o644)
	log := filepath.Join(folder, "sess-2.jsonl")
	os.WriteFile(log, []byte(sessionStart(restoreParts()...)+"\n"), 0o644)
	if found, ok := HandedFrom(log); ok {
		t.Errorf("a restore was followed as a handover to %s", found)
	}
	// The control: the same document a SubagentStart hook inserted is one.
	handed := strings.Replace(sessionStart(parts.Label(1, 1)+"\n"+restoreDoc), `"SessionStart"`, `"SubagentStart"`, 2)
	os.WriteFile(log, []byte(handed+"\n"), 0o644)
	if found, ok := HandedFrom(log); !ok || filepath.Base(found) != "sess-1.jsonl" {
		t.Errorf("a handover: %q %v", found, ok)
	}
}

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
