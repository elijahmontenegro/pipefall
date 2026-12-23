package carry

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/proc"
	"github.com/elijahmontenegro/pipefall/internal/release"
)

// Two versions work on one machine while the newer is on trial, and the older can
// take over again. 0.5 kept its records of a restore in restore/, and of a start
// under names of its own; what it left is never taken for this version's, and
// nothing this version leaves is under a name that 0.5 reads.

// put writes a file in the project's place, as another version left it.
func put(t *testing.T, p *fixture.Project, name string, v any) {
	t.Helper()
	content, ok := v.(string)
	if !ok {
		content = string(must(json.MarshalIndent(v, "", "  "))) + "\n"
	}
	path := filepath.Join(p.Place(), filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestARestoreUnderWayAsTheVersionSwitches: 0.5 was given notice of a compaction
// and rendered, or renders still; its parts are this version's. They find no event
// of theirs, render, and go in whole, and 0.5's files are left alone.
func TestARestoreUnderWayAsTheVersionSwitches(t *testing.T) {
	for _, still := range []bool{false, true} {
		t.Run(fmt.Sprintf("0.5 renders still: %v", still), func(t *testing.T) {
			p := fixture.New(t, 500)
			log := sessionLog(t, p, "cli")
			const id = "20261221T230000Z-0a0b0c0d"
			older := filepath.Join(p.Place(), "restore", sessionID, "a_0a1b2c3d_transcript_parts-40.md")
			owner := deadProcess(t)
			if still {
				owner = proc.Self()
			}
			put(t, p, "restore/"+sessionID+".event.json", map[string]any{"id": id, "session": sessionID, "trigger": "manual", "log": log,
				"size": must(os.Stat(log)).Size(), "owner": owner.String(), "created": time.Now().UTC()})
			if !still {
				put(t, p, "restore/"+sessionID+"/"+filepath.Base(older), "# What 0.5 rendered\n")
				put(t, p, "restore/"+sessionID+"-"+id+".rendered.json", map[string]any{"document": older, "whole": older, "restoresStoodIn": 0, "seconds": 1})
			}
			before := files(t, filepath.Join(p.Place(), "restore"))
			texts := restored(t, compact(t, p, log, 8))
			document := document(t, p)
			if got := keys(texts); !slices.Equal(got, upTo(len(parts.Cut(document)))) || strings.Contains(document, "What 0.5 rendered") {
				t.Fatalf("parts %v went in; errors.log:\n%s", got, errorsLogged(p))
			}
			exactly(t, document, texts, keys(texts))
			if after := files(t, filepath.Join(p.Place(), "restore")); !slices.Equal(after, before) {
				t.Errorf("0.5's files were %q, and are %q", before, after)
			}
		})
	}
}

// TestAStartUnderWayAsTheVersionSwitches: 0.5's parts of one agent's start still
// wait, holding its files, as this version's parts of another's start, of the same
// work, go in whole.
func TestAStartUnderWayAsTheVersionSwitches(t *testing.T) {
	p := fixture.New(t, 500)
	p.Define("builder", "", "")
	log := p.Agent("old", "builder", true, nil, 0)
	stem := fmt.Sprintf("agent-old-0011223344556677-%d-parts8", time.Now().UnixNano())
	put(t, p, "before.lineage.json", map[string]any{"ended": []any{map[string]any{"path": log, "size": 1}}})
	put(t, p, stem+".md.lock", "") // rendering, as 0.5 locks
	put(t, p, "start-before.part1.pid", proc.Self().String()+"\n")
	put(t, p, "start-new.part1.pid", proc.Self().String()+"\n")
	texts := inserted(t, start(t, p, "new", "builder", 8))
	document := string(must(os.ReadFile(renderedOf(t, p, "new").Transcript)))
	if got := keys(texts); !slices.Equal(got, upTo(len(parts.Cut(document)))) {
		t.Fatalf("parts %v went in; errors.log:\n%s", got, errorsLogged(p))
	}
	exactly(t, document, texts, keys(texts))
	if left := leftBehind(t, p, "before.lineage.json", stem+".md.lock", "start-*.pid"); len(left) != 4 {
		t.Errorf("of 0.5's four files, these are left: %q", left)
	}
}

// TestNothingLeftIsUnderANameTheVersionBeforeReads: 0.5, taking over again, or
// watching, finds nothing of this version's it could take for its own. The notes of what
// went in don't lie where versions up to 0.7.0 look, which would judge them by their own
// rules. They name the version that left them, and have every field a later one reads.
func TestNothingLeftIsUnderANameTheVersionBeforeReads(t *testing.T) {
	p := fixture.New(t, 500)
	p.Set("PIPEFALL_TEST_WAIT", "2s")
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	log := sessionLog(t, p, "cli")
	launch(t, p, "handover", agentStart(p, "new", "builder"), 8, without(upTo(8), 2))
	prepare(t, p, log)
	launch(t, p, "restore", sessionStart(log, "compact"), 8, without(upTo(8), 2))
	p.Settle()
	// After the hash, 0.5 named a transcript by when its program was built. A hash can be
	// all digits too.
	theirs := regexp.MustCompile(`^restore/|\.lineage\.json|^start-|-[0-9a-f]{16}-\d+-parts\d+\.md`)
	for name, want := range map[string]bool{"agent-old-5780620802906414-1797961234567890123-parts8.md": true, "agent-old-5780620802906414-parts8.md": false} {
		if theirs.MatchString(name) != want {
			t.Errorf("%s taken for one of 0.5's: %v", name, !want)
		}
	}
	left := files(t, p.Place())
	for _, f := range left {
		if theirs.MatchString(f) {
			t.Errorf("0.5 would read %s", f)
		}
	}
	if len(left) < 10 {
		t.Errorf("only %q were left", left)
	}
	if read := must(filepath.Glob(filepath.Join(p.Data, "missing", "*"))); len(read) != 0 {
		t.Errorf("versions up to 0.7.0 would judge %q", read)
	}
	notes := must(filepath.Glob(filepath.Join(p.Data, "unchecked", "*.json")))
	kinds := map[string]string{"handover": "new", "restore": sessionID}
	if len(notes) != 2 {
		t.Fatalf("notes: %q", notes)
	}
	for _, path := range notes {
		var note map[string]any
		if err := json.Unmarshal(must(os.ReadFile(path)), &note); err != nil {
			t.Fatal(err)
		}
		kind, _ := note["kind"].(string)
		transcript, _ := note["transcript"].(string)
		if note["name"] != kinds[kind] || kinds[kind] == "" || !strings.HasPrefix(filepath.Base(path), kind+"-") || !fileExists(transcript) ||
			note["folder"] != p.Folder || note["joiner"] != "\n" || note["made"] == nil || note["log"] == nil || note["offset"] == nil || note["by"] != release.Version {
			t.Errorf("the note %s: %v", filepath.Base(path), note)
		}
	}
}
