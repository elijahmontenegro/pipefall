package charge_test

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/made"
	"github.com/elijahmontenegro/pipefall/internal/proc"
)

func TestMain(m *testing.M) {
	fixture.StandBy()
	os.Exit(m.Run())
}

// orchard is a made-up project with a charge, its builder, whose agents a test
// writes the logs of.
type orchard struct {
	*fixture.Project
	t *testing.T
}

func newOrchard(t *testing.T) orchard {
	p := fixture.New(t, 0)
	p.Setenv()
	p.Define("builder", "", "")
	return orchard{p, t}
}

// builder starts the log of an agent of the charge, started by a session at a
// time and given a step.
func (o orchard) builder(session, id string, at time.Time) *made.Log {
	return made.Agent(o.t, o.Folder, session, id, "builder", o.Real).At(at).Asked("Build the step of " + id + ".")
}

// lineage is the charge's lineage now, or at a time.
func (o orchard) lineage(at time.Time) charge.Lineage {
	return charge.LineageOf(o.Folder, "builder", "", at)
}

// ids are agents' bare ids.
func ids(agents []charge.Agent) string {
	var list []string
	for _, a := range agents {
		list = append(list, strings.TrimPrefix(a.ID(), "agent-"))
	}
	return strings.Join(list, " ")
}

// clock is a time on the made-up day.
func clock(hour, minute int) time.Time { return time.Date(2026, 3, 1, hour, minute, 0, 0, time.UTC) }

// TestSixAgentsStartedTogetherAreAllInTheLineage: six agents of a charge started
// at once, by two sessions, each handed what the one before them did. All six
// are in the lineage, in the order they ended, whatever the files' own times
// say: a backup or a scanner moves those. The agent starting, an agent of
// another type and an agent that never replied are not.
func TestSixAgentsStartedTogetherAreAllInTheLineage(t *testing.T) {
	o := newOrchard(t)
	o.builder("s1", "zero", clock(9, 0)).HandedBack("Zero is built.")
	ends := []struct {
		id  string
		end time.Time
	}{{"cc", clock(10, 20)}, {"aa", clock(10, 21)}, {"ff", clock(10, 35)}, {"bb", clock(11, 0)}, {"ee", clock(11, 10)}, {"dd", clock(11, 30)}}
	want := []string{"zero"}
	for i, a := range ends {
		o.builder([]string{"s1", "s2"}[i%2], a.id, clock(10, 0)).Said("Reading.").At(a.end).HandedBack(a.id + " is built.")
		want = append(want, a.id)
	}
	made.Agent(t, o.Folder, "s1", "look", "Explore", o.Real).Asked("Look.").At(clock(10, 50)).HandedBack("Seen.")
	o.builder("s1", "mute", clock(10, 40))
	o.builder("s1", "refused", clock(10, 45)).Failed("Usage limit reached.")
	later := time.Now().Add(time.Hour)
	os.Chtimes(filepath.Join(o.Folder, "s2", "subagents", "agent-aa.jsonl"), later, later)
	l := o.lineage(time.Time{})
	if got := ids(l.Ended); got != strings.Join(want, " ") || len(l.Running) != 0 {
		t.Fatalf("the lineage: %q, running %q, want %q", got, ids(l.Running), want)
	}
	for _, a := range l.Ended {
		info, err := os.Stat(a.Path)
		if err != nil || a.Size != info.Size() {
			t.Errorf("%s is taken as far as %d of its log: %v", a.ID(), a.Size, err)
		}
	}
	if l.Ended[2].Session() != "s2" || !l.Ended[1].Ended.Equal(clock(10, 20).Add(3*time.Second)) {
		t.Errorf("%s of session %s, ended %s", l.Ended[2].ID(), l.Ended[2].Session(), l.Ended[1].Ended)
	}
	if got := ids(charge.LineageOf(o.Folder, "builder", "dd", time.Time{}).Ended); got != strings.Join(want[:6], " ") {
		t.Errorf("without the agent starting: %q", got)
	}
	if l := charge.LineageOf(o.Folder, "nobody", "", time.Time{}); len(l.Ended)+len(l.Running) != 0 {
		t.Errorf("a type with no agents: %+v", l)
	}
	if l := charge.LineageOf(filepath.Join(o.Folder, "none"), "builder", "", time.Time{}); len(l.Ended) != 0 {
		t.Errorf("a project with no sessions: %+v", l)
	}
}

// TestAnAgentThatOutlivesALaterOneComesAfterIt: agents go by when they ended,
// so the lineage ends with the newest work, and neither of two side by side is
// lost. As it stood between their ends, the one still at work is left out.
func TestAnAgentThatOutlivesALaterOneComesAfterIt(t *testing.T) {
	o := newOrchard(t)
	o.builder("s1", "zero", clock(9, 0)).HandedBack("Zero is built.")
	long := o.builder("s1", "long", clock(10, 0)).Said("A long step.").At(clock(11, 20)).Ran("make long", "ok")
	o.builder("s1", "short", clock(10, 30)).At(clock(11, 0)).HandedBack("Short is built.")
	long.At(clock(13, 0)).HandedBack("Long is built.")
	if got := ids(o.lineage(time.Time{}).Ended); got != "zero short long" {
		t.Errorf("the lineage: %q", got)
	}
	between := o.lineage(clock(11, 30))
	if ids(between.Ended) != "zero short" || ids(between.Running) != "long" {
		t.Errorf("at half past eleven: %q, running %q", ids(between.Ended), ids(between.Running))
	}
}

