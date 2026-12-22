package charge_test

import (
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/made"
)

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

// TestAnAgentStillRunningIsLeftOutUntilItEnds: an agent at work, its session
// live, is in no lineage; once it ends, all of its work is.
func TestAnAgentStillRunningIsLeftOutUntilItEnds(t *testing.T) {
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

// TestEachWayWorkEndsIsAnEnd: a report handed back, a turn ended, an API
// failure and an interruption each end an agent's work, though its session
// lives and records nothing; words and calls in the middle of a turn, and
// another prompt, do not.
func TestEachWayWorkEndsIsAnEnd(t *testing.T) {
	for name, c := range map[string]struct {
		write func(*made.Log)
		ended bool
	}{
		"handed back":           {func(l *made.Log) { l.Said("Done.").HandedBack("Built.") }, true},
		"turn ended":            {func(l *made.Log) { l.Said("Nearly.").Finished("Built.") }, true},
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
	} {
		t.Run(name, func(t *testing.T) {
			o := newOrchard(t)
			o.Live("s1")
			c.write(o.builder("s1", "one", clock(10, 0)))
			l := o.lineage(time.Time{})
			if ended := ids(l.Ended) == "one" && len(l.Running) == 0; ended != c.ended {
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
// messaged again goes in whole at its later end, after those that ended
// meanwhile; as it stood before the message, it had ended, with what it had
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
	if l := o.lineage(time.Time{}); ids(l.Ended) != "second" || ids(l.Running) != "first" {
		t.Errorf("messaged again: %q, running %q", ids(l.Ended), ids(l.Running))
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

// TestTheLineageAsItStoodAtATime: what each agent had written by then, and
// nothing of those that started later. One cut off by then and messaged again
// only later had ended; one that went on in the same run had not.
func TestTheLineageAsItStoodAtATime(t *testing.T) {
	o := newOrchard(t)
	o.builder("s1", "early", clock(9, 0)).HandedBack("Early is built.")
	o.builder("s1", "cut", clock(9, 30)).Said("Half way.").At(clock(14, 0)).Asked("Go on.").HandedBack("Built.")
	o.builder("s1", "busy", clock(9, 40)).Said("Half way.").At(clock(14, 0)).Beside("An image, 100 x 100.").Said("Going on.").HandedBack("Built.")
	o.builder("s1", "stopped", clock(9, 50)).Said("Half way.").At(clock(14, 0)).Interrupted()
	o.builder("s1", "late", clock(13, 0)).HandedBack("Late is built.")
	l := o.lineage(clock(12, 0))
	if ids(l.Ended) != "early cut" || ids(l.Running) != "busy stopped" {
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

// TestNoFinishedAgentIsPassedOver: however agents of a charge start and end,
// each one's work is among the newest for the first agent to start after its
// end.
func TestNoFinishedAgentIsPassedOver(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for range 300 {
		agents := make([]charge.Agent, 2+random.IntN(12))
		for i := range agents {
			began := clock(9, 0).Add(time.Duration(random.IntN(200)) * time.Minute)
			agents[i] = charge.Agent{Began: began, Ended: began.Add(time.Duration(random.IntN(90)) * time.Minute)}
		}
		slices.SortFunc(agents, func(a, b charge.Agent) int { return a.Ended.Compare(b.Ended) })
		for i, a := range agents {
			first := -1
			for j, b := range agents {
				if j != i && !b.Began.Before(a.Ended) && (first < 0 || b.Began.Before(agents[first].Began)) {
					first = j
				}
			}
			if first < 0 {
				continue
			}
			// What had ended when that one started, itself aside.
			var l charge.Lineage
			at := -1
			for j, b := range agents {
				if j != first && !b.Ended.After(agents[first].Began) {
					if j == i {
						at = len(l.Ended)
					}
					l.Ended = append(l.Ended, b)
				}
			}
			if at < len(l.Ended)-l.Newest() {
				t.Fatalf("agent %d of %v is not among the newest %d of the %d the next start finds", i, agents, l.Newest(), len(l.Ended))
			}
		}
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
