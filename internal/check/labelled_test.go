package check

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/printed"
)

// notePrinted is what pipefall's parts note as they print pieces into the
// agent or session name.
func notePrinted(t *testing.T, name, kind, event string, pieces []string) {
	t.Helper()
	for k, piece := range pieces {
		if err := printed.Note(name, printed.Print{Kind: kind, Event: event, Part: k + 1, Parts: parts.Count}, piece); err != nil {
			t.Fatal(err)
		}
	}
}

// TestCheckSeesAHandoverUnderLabelledHooks: where Claude Code records each
// hook's command as "command hook N", check knows the handover by pipefall's
// record of what it printed, or, for one older than the record, by how it
// opens, and finds it whole.
func TestCheckSeesAHandoverUnderLabelledHooks(t *testing.T) {
	for _, noted := range []bool{true, false} {
		t.Run(fmt.Sprintf("noted %v", noted), func(t *testing.T) {
			p := fixture.New(t, 400)
			p.Set("PIPEFALL_TEST_STANDIN", "") // the renderer's own transcript, which opens with its preamble
			p.Setenv()
			p.Define("builder", "", "")
			old := p.Agent("old", "builder", true, nil, time.Hour,
				map[string]any{"type": "user", "uuid": "u1", "isSidechain": true, "timestamp": "2026-01-02T10:00:00Z",
					"message": map[string]any{"role": "user", "content": "Weigh the quinces."}},
				map[string]any{"type": "assistant", "uuid": "a1", "parentUuid": "u1", "isSidechain": true, "timestamp": "2026-01-02T10:01:00Z",
					"message": map[string]any{"role": "assistant", "model": "test-model",
						"content": []any{map[string]any{"type": "text", "text": "Eleven quinces, four kilos."}}}})
			pieces, rendering := handedOver(t, p, old)
			if noted {
				notePrinted(t, "new", logs.HandoverKind, "SubagentStart", pieces)
			}
			p.Agent("new", "builder", true, nil, 0, fixture.Labelled(handed(pieces), "new", "session-1")...)
			code, out, errs := run(t, "new", "--project", p.Project, "--wait", "0")
			if code != 0 {
				t.Fatalf("exit %d: %s", code, errs)
			}
			n := len(pieces)
			wants(t, out, fmt.Sprintf("parts in order: true, whole: true (%d of %d parts)\n", n, n),
				"joined parts equal a transcript: "+rendering+"\n")
		})
	}
}

// TestCheckRestoreSeesARestoreUnderLabelledHooks: the same for a restore, as
// a session on Claude Code 2.1.337 recorded one, with another hook's text
// before its parts.
func TestCheckRestoreSeesARestoreUnderLabelledHooks(t *testing.T) {
	for _, noted := range []bool{true, false} {
		t.Run(fmt.Sprintf("noted %v", noted), func(t *testing.T) {
			p := fixture.New(t, 400)
			p.Setenv()
			log := filepath.Join(p.Folder, session+".jsonl")
			fixture.WriteLog(t, log, talk()...)
			document := prepared(t, p, log)
			pieces := restored(t, document)
			if noted {
				notePrinted(t, session, logs.RestoreKind, "SessionStart", pieces)
			}
			n := len(pieces)
			out := checkRestoreOf(t, p, append(talk(), compacted(fixture.Labelled(restoredAs(pieces), "", session))...)...)
			wants(t, out, fmt.Sprintf("parts in order: true, whole: true (%d of %d parts); other hooks' texts in the same block: 1, 0 of them between its parts\n", n, n),
				"joined parts equal the restore's transcript: "+filepath.Base(document)+"\n")
		})
	}
}