// TestAnAgentOnItsFirstTaskIsLeftOutUntilItEnds: what an agent at work, its session
// live, has not reported on is in no lineage; once it ends, all of its work is.
func TestAnAgentOnItsFirstTaskIsLeftOutUntilItEnds(t *testing.T) {
	o := newOrchard(t)
	o.Live("s1")
	main := made.Session(t, o.Folder, "s1", o.Real).At(clock(9, 0)).Asked("Build the orchard.")
	o.builder("s1", "before", clock(9, 0)).HandedBack("Before is built.")
	main.At(clock(10, 0)).Launched("at-work")
	log := o.builder("s1", "at-work", clock(10, 0)).Said("Starting.").Ran("make", "ok")
	l := o.lineage(time.Time{})
	if ids(l.Ended) != "before" || ids(l.Running) != "at-work" {
		t.Fatalf("while it runs: %q, running %q", ids(l.Ended), ids(l.Running))
	}
	log.At(clock(12, 0)).HandedBack("At work no more.")
	l = o.lineage(time.Time{})
	info, _ := os.Stat(log.Path)
	if ids(l.Ended) != "before at-work" || len(l.Running) != 0 || l.Ended[1].Size != info.Size() {
		t.Errorf("once it ended: %q, running %q", ids(l.Ended), ids(l.Running))
	}
}

// TestAnAgentToldNothingYetIsNotAtWork: one that another start finds before Claude Code has
// written its task into its log is in no lineage: there is nothing to say of it.
func TestAnAgentToldNothingYetIsNotAtWork(t *testing.T) {
	o := newOrchard(t)
	o.Live("s1")
	log := made.Agent(t, o.Folder, "s1", "new", "builder", o.Real).At(clock(10, 0)).Inserted("SubagentStart", "handover", "# Context for continuing this work")
	if l := o.lineage(time.Time{}); l.Any() {
		t.Errorf("before it is told anything: %+v", l)
	}
	log.Asked("Build it.")
	if l := o.lineage(time.Time{}); ids(l.Running) != "new" || len(l.Ended) != 0 {
		t.Errorf("once it is: %+v", l)
	}
}

// TestEachWayWorkEndsIsAnEnd: a report handed back, an answer given, a turn
// ended, an API failure and an interruption each end an agent's work, though its
// session lives and records nothing; words and calls in the middle of a turn, a
// compaction there, and another prompt, do not.
func TestEachWayWorkEndsIsAnEnd(t *testing.T) {
	for name, c := range map[string]struct {
		write func(*made.Log)
		ended bool
	}{
		"handed back":           {func(l *made.Log) { l.Said("Done.").HandedBack("Built.") }, true},
		"turn ended":            {func(l *made.Log) { l.Said("Nearly.").Finished("Built.") }, true},
		"answered a workflow":   {func(l *made.Log) { l.Said("Done.").Answered(map[string]any{"built": true}) }, true},
		"context full":          {func(l *made.Log) { l.Said("Reading.").Failed("Prompt is too long") }, true},
		"interrupted":           {func(l *made.Log) { l.Said("Reading.").Interrupted() }, true},
		"interrupted in a call": {func(l *made.Log) { l.Ran("make", "[Request interrupted by user for tool use]").Interrupted() }, true},
		"words":                 {func(l *made.Log) { l.Said("Reading.") }, false},
		"a call":                {func(l *made.Log) { l.Ran("make", "ok") }, false},
		"messaged again":        {func(l *made.Log) { l.HandedBack("Built.").Asked("And the gate?") }, false},
		"at work again":         {func(l *made.Log) { l.Finished("Built.").Asked("And the gate?").Said("The gate.") }, false},
		"a companion after":     {func(l *made.Log) { l.HandedBack("Built.").Beside("An image, 100 x 100.") }, true},
		"a companion at work":   {func(l *made.Log) { l.Ran("make", "ok").Beside("An image, 100 x 100.") }, false},
		"ended again":           {func(l *made.Log) { l.Finished("Built.").Asked("And the gate?").Finished("The gate too.") }, true},
		"compacted at work":     {func(l *made.Log) { l.Said("Reading.").Compacted("1. Read half.") }, false},
		"compacted, then ended": {func(l *made.Log) { l.Said("Reading.").Compacted("1. Read half.").HandedBack("Built.") }, true},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOrchard(t)
			o.Live("s1")
			c.write(o.builder("s1", "one", clock(10, 0)))
			l := o.lineage(time.Time{})
			if ended := len(l.Running) == 0; ended != c.ended || ended && ids(l.Ended) != "one" || !ended && ids(l.Running) != "one" {
				t.Errorf("ended %q, running %q", ids(l.Ended), ids(l.Running))
			}
		})
	}
}

// TestWorkCutOffByARestartIsNotLost: an agent whose log shows no end has ended
// all the same when its session is gone, or when its session, opened again,
// has recorded its end since; only an end recorded before the agent went on
// again is no end of what it is doing now.
func TestWorkCutOffByARestartIsNotLost(t *testing.T) {
	o := newOrchard(t)
	main := made.Session(t, o.Folder, "s1", o.Real).At(clock(9, 0)).Asked("Build the orchard.").Launched("cut")
	cut := o.builder("s1", "cut", clock(10, 0)).Said("Half way.")
	if l := o.lineage(time.Time{}); ids(l.Ended) != "cut" {
		t.Errorf("its session gone: %q, running %q", ids(l.Ended), ids(l.Running))
	}
	// The same session open again: it is at work, as far as anyone can tell,
	// until the session says it was stopped.
	o.Live("s1")
	if l := o.lineage(time.Time{}); ids(l.Running) != "cut" {
		t.Errorf("its session live, with no end recorded: ended %q", ids(l.Ended))
	}
	main.At(clock(11, 0)).Notified("another", "completed").Notified("cut", "stopped")
	if l := o.lineage(time.Time{}); ids(l.Ended) != "cut" {
		t.Errorf("its end recorded by its session: running %q", ids(l.Running))
	}
	cut.At(clock(12, 0)).Asked("Go on.").Said("Going on.")
	if l := o.lineage(time.Time{}); ids(l.Running) != "cut" {
		t.Errorf("messaged again after that end: ended %q", ids(l.Ended))
	}
	// An agent its session waited for ends with the call that started it.
	main.At(clock(13, 0)).Returned("cut")
	if l := o.lineage(time.Time{}); ids(l.Ended) != "cut" {
		t.Errorf("its call returned: running %q", ids(l.Running))
	}
}

