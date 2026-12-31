package claude_test

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/proc"
)

func TestMain(m *testing.M) {
	fixture.StandBy()
	os.Exit(m.Run())
}

// list is a made-up project whose list of running sessions a test writes.
func list(t *testing.T) *fixture.Project {
	p := fixture.New(t, 0)
	p.Setenv()
	return p
}

// pids are processes' ids.
func pids(list []claude.Process) []int {
	var ids []int
	for _, p := range list {
		ids = append(ids, p.PID)
	}
	return ids
}

// TestASessionsProcessesAreThoseThatRun: those that Claude Code lists it with that are
// running. One whose process was killed, its file left behind and its id maybe another
// process's now, isn't; nor is one with no file, or whose file says nothing to compare,
// or can't be read. A .key file is never read.
func TestASessionsProcessesAreThoseThatRun(t *testing.T) {
	p := list(t)
	self := proc.Self()
	if n := len(claude.Running("one")); n != 0 {
		t.Errorf("with no list, a session has %d processes", n)
	}
	p.Live("one")
	if got := pids(claude.Running("one")); !slices.Equal(got, []int{self.PID}) {
		t.Errorf("a session whose process runs has the processes %v", got)
	}
	for _, other := range []string{"two", ""} {
		if n := len(claude.Running(other)); n != 0 {
			t.Errorf("session %q, which isn't listed, has %d processes", other, n)
		}
	}
	// A field of a shape that isn't known hides nothing else.
	p.List("one", self, map[string]any{"status": map[string]any{"is": "idle"}, "name": 7})
	if got := claude.Running("one"); len(got) != 1 || got[0].Status != "" || got[0].Name != "" || got[0].Kind != claude.Interactive {
		t.Errorf("with fields of other shapes: %+v", got)
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "linux" { // elsewhere a start is told in words
		p.List("one", proc.Process{PID: self.PID, Start: self.Start + 1}, nil)
		if n := len(claude.Running("one")); n != 0 {
			t.Error("another process that was given the id is taken for the session's")
		}
	}
	p.List("one", self, map[string]any{"procStart": nil})
	if n := len(claude.Running("one")); n != 0 {
		t.Error("a process whose start isn't told runs the session")
	}
	os.Remove(p.Entry(self))
	p.List("one", proc.Process{PID: 1 << 30, Start: self.Start}, nil)
	os.WriteFile(filepath.Join(claude.SessionsList(), "7.json"), []byte(`{"sessionId":"one"`), 0o600)
	os.WriteFile(filepath.Join(claude.SessionsList(), "8.key"), []byte(`{"sessionId":"one","procStart":"1"}`), 0o600)
	if got := claude.Running("one"); len(got) != 0 {
		t.Errorf("a process that is gone, half a file and a secret make %+v", got)
	}
}

// TestWhatTheListSaysOfAProcess: with each comes what the list says of it, and the one
// that began first is the first.
func TestWhatTheListSaysOfAProcess(t *testing.T) {
	p := list(t)
	other, _ := fixture.Another(t)
	began, since := time.Now().Add(-3*time.Hour).Truncate(time.Millisecond), time.Now().Add(-time.Minute).Truncate(time.Millisecond)
	p.List("one", other, map[string]any{"startedAt": began.Add(time.Hour).UnixMilli(), "name": "Orchard", "status": "busy"})
	p.List("one", proc.Self(), map[string]any{"startedAt": began.UnixMilli(), "status": "idle", "statusUpdatedAt": since.UnixMilli()})
	got := claude.Running("one")
	if len(got) != 2 {
		t.Fatalf("the processes: %+v", got)
	}
	if a := got[0]; a.PID != proc.Self().PID || !a.Began.Equal(began) || a.Status != "idle" || !a.Since.Equal(since) || a.Name != "" || a.Kind != "interactive" {
		t.Errorf("the first: %+v", a)
	}
	if b := got[1]; b.PID != other.PID || !b.Began.Equal(began.Add(time.Hour)) || b.Status != "busy" || !b.Since.IsZero() || b.Name != "Orchard" {
		t.Errorf("the second: %+v", b)
	}
	if name := claude.SessionName("one"); name != "Orchard" {
		t.Errorf("the session is called %q", name)
	}
	if name := claude.SessionName("two"); name != "" {
		t.Errorf("a session that isn't running is called %q", name)
	}
}
