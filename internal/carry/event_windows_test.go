package carry

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/proc"
)

// TestAnEventHeldForAMomentIsStillTheEvent: Windows refuses to open a file
// another program holds without sharing, as a scanner may hold one just
// written. An event held so, past readJSON's tries, is one that can't be read
// yet: a part that took it for none would record a second one, and render it.
func TestAnEventHeldForAMomentIsStillTheEvent(t *testing.T) {
	p := fixture.New(t, 10)
	p.Setenv()
	log := sessionLog(t, p, "cli")
	r := placed(p, sessionID)
	r.Conversation, r.hook, r.parts, r.part = Conversation{Name: sessionID, Log: log, Folder: p.Folder}, "SessionStart", parts.Count, 2
	if err := os.MkdirAll(p.Place(), 0o755); err != nil {
		t.Fatal(err)
	}
	ev := must(r.create(parts.Count))
	ev.Owner = proc.Self().String()
	if err := r.put(ev); err != nil {
		t.Fatal(err)
	}
	if got, _, ours, err := r.latest(); !ours || err != nil || got.ID != ev.ID {
		t.Fatalf("the event as written: %+v, %v, %v", got, ours, err)
	}
	holdUnshared(t, r.recorded(), 600*time.Millisecond)
	if _, _, ours, err := r.latest(); ours || err == nil {
		t.Errorf("held unreadable, the event is ours %v, with no word of it: %v", ours, err)
	}
	if err := r.event(); err != nil || r.ev.ID != ev.ID {
		t.Errorf("once let go, the part is of %s, not %s: %v", r.ev.ID, ev.ID, err)
	}
	if found, _ := filepath.Glob(filepath.Join(p.Place(), "*.json")); len(found) != 1 {
		t.Errorf("a second event was recorded: %q", found)
	}
}