// TestAnAgentMessagedAgainIsRunningThenEndsLater: an agent that ended and was
// messaged again is in the lineage as far as its report, where that stood among the
// others' ends, and named as at work; at its later end it goes in whole, after those
// that ended meanwhile. As it stood before the message, it had ended, with what it had
// written by then.
func TestAnAgentMessagedAgainIsRunningThenEndsLater(t *testing.T) {
	o := newOrchard(t)
	o.Live("s1")
	main := made.Session(t, o.Folder, "s1", o.Real).At(clock(9, 0)).Asked("Build the orchard.").Launched("first")
	first := o.builder("s1", "first", clock(9, 1)).At(clock(9, 30)).HandedBack("First is built.")
	written, _ := os.Stat(first.Path)
	main.At(clock(9, 31)).Notified("first", "completed")
	o.builder("s1", "second", clock(10, 0)).At(clock(10, 30)).HandedBack("Second is built.")
	first.At(clock(11, 0)).Asked("One more thing.").Said("On it.")
	if l := o.lineage(time.Time{}); ids(l.Ended) != "first second" || l.Ended[0].Size != written.Size() || !l.Ended[0].Ended.Equal(clock(9, 30)) || ids(l.Running) != "first" {
		t.Errorf("messaged again: %q, the first as far as %d of %d, running %q", ids(l.Ended), l.Ended[0].Size, written.Size(), ids(l.Running))
	}
	first.At(clock(12, 0)).HandedBack("That too.")
	if l := o.lineage(time.Time{}); ids(l.Ended) != "second first" || len(l.Running) != 0 {
		t.Errorf("ended again: %q, running %q", ids(l.Ended), ids(l.Running))
	}
	l := o.lineage(clock(10, 45))
	if ids(l.Ended) != "first second" || l.Ended[0].Size != written.Size() {
		t.Errorf("as it stood before the message: %q, the first as far as %d, not %d", ids(l.Ended), l.Ended[0].Size, written.Size())
	}
}

// TestAnAgentAtWorkIsTakenAsFarAsItsLastReport: what it has reported on is finished work,
// from its first task to the last it reported on, whole, and goes in at the time of that
// report. The task it is on since doesn't, from what it was told on: nor one that a limit
// or the person stopped, and that went on, which has no report yet.
func TestAnAgentAtWorkIsTakenAsFarAsItsLastReport(t *testing.T) {
	for name, c := range map[string]struct {
		done func(*made.Log) // what it had finished, or nil
		on   func(*made.Log) // what it did since
	}{
		"on its first":  {nil, func(l *made.Log) { l.Said("Digging.") }},
		"on its second": {func(l *made.Log) { l.Said("Digging.").HandedBack("Dug.") }, func(l *made.Log) { l.Asked("Now plant.").Said("Planting.") }},
		"on its third":  {func(l *made.Log) { l.HandedBack("Dug.").Asked("Now plant.").Ran("plant", "ok").Finished("Planted.") }, func(l *made.Log) { l.Asked("Now water.").Ran("water", "ok") }},
		"just told":     {func(l *made.Log) { l.HandedBack("Dug.") }, func(l *made.Log) { l.Asked("Now plant.") }},
		"stopped by a limit": {func(l *made.Log) { l.HandedBack("Dug.") }, func(l *made.Log) {
			l.Asked("Now plant.").Said("Planting.").Failed("You've hit your limit").Asked("Go on.").Said("On.")
		}},
		"interrupted":         {func(l *made.Log) { l.HandedBack("Dug.") }, func(l *made.Log) { l.Asked("Now plant.").Said("Planting.").Interrupted().Asked("Go on.").Said("On.") }},
		"the first, stopped":  {nil, func(l *made.Log) { l.Said("Digging.").Failed("You've hit your limit").Asked("Go on.").Said("On.") }},
		"compacted meanwhile": {func(l *made.Log) { l.HandedBack("Dug.") }, func(l *made.Log) { l.Asked("Now plant.").Said("Planting.").Compacted("1. Half planted.").Said("On.") }},
		"a report in the middle of a message": {func(l *made.Log) {
			block := func(kind string, fields map[string]any) map[string]any {
				fields["type"] = kind
				return map[string]any{"message": map[string]any{"id": "msg_split", "role": "assistant", "model": "made-model", "content": []any{fields}, "stop_reason": "tool_use"}}
			}
			l.Add("assistant", block("text", map[string]any{"text": "Done."})).
				Add("assistant", block("tool_use", map[string]any{"id": "toolu_split", "name": "SubagentHandback", "input": map[string]any{"message": "Dug."}})).
				Add("assistant", block("text", map[string]any{"text": "And tidied."}))
		}, func(l *made.Log) { l.Asked("Now plant.").Said("Planting.") }},
		"woken, not told": {func(l *made.Log) { l.HandedBack("Dug.") }, func(l *made.Log) { l.Said("The watch has ended: all is well.") }},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOrchard(t)
			o.Live("s1")
			log := o.builder("s1", "one", clock(10, 0))
			size := int64(0)
			if c.done != nil {
				c.done(log.At(clock(11, 0)))
				info, err := os.Stat(log.Path)
				if err != nil {
					t.Fatal(err)
				}
				size = info.Size()
			}
			c.on(log.At(clock(12, 0)))
			all, _ := os.Stat(log.Path)
			l := o.lineage(time.Time{})
			if ids(l.Running) != "one" || l.Running[0].Size != all.Size() {
				t.Fatalf("it is not at work, or not as far as it wrote: %+v", l.Running)
			}
			switch {
			case c.done == nil && len(l.Ended) > 0:
				t.Errorf("it has reported on nothing, and %d of its %d bytes go in", l.Ended[0].Size, all.Size())
			case c.done != nil && (len(l.Ended) != 1 || l.Ended[0].Size != size || l.Ended[0].Ended.Before(clock(11, 0)) || !l.Ended[0].Ended.Before(clock(12, 0)) || !l.Ended[0].Began.Equal(clock(10, 0))):
				t.Errorf("not the %d bytes it had reported on: %+v", size, l.Ended)
			}
		})
	}
}

