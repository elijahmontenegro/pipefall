package tell

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/made"
	"github.com/elijahmontenegro/pipefall/internal/own"
)

// marks are the marks there are in the state folder.
func (o orchard) marks() int {
	found, _ := filepath.Glob(filepath.Join(o.Place(), "*.twice"))
	return len(found)
}

// TestWhenOnlyOneCopyIsLeft: Claude heard that the session was running twice, with a
// message or only as a call was refused. The first message after one copy is left says
// that it is over, word for word, and none after that does. Where only the person was
// told, as they opened the session, there is nothing to take back.
func TestWhenOnlyOneCopyIsLeft(t *testing.T) {
	const want = "Only one copy of this session is left: this one. The warnings that it is running twice no longer hold, so go on as you would have without them. What any other copy did since they split isn't in this conversation, but its file changes and commits remain, so look at how things stand before you build on them. Agents that were at work in it stopped when it did."
	other, _ := fixture.Another(t)
	for what, c := range map[string]struct {
		event func(o orchard) map[string]any
		heard bool
	}{
		"a message":                {func(o orchard) map[string]any { return o.message() }, true},
		"a start refused":          {func(o orchard) map[string]any { return o.call("Agent", map[string]any{"prompt": "Look."}) }, true},
		"a message to one refused": {func(o orchard) map[string]any { return o.call("SendMessage", map[string]any{"to": "dig"}) }, true},
		"the person's line":        {func(o orchard) map[string]any { return o.opened() }, false},
	} {
		o := newOrchard(t)
		made.Agent(t, o.Folder, "s1", "dig", "builder", o.Real).Asked("Dig.").HandedBack("Dug.")
		o.copied(other, nil, nil)
		if person, claude, refused := o.said(c.event(o)); person+claude+refused == "" || (o.marks() == 1) != c.heard {
			t.Errorf("%s, running twice: %q, and %d marks", what, person+claude+refused, o.marks())
		}
		os.Remove(o.Entry(other))
		if !c.heard {
			o.silent(what+" alone", o.message(), o.opened())
			continue
		}
		// Only a message says it: not the session's opening, nor a call.
		o.silent(what+", at other events", o.opened(), o.call("Workflow", nil))
		if person, claude, refused := o.said(o.message()); claude != want || person+refused != "" {
			t.Errorf("after %s Claude is told\n%s\nnot\n%s\n(%q)", what, claude, want, person+refused)
		}
		o.silent("said once, after "+what, o.message(), o.message(), o.opened())
		if o.marks() != 0 {
			t.Errorf("after %s the mark is still there", what)
		}
		// It can happen again.
		o.copied(other, nil, nil)
		o.said(o.message())
		os.Remove(o.Entry(other))
		if _, claude, _ := o.said(o.message()); claude != want {
			t.Errorf("a second time, after %s: %q", what, claude)
		}
	}
}

// TestItIsOverOnlyWithOneCopy: not while two of three are left, nor where one was sent to
// the background, as the session runs in two places still, nor where it isn't listed at
// all. It is also over where the last copy closes as the message comes.
func TestItIsOverOnlyWithOneCopy(t *testing.T) {
	other, _ := fixture.Another(t)
	third, _ := fixture.Another(t)
	was := settle
	defer func() { settle = was }()
	o := newOrchard(t)
	told := func() string { _, claude, _ := o.said(o.message()); return claude }
	o.copied(other, nil, nil)
	o.List("s1", third, nil)
	told()
	os.Remove(o.Entry(third))
	if said := told(); said == oneLeft || said == "" {
		t.Errorf("with two of three left: %q", said)
	}
	o.List("s1", other, map[string]any{"kind": "bg"})
	o.silent("one in the background", o.message())
	os.Rename(filepath.Join(o.Claude, "sessions"), filepath.Join(o.Claude, "away"))
	o.silent("with no list", o.message())
	os.Rename(filepath.Join(o.Claude, "away"), filepath.Join(o.Claude, "sessions"))
	o.List("s1", other, nil)
	settle = func() { os.Remove(o.Entry(other)) }
	if said := told(); said != oneLeft {
		t.Errorf("as the last copy closes: %q", said)
	}
}

// TestThatItIsOverIsSaidByOne: of two registrations, one says it. Where pipefall was turned
// off meanwhile neither does, and it is said once it is on again: the warnings are still in
// the conversation.
func TestThatItIsOverIsSaidByOne(t *testing.T) {
	o := newOrchard(t)
	other, _ := fixture.Another(t)
	selfWas := own.Self
	defer func() { own.Self = selfWas }()
	by := func(program string, e map[string]any) string {
		own.Self = func() string { return filepath.Join(o.Base, program) }
		_, claude, _ := o.said(e)
		return claude
	}
	o.copied(other, nil, nil)
	by("persons", o.message())
	os.Remove(o.Entry(other))
	off := filepath.Join(o.Real, ".claude", "settings.local.json")
	os.WriteFile(off, []byte(`{"enabledPlugins":{"pipefall@pipefall":false}}`), 0o644)
	o.silent("turned off", o.message())
	os.Remove(off)
	e := o.message()
	if a, b := by("organisations", e), by("persons", e); a != oneLeft || b != "" {
		t.Errorf("the one says %q, and the other %q", a, b)
	}
}
