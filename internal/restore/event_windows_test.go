package restore

import (
	"syscall"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/proc"
)

// TestAnEventHeldForAMomentIsARenderUnderWay: Windows refuses to open a file
// another program holds without sharing, as a scanner may hold one just
// written. An event held so, past readJSON's tries, is a render under way: a
// part that took it for none would start a second render, and wait for it.
func TestAnEventHeldForAMomentIsARenderUnderWay(t *testing.T) {
	r := &run{started: time.Now(), place: place{folder: t.TempDir(), session: "session-1"}}
	ev := Event{ID: "20260101T000000Z-00000000", Session: "session-1", Owner: proc.Self().String(), Created: time.Now().UTC()}
	if err := writeJSON(r.place.event(), ev); err != nil {
		t.Fatal(err)
	}
	if _, s := r.look(); s != waiting {
		t.Fatalf("the event as written: %v", s)
	}
	name, _ := syscall.UTF16PtrFromString(r.place.event())
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(600*time.Millisecond, func() { syscall.CloseHandle(h) })
	if _, s := r.look(); s != waiting {
		t.Errorf("held unreadable, the event reads as %v; a render under way was wanted", s)
	}
	time.Sleep(700 * time.Millisecond)
	if got, s := r.look(); s != waiting || got == nil || got.ID != ev.ID {
		t.Errorf("once let go: %v %+v", s, got)
	}
}