// TestNothingOutlivesItsSessionsProcess: an agent cut off with its session is not at work
// once that is open again, in another process, though the session never says so. One that
// was sent a message there is.
func TestNothingOutlivesItsSessionsProcess(t *testing.T) {
	o := newOrchard(t)
	made.Session(t, o.Folder, "s1", o.Real).At(clock(9, 0)).Asked("Build the orchard.").Launched("cut")
	cut := o.builder("s1", "cut", clock(10, 0)).Said("Half way.")
	o.LiveFrom("s1", clock(9, 0))
	if l := o.lineage(time.Time{}); ids(l.Running) != "cut" {
		t.Errorf("in the process it began in: ended %q", ids(l.Ended))
	}
	o.LiveFrom("s1", clock(11, 0))
	if l := o.lineage(time.Time{}); ids(l.Ended) != "cut" || len(l.Running) != 0 {
		t.Errorf("its session opened again: running %q", ids(l.Running))
	}
	cut.At(clock(12, 0)).Messaged("Go on.").Said("Going on.").Compacted("1. Half way.").Ran("make", "ok")
	if l := o.lineage(time.Time{}); ids(l.Running) != "cut" {
		t.Errorf("sent a message there: ended %q", ids(l.Ended))
	}
}

// TestAnAgentEndsWithTheCopyItWorkedIn: a session is open twice, and an agent works on in
// the first copy after the second was opened. While both run it is at work. Once the first
// is stopped by its process ID nothing records its end, and it is over all the same, though
// the second runs on: what it has not reported on is handed on. What Claude Code tells it
// by itself comes from the process it is in, and is no message from the other.
func TestAnAgentEndsWithTheCopyItWorkedIn(t *testing.T) {
	first, stop := fixture.Another(t)
	since := func(at time.Time) map[string]any { return map[string]any{"startedAt": at.UnixMilli()} }
	open := func() (orchard, *made.Log) {
		o := newOrchard(t)
		o.List("s1", first, since(clock(0, 0)))
		o.LiveFrom("s1", clock(13, 0))
		made.Session(t, o.Folder, "s1", o.Real).At(clock(9, 0)).Asked("Build the orchard.").Launched("dig")
		dig := o.builder("s1", "dig", clock(12, 30)).Ran("dig 1", "ok").At(clock(13, 20)).Ran("dig 2", "ok").
			Add("user", map[string]any{"isMeta": true, "origin": map[string]any{"kind": "task-notification"},
				"message": map[string]any{"role": "user", "content": "The pump you started has stopped."}}).
			Add("user", map[string]any{"isMeta": true, "message": map[string]any{"role": "user", "content": "<system-reminder>\nReport when done.\n</system-reminder>"}}).
			Said("Half way.")
		return o, dig
	}
	o, _ := open()
	if l := o.lineage(time.Time{}); ids(l.Running) != "dig" {
		t.Errorf("while both copies run: ended %q", ids(l.Ended))
	}
	// As it opened, the second found no end of the agent in the log, and took it for
	// stopped. The first is where that would be known, and says otherwise.
	opened := made.Session(t, o.Folder, "s1", o.Real).At(clock(13, 30)).Asked("Build the orchard.").Launched("dig").Notified("dig", "stopped")
	if l := o.lineage(time.Time{}); ids(l.Running) != "dig" {
		t.Errorf("with the second copy's guess in the log: ended %q", ids(l.Ended))
	}
	for _, status := range []string{"killed", "completed", "failed"} {
		opened.Notified("dig", status)
		if l := o.lineage(time.Time{}); ids(l.Ended) != "dig" {
			t.Errorf("recorded as %s: running %q", status, ids(l.Running))
		}
		made.Session(t, o.Folder, "s1", o.Real).At(clock(9, 0)).Asked("Build the orchard.").Launched("dig")
	}
	// The second copy, told that the agent hadn't finished, sent it a message too: it ran
	// there as well, and reported, while the first run of it went on.
	both, dig := open()
	last := dig.Parent()
	dig.At(clock(13, 25)).Messaged("Go on.").Said("Going on.").HandedBack("Dug, as far as I can see.")
	dig.At(clock(13, 27)).After(last).Ran("dig 3", "ok").Said("Two thirds.")
	if l := both.lineage(time.Time{}); ids(l.Running) != "dig" {
		t.Errorf("while it runs in both: ended %q", ids(l.Ended))
	}
	stop()
	for what, o := range map[string]orchard{"in the first": o, "in both": both} {
		o.Setenv()
		if l := o.lineage(time.Time{}); ids(l.Ended) != "dig" || len(l.Running) != 0 {
			t.Errorf("with the first copy stopped, an agent that ran %s: ended %q, running %q", what, ids(l.Ended), ids(l.Running))
		}
	}
	// The second goes on with it: it is at work there.
	dig.At(clock(14, 0)).Messaged("Go on from there.").Said("On.")
	if l := both.lineage(time.Time{}); ids(l.Running) != "dig" {
		t.Errorf("sent on by the second copy: ended %q", ids(l.Ended))
	}
}

// TestABackgroundSessionsAgentsGoAlongWithIt: the process of a background session can be
// stopped and started again, and its agents are carried over to the next, with nothing
// asked of them there. Which kinds do that isn't known of a kind that isn't known, so one
// that runs is enough.
func TestABackgroundSessionsAgentsGoAlongWithIt(t *testing.T) {
	for kind, running := range map[any]bool{"interactive": false, "bg": true, "daemon-worker": true, "made-up": true, nil: true} {
		o := newOrchard(t)
		o.builder("s1", "dig", clock(10, 0)).Said("Half way.")
		o.List("s1", proc.Self(), map[string]any{"startedAt": clock(11, 0).UnixMilli(), "kind": kind})
		if l := o.lineage(time.Time{}); (ids(l.Running) == "dig") != running {
			t.Errorf("in a session of the kind %v: ended %q, running %q", kind, ids(l.Ended), ids(l.Running))
		}
		// One that didn't come along is known by what the next process says of it.
		made.Session(t, o.Folder, "s1", o.Real).At(clock(11, 0)).Asked("Go on.").Notified("dig", "stopped")
		if l := o.lineage(time.Time{}); ids(l.Ended) != "dig" {
			t.Errorf("in a session of the kind %v, taken for stopped: running %q", kind, ids(l.Running))
		}
	}
}

// TestTheLineageAsItStoodAtATime: what each agent had written by then, and
// nothing of those that started later. One cut off by then and messaged again
// only later had ended; one that went on in the same run had not, though the next
// thing its log holds is the summary of a compaction, which no one said to it.
func TestTheLineageAsItStoodAtATime(t *testing.T) {
	o := newOrchard(t)
	o.builder("s1", "early", clock(9, 0)).HandedBack("Early is built.")
	o.builder("s1", "cut", clock(9, 30)).Said("Half way.").At(clock(14, 0)).Asked("Go on.").HandedBack("Built.")
	o.builder("s1", "busy", clock(9, 40)).Said("Half way.").At(clock(14, 0)).Beside("An image, 100 x 100.").Said("Going on.").HandedBack("Built.")
	o.builder("s1", "stopped", clock(9, 50)).Said("Half way.").At(clock(14, 0)).Interrupted()
	o.builder("s1", "squeezed", clock(9, 55)).Said("Half way.").At(clock(14, 0)).Compacted("1. Half way.").Said("Going on.").HandedBack("Built.")
	o.builder("s1", "late", clock(13, 0)).HandedBack("Late is built.")
	l := o.lineage(clock(12, 0))
	if ids(l.Ended) != "early cut" || ids(l.Running) != "busy stopped squeezed" {
		t.Errorf("at noon: %q, running %q", ids(l.Ended), ids(l.Running))
	}
	if l := o.lineage(clock(8, 0)); len(l.Ended)+len(l.Running) != 0 {
		t.Errorf("before any started: %+v", l)
	}
}

// TestTheNewestWorkIsAllThatEndedSinceTheLastFinishedStart: agents one after
// another leave one agent's work as the newest, the one before. However many
// ran side by side, all of theirs is, for each agent that starts after them,
// until one of those has ended itself.
func TestTheNewestWorkIsAllThatEndedSinceTheLastFinishedStart(t *testing.T) {
	o := newOrchard(t)
	newest := func(starting string, at time.Time, want string) {
		t.Helper()
		l := charge.LineageOf(o.Folder, "builder", starting, at)
		if got := ids(l.Ended[len(l.Ended)-l.Newest():]); got != want {
			t.Errorf("at %s: the newest work is %q, want %q, of %q", at.Format("15:04"), got, want, ids(l.Ended))
		}
	}
	o.builder("s1", "one", clock(9, 0)).HandedBack("One is built.")
	newest("two", clock(9, 30), "one")
	o.builder("s1", "two", clock(9, 30)).HandedBack("Two is built.")
	newest("cc", clock(10, 0), "two")
	for i, id := range []string{"cc", "aa", "ff", "bb"} {
		o.builder("s1", id, clock(10, 0)).Said("Reading.").At(clock(10, 20+i)).HandedBack(id + " is built.")
	}
	newest("next", clock(12, 0), "cc aa ff bb")
	// Two start after them at the same moment: neither has anything to hand on
	// while it runs, so both are given what the four did.
	next := o.builder("s1", "next", clock(12, 0)).At(clock(12, 5)).Said("On it.")
	beside := o.builder("s1", "beside", clock(12, 0)).At(clock(12, 6)).Said("On it.")
	newest("beside", clock(12, 0), "cc aa ff bb")
	next.At(clock(12, 30)).HandedBack("Next is built.")
	beside.At(clock(14, 0)).HandedBack("Beside is built.")
	newest("after", clock(13, 0), "next")
	// Once both have ended, one started since only the first had: what the
	// second did is newer than any start that ended, so it is new with it.
	o.builder("s1", "after", clock(13, 0)).HandedBack("After is built.")
	newest("last", clock(15, 0), "after beside")
	// Messaged again, an agent goes on from what it was given when it started.
	o.builder("s1", "asked", clock(16, 0)).HandedBack("Asked is built.").At(clock(18, 0)).Asked("One more thing.").HandedBack("That too.")
	o.builder("s1", "meanwhile", clock(17, 0)).HandedBack("Meanwhile is built.")
	newest("", clock(19, 0), "meanwhile asked")
	if (charge.Lineage{}).Newest() != 0 {
		t.Error("a charge with no history has newest work")
	}
}

// TestACompactionFillsAContextToo: an agent of the charge that compacts is given what its
// charge finished since it last was, at its start or its last compaction, and its own work
// after that; what it was given before is no longer the newest. The agent that starts once
// it has ended goes on from it, and from what ended after it was last given anything.
func TestACompactionFillsAContextToo(t *testing.T) {
	o := newOrchard(t)
	newest := func(l charge.Lineage) string { return ids(l.Ended[len(l.Ended)-l.Newest():]) }
	o.builder("s1", "one", clock(9, 0)).HandedBack("One is built.")
	self := o.builder("s1", "self", clock(10, 0)).Said("A long step.")
	o.builder("s2", "beside", clock(10, 0)).Said("Reading.").At(clock(11, 0)).HandedBack("Beside is built.")
	o.builder("s2", "late", clock(10, 45)).Said("Reading.").At(clock(11, 45)).HandedBack("Late is built.")
	for _, c := range []struct {
		at           time.Time
		ended, given string
	}{
		{clock(10, 30), "one self", "self"},
		{clock(11, 30), "one beside self", "beside self"},
		{clock(12, 0), "one beside late self", "late self"},
		{clock(12, 30), "one beside late self", "self"},
	} {
		self.At(c.at.Add(-time.Minute)).Said("On with it.")
		info, err := os.Stat(self.Path)
		if err != nil {
			t.Fatal(err)
		}
		l := charge.LineageOf(o.Folder, "builder", "self", c.at).With(logs.Upto{Path: self.Path, Size: info.Size()}, c.at)
		if got := newest(l); ids(l.Ended) != c.ended || got != c.given || !l.Own {
			t.Errorf("compacting at %s: the newest work is %q, of %q; want %q, of %q", c.at.Format("15:04"), got, ids(l.Ended), c.given, c.ended)
		}
		self.At(c.at).Compacted("1. So far.")
	}
	o.builder("s2", "last", clock(12, 0)).Said("Reading.").At(clock(12, 45)).HandedBack("Last is built.")
	self.At(clock(13, 0)).Said("The end of it.").HandedBack("Self is built.")
	l := charge.LineageOf(o.Folder, "builder", "next", clock(14, 0))
	if got := newest(l); got != "last self" || l.Own {
		t.Errorf("the next agent's newest work is %q, of %q", got, ids(l.Ended))
	}
	if l, ok := charge.Of(self.Path); !ok || newest(l) != "last self" || l.Own {
		t.Errorf("as a person asks for it: %q", newest(l))
	}
}

// TestAWorkflowsAgentsAreInTheLineage: an agent of the charge that a workflow started has
// its log in its run's folder. It is of the session that ran the workflow; its answer ends
// its work, or, where its log shows no end, what the run recorded of it: the session's
// log says nothing of it.
func TestAWorkflowsAgentsAreInTheLineage(t *testing.T) {
	o := newOrchard(t)
	o.Live("s1")
	made.Session(t, o.Folder, "s1", o.Real).At(clock(9, 0)).Asked("Run the workflow.")
	agent := func(run, id string, at time.Time) *made.Log {
		return made.WorkflowAgent(t, o.Folder, "s1", run, id, "builder", o.Real).At(at).Asked("Build the step of " + id + ".").Said("Reading.")
	}
	o.builder("s1", "own", clock(9, 0)).HandedBack("Own is built.")
	answered := agent("wf_one", "answered", clock(10, 0)).Answered(map[string]any{"built": true})
	cut := agent("wf_one", "cut", clock(11, 0))
	agent("wf_two", "working", clock(12, 0))
	made.WorkflowAgent(t, o.Folder, "s1", "wf_two", "look", "Explore", o.Real).Asked("Look.").Answered(map[string]any{"seen": true})
	if l := o.lineage(time.Time{}); ids(l.Ended) != "own answered" || ids(l.Running) != "cut working" || l.Ended[1].Session() != "s1" {
		t.Errorf("the lineage: %q, running %q", ids(l.Ended), ids(l.Running))
	}
	journal := filepath.Join(filepath.Dir(cut.Path), "journal.jsonl")
	before, _ := os.ReadFile(journal)
	os.WriteFile(journal, append(before, `{"type":"failed","key":"v2:cut","agentId":"cut"}`+"\n"...), 0o644)
	if l := o.lineage(time.Time{}); ids(l.Ended) != "own answered cut" || ids(l.Running) != "working" {
		t.Errorf("once its run recorded its end: %q, running %q", ids(l.Ended), ids(l.Running))
	}
	if l := charge.LineageOf(o.Folder, "builder", "answered", time.Time{}); ids(l.Ended) != "own cut" {
		t.Errorf("without the one that goes on: %q", ids(l.Ended))
	}
	if l, ok := charge.Of(answered.Path); !ok || ids(l.Ended) != "own answered" {
		t.Errorf("of one of them: %v %q", ok, ids(l.Ended))
	}
}

// TestAnAgentStartsWithItsFirstStep: Claude Code opens a new agent's log with
// copies of what the person had told its session, with the times they were
// said. Agents one after another, all started since the person last spoke, began
// one after another all the same.
func TestAnAgentStartsWithItsFirstStep(t *testing.T) {
	o := newOrchard(t)
	for i, id := range []string{"one", "two", "three"} {
		made.Agent(t, o.Folder, "s1", id, "builder", o.Real).At(clock(12+i, 0)).Told(clock(8, 0), "Plant the orchard.").Told(clock(9, 0), "Pears first.").
			Asked("Build the step of " + id + ".").HandedBack(id + " is built.")
	}
	l := o.lineage(time.Time{})
	if ids(l.Ended) != "one two three" || l.Newest() != 1 || !l.Ended[1].Began.Equal(clock(13, 0)) {
		t.Errorf("the lineage: %q, of which %d newest; the second began at %s", ids(l.Ended), l.Newest(), l.Ended[1].Began)
	}
	// Before its first step, an agent is not there.
	if l := o.lineage(clock(12, 30)); ids(l.Ended) != "one" || len(l.Running) != 0 {
		t.Errorf("at half past twelve: %q, running %q", ids(l.Ended), ids(l.Running))
	}
}

// worker is a made-up agent of a charge, by its times: when it started, compacted and
// ended.
type worker struct {
	began, ended time.Time
	compacted    []time.Time
}

// workers are up to so many of them, who work at the same time or not.
func workers(random *rand.Rand, most int) []worker {
	list := make([]worker, 2+random.IntN(most-1))
	for i := range list {
		began := clock(9, 0).Add(time.Duration(random.IntN(200)) * time.Minute)
		w := worker{began: began, ended: began.Add(time.Duration(10+random.IntN(90)) * time.Minute)}
		for range random.IntN(4) {
			w.compacted = append(w.compacted, began.Add(time.Duration(1+random.IntN(int(w.ended.Sub(began)/time.Minute)-1))*time.Minute))
		}
		slices.SortFunc(w.compacted, time.Time.Compare)
		list[i] = w
	}
	slices.SortStableFunc(list, func(a, b worker) int { return a.ended.Compare(b.ended) })
	return list
}

// by is when the worker last compacted, by a time.
func (w worker) by(at time.Time) (last time.Time) {
	for _, c := range w.compacted {
		if c.Before(at) {
			last = c
		}
	}
	return last
}

// TestNoFinishedAgentIsPassedOver: however agents of a charge start, compact and end, each
// one's work is among the newest for the first that starts or compacts after its end.
func TestNoFinishedAgentIsPassedOver(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	compactions := 0
	for range 500 {
		list := workers(random, 13)
		for i, done := range list {
			// The first of the others to have its context filled since.
			who, at := -1, time.Time{}
			for j, w := range list {
				for _, filled := range append([]time.Time{w.began}, w.compacted...) {
					if j != i && !filled.Before(done.ended) && (who < 0 || filled.Before(at)) {
						who, at = j, filled
					}
				}
			}
			if who < 0 {
				continue
			}
			// What it finds: those that had ended, and itself where it compacted.
			var l charge.Lineage
			place := -1
			for j, w := range list {
				if j == i {
					place = len(l.Ended)
				}
				if j != who && !w.ended.After(at) {
					l.Ended = append(l.Ended, charge.Agent{Began: w.began, Compacted: w.by(at), Ended: w.ended})
				}
			}
			if at != list[who].began {
				l.Ended, l.Own = append(l.Ended, charge.Agent{Began: list[who].began, Compacted: list[who].by(at), Ended: at}), true
				compactions++
			}
			if place < len(l.Ended)-l.Newest() {
				t.Fatalf("agent %d of %v is not among the newest %d of the %d that are found at %s", i, list, l.Newest(), len(l.Ended), at.Format("15:04"))
			}
		}
	}
	if compactions < 500 {
		t.Errorf("only %d of them were found by one that compacted", compactions)
	}
}

// TestNoFinishedTaskIsPassedOver: agents that do several tasks, side by side, some of them
// compacting: each task is among the newest work for the first to have its context filled
// after its end, though the agent that did it is on the next one then.
func TestNoFinishedTaskIsPassedOver(t *testing.T) {
	random := rand.New(rand.NewPCG(5, 6))
	busy := 0
	for range 500 {
		list := workers(random, 9)
		ends := make([][]time.Time, len(list)) // each one's reports, the last at its end
		for i, w := range list {
			for range random.IntN(4) {
				ends[i] = append(ends[i], w.began.Add(time.Duration(1+random.IntN(int(w.ended.Sub(w.began)/time.Minute)-1))*time.Minute))
			}
			ends[i] = append(ends[i], w.ended)
			slices.SortFunc(ends[i], time.Time.Compare)
		}
		for i := range list {
			for _, done := range ends[i] {
				who, at := -1, time.Time{}
				for j, w := range list {
					for _, filled := range append([]time.Time{w.began}, w.compacted...) {
						if !filled.Before(done) && (who < 0 || filled.Before(at)) {
							who, at = j, filled
						}
					}
				}
				if who < 0 || who == i {
					continue // no one goes on from it, or the agent itself, whose own work it is
				}
				var l charge.Lineage
				for j, w := range list {
					if j == who || w.began.After(at) {
						continue
					}
					for k := len(ends[j]) - 1; k >= 0; k-- {
						if !ends[j][k].After(at) {
							l.Ended = append(l.Ended, charge.Agent{Upto: logs.Upto{Path: fmt.Sprint(j)}, Began: w.began, Compacted: w.by(at), Ended: ends[j][k]})
							break
						}
					}
				}
				slices.SortStableFunc(l.Ended, func(a, b charge.Agent) int { return a.Ended.Compare(b.Ended) })
				if at != list[who].began {
					l.Ended, l.Own = append(l.Ended, charge.Agent{Began: list[who].began, Compacted: list[who].by(at), Ended: at}), true
				}
				if list[i].ended.After(at) {
					busy++
				}
				newest := l.Ended[len(l.Ended)-l.Newest():]
				if !slices.ContainsFunc(newest, func(a charge.Agent) bool { return a.Path == fmt.Sprint(i) }) {
					t.Fatalf("a task of agent %d of %v, ended %s, is not among the newest %d of %d that are found at %s", i, list, done.Format("15:04"), len(newest), len(l.Ended), at.Format("15:04"))
				}
			}
		}
	}
	if busy < 500 {
		t.Errorf("only %d of them were of an agent at work on another", busy)
	}
}

// TestTheLastFillingIsFoundInTheLogs: the newest work is the same as with the time of
// every compaction known, though the logs are read back only while one could matter.
func TestTheLastFillingIsFoundInTheLogs(t *testing.T) {
	random := rand.New(rand.NewPCG(3, 4))
	several := 0
	for range 24 {
		o := newOrchard(t)
		list := workers(random, 7)
		for i, w := range list {
			log := o.builder("s1", fmt.Sprintf("a%d", i), w.began)
			log.Many(1, func(int) {
				for _, at := range w.compacted {
					log.Said("Reading.").At(at).Compacted("1. So far.")
				}
				log.At(w.ended).HandedBack("Built.")
			})
		}
		at := clock(9, 0).Add(time.Duration(100+random.IntN(200)) * time.Minute)
		found := charge.LineageOf(o.Folder, "builder", "", at)
		var known charge.Lineage
		for _, a := range found.Ended {
			var i int
			fmt.Sscanf(a.ID(), "agent-a%d", &i)
			known.Ended = append(known.Ended, charge.Agent{Upto: a.Upto, Began: a.Began, Compacted: list[i].by(at), Ended: a.Ended})
		}
		if found.Newest() != known.Newest() {
			t.Errorf("at %s, %d are found the newest, not %d, of %v", at.Format("15:04"), found.Newest(), known.Newest(), list)
		}
		if n := known.Newest(); n > 1 && n < len(known.Ended) {
			several++
		}
	}
	if several < 3 {
		t.Errorf("in only %d of them several are the newest, and not all", several)
	}
}

// TestOfIsTheLineageAnAgentEnds: from an agent's log, the lineage as it stood
// when the agent ended, ending with it; also for an agent still at work. An
// agent whose type takes no charge has none, nor has a session's log.
func TestOfIsTheLineageAnAgentEnds(t *testing.T) {
	o := newOrchard(t)
	o.Live("s1")
	o.builder("s1", "one", clock(9, 0)).HandedBack("One.")
	o.builder("s1", "slow", clock(9, 30)).Said("Slow.").At(clock(12, 0)).HandedBack("Slow.")
	two := o.builder("s2", "two", clock(10, 0)).HandedBack("Two.")
	now := o.builder("s1", "now", clock(13, 0)).Said("At it.")
	if l, ok := charge.Of(two.Path); !ok || ids(l.Ended) != "one two" || ids(l.Running) != "slow" {
		t.Errorf("of two: %v %q, running %q", ok, ids(l.Ended), ids(l.Running))
	}
	if l, ok := charge.Of(now.Path); !ok || ids(l.Ended) != "one two slow now" {
		t.Errorf("of one at work: %v %q", ok, ids(l.Ended))
	}
	look := made.Agent(t, o.Folder, "s1", "look", "Explore", o.Real).Asked("Look.").HandedBack("Seen.")
	main := made.Session(t, o.Folder, "s1", o.Real).Asked("Build.")
	for _, path := range []string{look.Path, main.Path, filepath.Join(o.Folder, "none.jsonl")} {
		if l, ok := charge.Of(path); ok {
			t.Errorf("%s has a lineage: %q", filepath.Base(path), ids(l.Ended))
		}
	}
	// The project is known by the folder the agent ran in, or, for one that
	// ran elsewhere, by Claude Code's own list of projects.
	elsewhere := made.Agent(t, o.Folder, "s1", "away", "builder", filepath.Join(o.Base, "elsewhere")).At(clock(14, 0)).Asked("Build.").HandedBack("Built.")
	if _, ok := charge.Of(elsewhere.Path); ok {
		t.Error("an agent whose project can't be told has a lineage")
	}
	os.WriteFile(filepath.Join(o.Claude, ".claude.json"), []byte(`{"projects":{"`+filepath.ToSlash(o.Real)+`":{}}}`), 0o644)
	if l, ok := charge.Of(elsewhere.Path); !ok || !slices.Contains(strings.Fields(ids(l.Ended)), "away") {
		t.Errorf("an agent whose project Claude Code lists: %v %q", ok, ids(l.Ended))
	}
}

// TestAMetaFileOfNullBytesDoesNotHideAnAgent: a restart once left an agent's
// meta file as nothing but null bytes. Its type is then the one its log's
// SubagentStart hook names.
func TestAMetaFileOfNullBytesDoesNotHideAnAgent(t *testing.T) {
	o := newOrchard(t)
	log := made.Agent(t, o.Folder, "s1", "nulls", "builder", o.Real)
	log.Add("attachment", map[string]any{"attachment": map[string]any{"type": "hook_success", "hookName": "SubagentStart:builder", "hookEvent": "SubagentStart"}})
	log.Asked("Build.").HandedBack("Built.")
	os.WriteFile(strings.TrimSuffix(log.Path, ".jsonl")+".meta.json", make([]byte, 40), 0o644)
	if got := ids(o.lineage(time.Time{}).Ended); got != "nulls" {
		t.Errorf("the lineage: %q", got)
	}
	if _, ok := charge.Of(log.Path); !ok {
		t.Error("from its own log, the agent has no lineage")
	}
}
