package transcript

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/made"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/targs"
)

// orchard is a project with a charge, its builder, in a world of its own.
type orchard struct {
	*world
	dir, folder string // the project, and its folder of sessions
}

func newOrchard(t *testing.T) orchard {
	w := newWorld(t)
	dir, folder := w.sessions("orchard")
	agents := filepath.Join(dir, ".claude", "agents")
	os.MkdirAll(agents, 0o755)
	os.WriteFile(filepath.Join(agents, "builder.md"), []byte("---\nname: builder\npipefall: true\n---\nBuild.\n"), 0o644)
	return orchard{w, claude.RealPath(dir), folder}
}

func (o orchard) builder(session, id string, at time.Time) *made.Log {
	return made.Agent(o.t, o.folder, session, id, "builder", o.dir).At(at)
}

func clock(hour, minute int) time.Time { return time.Date(2026, 3, 1, hour, minute, 0, 0, time.UTC) }

// render renders with args into a folder of its own and gives the document, the
// whole record and the notes.
func (o orchard) render(lineage charge.Lineage, args ...string) (doc, whole, notes string) {
	o.t.Helper()
	o.t.Setenv("PIPEFALL_NOW", "2026-03-02T12:00:00+00:00")
	out := filepath.Join(o.t.TempDir(), "doc.md")
	var w Written
	if len(lineage.Ended) == 0 {
		code, _, said := run(append(args, "-o", out)...)
		if code != 0 {
			o.t.Fatalf("%q: exit %d: %s", args, code, said)
		}
		notes = said
		found, _ := filepath.Glob(filepath.Join(filepath.Dir(out), "*_all.md"))
		if len(found) != 1 {
			o.t.Fatalf("%q: %d whole records", args, len(found))
		}
		w = Written{Document: out, Whole: found[0]}
	} else {
		var err error
		if w, err = Render(lineage, append(args, "-o", out)...); err != nil {
			o.t.Fatal(err)
		}
	}
	for path, s := range map[string]*string{w.Document: &doc, w.Whole: &whole} {
		data, err := os.ReadFile(path)
		if err != nil {
			o.t.Fatal(err)
		}
		*s = string(data)
	}
	return doc, whole, notes
}

// parted is a document without what it says of agents at work, and that, or "".
func parted(doc string) (record, note string) {
	at := regexp.MustCompile("\n\n\\*\\*(?:Another agent|\\d+ other agents) of your charge").FindStringIndex(doc)
	if at == nil {
		return doc, ""
	}
	return doc[:at[0]], doc[at[0]+2:]
}

// body is a document's sessions, without the preamble and what it says of agents at
// work, and how many lines they take.
func body(doc string) (string, int) {
	doc, _ = parted(doc)
	i := strings.Index(doc, "\n# Session: ")
	b := strings.TrimSuffix(doc[i+1:], "\n")
	return b, strings.Count(b, "\n") + 1
}

// holds are the ids of the sessions a document holds, bare, in order.
func holds(doc string) string {
	var list []string
	for _, id := range logs.SessionIDs(doc) {
		list = append(list, strings.TrimPrefix(id, "agent-"))
	}
	return strings.Join(list, " ")
}

// TestAnAgentsTranscriptHoldsItsChargesLineage: it holds the work its charge's
// next agent goes on from: the agents that ended before it, in the order they
// ended, whichever session started them and whoever was handed what, and the
// agent itself last. Six that worked side by side are all there, and one that
// outlived a later one comes after it. An agent of the charge still running
// then is not, nor any that started later, nor an agent of another type.
func TestAnAgentsTranscriptHoldsItsChargesLineage(t *testing.T) {
	o := newOrchard(t)
	zero := o.builder("s1", "zero", clock(9, 0)).Asked("Build zero.").HandedBack("Zero is built.")
	handed := "# Context for continuing this work\n\nA made-up preamble.\n\n# Session: Build zero.\n- session: `agent-zero`\n\n\U0000276F Build zero.\n\U000025CF Handed on: zero.\n"
	for i, id := range []string{"cc", "aa", "ff", "bb", "ee"} {
		o.builder([]string{"s1", "s2"}[i%2], id, clock(10, 0)).Inserted("SubagentStart", "handover", handed).
			Asked("Build " + id + ".").At(clock(11, 10*i)).HandedBack(id + " is built.")
	}
	o.builder("s3", "slow", clock(10, 0)).Asked("Build slow.").Said("Going slowly.").At(clock(15, 0)).HandedBack("Slow is built.")
	made.Agent(t, o.folder, "s1", "look", "Explore", o.dir).At(clock(11, 5)).Asked("Look.").HandedBack("Seen.")
	last := o.builder("s1", "last", clock(10, 0)).Inserted("SubagentStart", "handover", handed).Asked("Build last.").At(clock(12, 0)).HandedBack("Last is built.")
	o.builder("s1", "later", clock(13, 0)).Asked("Build later.").HandedBack("Later is built.")

	doc, whole, _ := o.render(charge.Lineage{}, last.Path)
	want := "zero cc aa ff bb ee last"
	if holds(doc) != want || holds(whole) != want {
		t.Errorf("the document holds %q, the whole record %q, want %q", holds(doc), holds(whole), want)
	}
	for _, id := range strings.Fields("cc aa ff bb ee") {
		if strings.Count(doc, id+" is built.") != 1 {
			t.Errorf("what %s said is there %d times", id, strings.Count(doc, id+" is built."))
		}
	}
	// Each handover is one line, the agent it names being here.
	if n := strings.Count(doc, "[the transcript of 1 session it was handed, 10 lines, is not repeated here: agent-zero is in this document]"); n != 6 || strings.Contains(doc, "Handed on") {
		t.Errorf("%d handovers stand as a line", n)
	}
	if !strings.HasSuffix(doc, "\U000025CF [report to the session that launched it] Last is built.\n") {
		t.Errorf("the document ends %q", doc[max(0, len(doc)-80):])
	}
	// The one that outlived the rest, when it had ended.
	doc, _, _ = o.render(charge.Lineage{}, filepath.Join(o.folder, "s3", "subagents", "agent-slow.jsonl"))
	if holds(doc) != want+" later slow" {
		t.Errorf("the slow agent's: %q", holds(doc))
	}
	// A charge with no history: its first agent alone.
	if doc, _, _ = o.render(charge.Lineage{}, zero.Path); holds(doc) != "zero" {
		t.Errorf("the first agent's: %q", holds(doc))
	}
	// An agent with no charge has no lineage.
	if doc, _, _ = o.render(charge.Lineage{}, "agent-look", "-a"); holds(doc) != "look" {
		t.Errorf("another agent's: %q", holds(doc))
	}
	// Named with another, it brings none: the document holds those named, by
	// when they started.
	if doc, _, _ = o.render(charge.Lineage{}, last.Path, zero.Path); holds(doc) != "zero last" {
		t.Errorf("two named: %q", holds(doc))
	}
	// --verbose is the session named, every call in it, not a lineage.
	if doc, _, _ = o.render(charge.Lineage{}, last.Path, "--verbose"); holds(doc) != "last" {
		t.Errorf("--verbose: %q", holds(doc))
	}
}

// TestLastCountsBackThroughTheLineage: --last N keeps N epochs, counted back
// through the charge's agents.
func TestLastCountsBackThroughTheLineage(t *testing.T) {
	o := newOrchard(t)
	o.builder("s1", "one", clock(9, 0)).Asked("Build one.").HandedBack("One is built.")
	o.builder("s1", "two", clock(10, 0)).Turns(1, "early").Compacted("1. Two began.").Turns(1, "late").HandedBack("Two is built.")
	three := o.builder("s2", "three", clock(11, 0)).Asked("Build three.").HandedBack("Three is built.")
	for last, want := range map[string]string{"1": "three", "2": "two three", "3": "two three", "4": "one two three", "9": "one two three"} {
		doc, _, _ := o.render(charge.Lineage{}, three.Path, "--last", last)
		if holds(doc) != want {
			t.Errorf("--last %s holds %q, want %q", last, holds(doc), want)
		}
		if got, want := strings.Contains(doc, "Counted early 1."), last > "2"; got != want {
			t.Errorf("--last %s: the stretch before the compaction is there: %v", last, got)
		}
		if got, want := strings.Contains(doc, "1. Two began."), last == "2"; got != want {
			t.Errorf("--last %s: the summary standing for it is there: %v", last, got)
		}
	}
}

// TestADocumentIsFilledFromTheNewestBack: with no --last, the newest epoch goes
// in whole, then the ones before it, whole, newest first, through one log and
// into the one before, while the document stays within the size or, past it,
// lands nearer than without. The log it stops in gives the summaries of what is
// older in it, and the logs before that give nothing.
func TestADocumentIsFilledFromTheNewestBack(t *testing.T) {
	o := newOrchard(t)
	o.builder("s1", "one", clock(9, 0)).Turns(20, "first")
	// Three epochs of 40, 30 and 20 turns, three lines each.
	o.builder("s1", "two", clock(10, 0)).Turns(40, "plums").Compacted("1. Plums were counted.").
		Turns(30, "pears").Compacted("1. Pears were counted.").Turns(20, "figs").HandedBack("Two is built.")
	three := o.builder("s2", "three", clock(11, 0)).Turns(10, "nuts").HandedBack("Three is built.")
	size := func(cap int) (string, int, string) {
		doc, _, _ := o.render(charge.Lineage{}, three.Path, "--cap", fmt.Sprint(cap))
		_, n := body(doc)
		var held []string
		for _, about := range []string{"first", "plums", "pears", "figs", "nuts"} {
			switch strings.Count(doc, "Counted "+about+" ") {
			case 0:
			case map[string]int{"first": 20, "plums": 40, "pears": 30, "figs": 20, "nuts": 10}[about]:
				held = append(held, about)
			default:
				t.Errorf("--cap %d holds some of the %s, not all", cap, about)
			}
		}
		return strings.Join(held, " "), n, doc
	}
	// The sizes at which each more epoch goes in: at its document's own size,
	// and down to half way from the size without it.
	sizes := map[string]int{}
	order := []string{"nuts", "figs nuts", "pears figs nuts", "plums pears figs nuts", "first plums pears figs nuts"}
	for cap := 1; cap <= 460; cap += 12 {
		held, n, _ := size(cap)
		if !slices.Contains(order, held) {
			t.Fatalf("--cap %d holds %q", cap, held)
		}
		sizes[held] = n
	}
	if len(sizes) != len(order) {
		t.Fatalf("the sizes: %v", sizes)
	}
	for i := 1; i < len(order); i++ {
		less, more := sizes[order[i-1]], sizes[order[i]]
		if less >= more {
			t.Fatalf("%q takes %d lines, %q %d", order[i-1], less, order[i], more)
		}
		// Past the size, an epoch goes in only where that lands nearer.
		half := (less + more) / 2
		if held, n, _ := size(half + 2); held != order[i] {
			t.Errorf("--cap %d holds %q in %d lines, not %q: %d and %d were the choices", half+2, held, n, order[i], less, more)
		}
		if held, n, _ := size(half - 2); held != order[i-1] {
			t.Errorf("--cap %d holds %q in %d lines, not %q: %d and %d were the choices", half-2, held, n, order[i-1], less, more)
		}
	}
	// Stopped inside the second agent's log: its summaries stand for what is
	// older in it, and the first agent gives nothing, not even its header.
	_, _, doc := size(sizes["figs nuts"])
	if holds(doc) != "two three" || !strings.Contains(doc, "1. Pears were counted.") || !strings.Contains(doc, "1. Plums were counted.") ||
		!strings.Contains(doc, "- summaries: 2 standing in for everything before its record below\n") {
		t.Errorf("stopped inside a log:\n%s", doc)
	}
	// Stopped at its start, nothing in it is older, and nothing stands in.
	_, _, doc = size(sizes["plums pears figs nuts"])
	if holds(doc) != "two three" || strings.Contains(doc, "were counted.") || strings.Contains(doc, "- summaries:") {
		t.Errorf("stopped between two logs:\n%s", doc)
	}
	// The whole record holds every stretch of the logs the document does.
	_, whole, _ := o.render(charge.Lineage{}, three.Path, "--cap", fmt.Sprint(sizes["figs nuts"]))
	if holds(whole) != "two three" || strings.Count(whole, "Counted ") != 100 || strings.Contains(whole, "were counted.") {
		t.Errorf("the whole record holds %q, %d counts", holds(whole), strings.Count(whole, "Counted "))
	}
	// With the size off, the newest epoch alone; for a session that compacted,
	// with every summary.
	doc, _, _ = o.render(charge.Lineage{}, three.Path, "--cap", "0")
	if holds(doc) != "three" {
		t.Errorf("--cap 0 holds %q", holds(doc))
	}
	doc, _, _ = o.render(charge.Lineage{}, "agent-two", "-a", "--cap", "0")
	if holds(doc) != "two" || strings.Contains(doc, "Counted pears") || !strings.Contains(doc, "1. Plums were counted.") || !strings.Contains(doc, "1. Pears were counted.") {
		t.Errorf("--cap 0 of a session that compacted:\n%s", doc)
	}
}

// TestTheNewestEpochAlwaysGoesInWhole: however long it is, and then nothing
// before it goes in but its log's summaries; however short, and then what is
// before it does.
func TestTheNewestEpochAlwaysGoesInWhole(t *testing.T) {
	o := newOrchard(t)
	o.builder("s1", "one", clock(9, 0)).Turns(5, "first").HandedBack("The first are done.")
	long := o.builder("s1", "long", clock(10, 0)).Turns(5, "early").Finished("The early are done.").Compacted("1. The early were counted.").
		Turns(800, "late").HandedBack("The late are done.")
	doc, _, _ := o.render(charge.Lineage{}, long.Path)
	if _, n := body(doc); n < targs.DefaultAround+300 || strings.Count(doc, "Counted late ") != 800 || strings.Contains(doc, "Counted early") ||
		!strings.Contains(doc, "1. The early were counted.") || holds(doc) != "long" {
		t.Errorf("a newest epoch past the size: %d lines, holding %q", n, holds(doc))
	}
	// A tiny newest epoch brings in the ones before it: here to past the size,
	// which is nearer it than the few lines without.
	tiny := o.builder("s1", "tiny", clock(12, 0)).Turns(2, "small").Finished("The small are done.").
		Compacted("1. The small were counted.").Said("Carrying on.")
	doc, _, _ = o.render(charge.Lineage{}, tiny.Path)
	if holds(doc) != "long tiny" || !strings.Contains(doc, "Counted small 2.") || strings.Count(doc, "Counted late ") != 800 ||
		strings.Contains(doc, "Counted early") || !strings.HasSuffix(doc, "\U000025CF Carrying on.\n") {
		t.Errorf("after a tiny newest epoch: %q", holds(doc))
	}
	// A session that never compacted is one epoch.
	main := made.Session(t, o.folder, "5e551011-0000-4000-8000-000000000001", o.dir).Turns(3, "figs")
	if doc, _, notes := o.render(charge.Lineage{}, main.Path); strings.Count(doc, "Counted figs ") != 3 || !strings.Contains(notes, "never compacted") {
		t.Errorf("a session that never compacted: %s\n%s", notes, doc)
	}
}

// given is what an agent of the charge that starts at a time is handed, as the
// hooks render it, and the lines of its sessions.
func (o orchard) given(starting string, at time.Time) (doc, whole string, lines int) {
	o.t.Helper()
	doc, whole, _ = o.render(charge.LineageOf(o.folder, "builder", starting, at), "--parts", "40")
	_, lines = body(doc)
	return doc, whole, lines
}

// wholly checks that a document holds every one of the turns each agent
// counted, once.
func wholly(t *testing.T, doc string, turns int, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if n := strings.Count(doc, "Counted "+id+" "); n != turns {
			t.Errorf("it holds %d of the %d turns of %s", n, turns, id)
		}
	}
}

// TestAllThatEndedSinceTheLastStartGoesInWhole: a dozen agents started together
// come to more than the size, and the next agent to start is given every one of
// them, whole. So is a second that starts at the same moment, while the first is
// at work. Once the first has ended, the agent after is given its work, and as
// many of those before it as the size holds.
func TestAllThatEndedSinceTheLastStartGoesInWhole(t *testing.T) {
	o := newOrchard(t)
	o.builder("s1", "zero", clock(8, 0)).Turns(5, "zero").HandedBack("Zero is built.")
	var dozen []string
	for i := range 12 {
		id := fmt.Sprintf("d%02d", i+1)
		dozen = append(dozen, id)
		o.builder([]string{"s1", "s2"}[i%2], id, clock(9, 0)).Turns(65, id).At(clock(11, i)).HandedBack(id + " is built.")
	}
	next := o.builder("s1", "next", clock(12, 0)).Asked("Build next.").At(clock(12, 1)).Said("On it.").Turns(20, "next")
	beside := o.builder("s2", "beside", clock(12, 0)).Asked("Build beside.").At(clock(12, 1)).Said("On it.").Turns(20, "beside")
	next.At(clock(13, 0)).HandedBack("Next is built.")
	beside.At(clock(15, 0)).HandedBack("Beside is built.")

	for _, starting := range []string{"next", "beside"} {
		if l := charge.LineageOf(o.folder, "builder", starting, clock(12, 0)); len(l.Running) != 1 {
			t.Errorf("while %s starts, %d are at work", starting, len(l.Running))
		}
		doc, whole, lines := o.given(starting, clock(12, 0))
		if holds(doc) != strings.Join(dozen, " ") || lines < targs.DefaultAround+300 {
			t.Errorf("%s is given %q, %d lines", starting, holds(doc), lines)
		}
		wholly(t, doc, 65, dozen...)
		wholly(t, whole, 65, dozen...)
		if record, note := parted(doc); strings.Contains(doc, "**Left out for length.**") || !strings.HasSuffix(record, "d12 is built.") || note == "" {
			t.Errorf("%s is not given the dozen whole, or not told of the other", starting)
		}
	}
	// --last counts, whoever ran beside whom; with the size off, the newest work
	// goes in and nothing before it.
	last := filepath.Join(o.folder, "s2", "subagents", "agent-d12.jsonl")
	if doc, _, _ := o.render(charge.Lineage{}, last, "--last", "3"); holds(doc) != "d10 d11 d12" {
		t.Errorf("--last 3 holds %q", holds(doc))
	}
	if doc, _, _ := o.render(charge.Lineage{}, last, "--cap", "0"); holds(doc) != strings.Join(dozen, " ") {
		t.Errorf("--cap 0 holds %q", holds(doc))
	}
	// The first has ended, the second has not: what the first did is the newest
	// work, and the size holds only some of the dozen before it.
	doc, _, lines := o.given("after", clock(14, 0))
	held := strings.Fields(holds(doc))
	n := len(held) - 1
	if n < 8 || n > 11 || !slices.Equal(held, append(slices.Clone(dozen[12-n:]), "next")) || lines < targs.DefaultAround-120 || lines > targs.DefaultAround+120 {
		t.Errorf("the agent after is given %q, %d lines", held, lines)
	}
	wholly(t, doc, 65, held[:n]...)
	wholly(t, doc, 20, "next")
	// And once the second has ended, what both did.
	if doc, _, _ = o.given("last", clock(16, 0)); !strings.HasSuffix(holds(doc), " d12 next beside") {
		t.Errorf("the last is given %q", holds(doc))
	}
}

// TestWorkWithNoReportGoesInWhole: a step that one agent after another was cut off in
// is handed on from its instructions on, however long, and what was finished before it
// fills only the room that is left. So is a turn that a session, or an agent, compacted
// in. Once it is reported, it counts like any other work.
func TestWorkWithNoReportGoesInWhole(t *testing.T) {
	o := newOrchard(t)
	o.builder("s1", "done", clock(8, 0)).Turns(100, "done").HandedBack("The first step is done.")
	o.builder("s1", "one", clock(9, 0)).Turns(100, "earlier").HandedBack("The step before is done.").
		Asked("Plant the whole orchard, and never water at noon.").Turns(600, "one").Failed("Prompt is too long")
	o.builder("s2", "two", clock(10, 0)).Asked("Carry on.").Turns(600, "two").Failed("Prompt is too long")
	three := o.builder("s1", "three", clock(11, 0)).Asked("Carry on.").Turns(600, "three").Failed("Prompt is too long")
	doc, _, lines := o.given("four", clock(12, 0))
	if holds(doc) != "one two three" || !strings.Contains(doc, "never water at noon") || lines < targs.DefaultAround+1000 {
		t.Errorf("the fourth is given %q, %d lines", holds(doc), lines)
	}
	wholly(t, doc, 600, "one", "two", "three")
	// Reported, it is finished work: the last agent's goes in whole, and before it
	// what the size holds.
	three.At(clock(12, 30)).HandedBack("The orchard is planted.")
	if doc, _, lines = o.given("five", clock(13, 0)); holds(doc) != "three" && holds(doc) != "two three" || lines > targs.DefaultAround+700 {
		t.Errorf("once it is reported, the next is given %q, %d lines", holds(doc), lines)
	}

	// A session that compacts twice within one turn: back to what was asked.
	id := "5e551011-0000-4000-8000-00000000000c"
	turn := made.Session(t, o.folder, id, o.dir).Turns(300, "before").Finished("All counted.").Asked("Now graft the pears, by hand only.")
	turn.Many(500, func(k int) { turn.Said(fmt.Sprintf("Grafted alpha %d.", k+1)) }).Compacted("1. Grafting.").
		Many(700, func(k int) { turn.Said(fmt.Sprintf("Grafted beta %d.", k+1)) }).Compacted("2. Still grafting.").
		Many(900, func(k int) { turn.Said(fmt.Sprintf("Grafted gamma %d.", k+1)) })
	doc, _, _ = o.render(charge.Lineage{}.With(written(t, turn), turn.Now()), "--parts", "40")
	if !strings.Contains(doc, "by hand only") || strings.Count(doc, "Grafted ") != 2100 {
		t.Errorf("a turn over two compactions: %d of its 2,100 lines, its request there: %v", strings.Count(doc, "Grafted "), strings.Contains(doc, "by hand only"))
	}

	// Two sessions a person names are no one's one after the other.
	far := made.Session(t, o.folder, "5e551011-0000-4000-8000-00000000000d", o.dir).At(clock(7, 0)).Turns(300, "far").Compacted("1. Far.").Turns(300, "farther")
	near := made.Session(t, o.folder, "5e551011-0000-4000-8000-00000000000e", o.dir).At(clock(8, 0)).Turns(900, "near")
	if doc, _, _ = o.render(charge.Lineage{}, far.Path, near.Path); strings.Contains(doc, "Counted farther") {
		t.Error("the open work of one session named ran on into another")
	}
}

// TestAgentsOneAfterAnotherAreHandedOnAsBefore: with one agent at a time, the
// newest work is the last one's alone, and what is handed on is what it was when
// only the newest agent was sure to go in. That the person last spoke before all
// of them, as Claude Code tells each in its log, makes them no less so.
func TestAgentsOneAfterAnotherAreHandedOnAsBefore(t *testing.T) {
	o := newOrchard(t)
	ids := []string{"one", "two", "three", "four", "five", "six"}
	for i, id := range ids {
		o.builder("s1", id, clock(9+i, 0)).Told(clock(7, 0), "Plant the orchard.").Turns(230, id).HandedBack(id + " is built.")
	}
	for i := range ids[1:] {
		at := clock(10+i, 0)
		doc, whole, lines := o.given(ids[i+1], at)
		// The same agents, with nothing known of the times of any but the newest.
		lineage := charge.LineageOf(o.folder, "builder", ids[i+1], at)
		for k := range lineage.Ended[:i] {
			lineage.Ended[k].Began, lineage.Ended[k].Ended = time.Time{}, time.Time{}
		}
		if lineage.Newest() != 1 {
			t.Fatalf("%d of them are sure", lineage.Newest())
		}
		sure, sureWhole, _ := o.render(lineage, "--parts", "40")
		if settled(doc) != settled(sure) || settled(whole) != settled(sureWhole) || holds(doc) != strings.Join(ids[max(0, i-2):i+1], " ") {
			t.Errorf("the agent after %s is given %q, %d lines, not %q", ids[i], holds(doc), lines, holds(sure))
		}
	}
	// Each started with its first step, and its header says so.
	if doc, _, _ := o.given("seven", clock(15, 0)); !strings.Contains(doc, "- session: `agent-six`\n- when: 2026-03-01 14:00:00 ") {
		b, _ := body(doc)
		t.Errorf("when they started:\n%s", b[:min(len(b), 900)])
	}
}

// settled is a document without what names the folder it was written in.
func settled(doc string) string {
	_, rest, _ := strings.Cut(doc, "**The whole record is at `")
	_, rest, _ = strings.Cut(rest, "`**")
	return rest[max(0, strings.Index(rest, "\n# Session: ")):]
}

// TestNewestWorkTooLongForItsPartsLosesItsOldestTurns: a dozen agents that ended
// together take more than the 40 parts there are. Every one's header is there;
// the oldest turns go, as few as need be, and where each agent's were stands
// whose they were, how many lines, and that the whole record has them. The
// document still goes in exactly.
func TestNewestWorkTooLongForItsPartsLosesItsOldestTurns(t *testing.T) {
	o := newOrchard(t)
	wide := strings.Repeat("a wide line, ", 90)
	var dozen []string
	for i := range 12 {
		id := fmt.Sprintf("d%02d", i+1)
		dozen = append(dozen, id)
		l := o.builder("s1", id, clock(9, 0))
		l.Many(40, func(k int) {
			l.Asked(fmt.Sprintf("Count %s %d.", id, k+1)).Said(fmt.Sprintf("Counted %s %d: %s", id, k+1, wide))
		})
		l.At(clock(11, i)).HandedBack(id + " is built.")
	}
	doc, whole, lines := o.given("next", clock(12, 0))
	pieces := parts.Cut(doc)
	if len(pieces) > 40 || len(pieces) < 39 || parts.Join(pieces) != doc {
		t.Errorf("%d parts, exact %v", len(pieces), parts.Join(pieces) == doc)
	}
	if holds(doc) != strings.Join(dozen, " ") || strings.ContainsAny(doc, "\U0000E000\U0000E001\U0000E005") {
		t.Errorf("it holds %q", holds(doc))
	}
	wholly(t, whole, 40, dozen...)
	// Whose work went, in the order they ended: all of the first ones', the
	// oldest of the next one's or none, and nothing of the rest.
	note := regexp.MustCompile(`(?m)^\*\*Left out for length\.\*\* The ([0-9,]+) lines before this one, (all|the oldest) of agent-(d[0-9]+)'s record, ` +
		`are not in this document, to keep it within the size it was given; they are verbatim in the whole record\.$`)
	notes := note.FindAllStringSubmatch(doc, -1)
	if len(notes) < 2 || len(notes) != strings.Count(doc, "**Left out for length.**") {
		t.Fatalf("the notes: %q", notes)
	}
	gone := 0
	for i, m := range notes {
		n, _ := strconv.Atoi(strings.ReplaceAll(m[1], ",", ""))
		gone += n
		held := strings.Count(doc, "Counted "+m[3]+" ")
		if m[3] != dozen[i] || m[2] == "all" && held != 0 || m[2] == "the oldest" && (held == 0 || held == 40 || i != len(notes)-1) {
			t.Errorf("note %d says %s lines, %s of %s's, and %d of its 40 turns are there", i+1, m[1], m[2], m[3], held)
		}
	}
	wholly(t, doc, 40, dozen[len(notes):]...)
	// Every line is there or counted: a note takes one line and the blank after.
	lineage := charge.LineageOf(o.folder, "builder", "next", clock(12, 0))
	all, _, _ := o.render(lineage)
	if _, want := body(all); lines-2*len(notes)+gone != want {
		t.Errorf("%d lines are there and %d are said to be left out, of %d", lines-2*len(notes), gone, want)
	}
}

// TestAnAgentThatCompactedCountsByItsNewestEpoch: of agents side by side that
// compacted, the newest epoch of each goes in whole, and what is older in each
// comes as its summaries: past the size, at least the newest of each.
func TestAnAgentThatCompactedCountsByItsNewestEpoch(t *testing.T) {
	o := newOrchard(t)
	for i, id := range []string{"aa", "bb", "cc"} {
		l := o.builder("s1", id, clock(9, i))
		for k := range 3 {
			l.Turns(10, fmt.Sprintf("%s-old%d", id, k+1)).Compacted(fmt.Sprintf("%d. %s wrote summary %d.", k+1, id, k+1))
		}
		l.Turns(300, id).At(clock(11, i)).HandedBack(id + " is built.")
	}
	doc, whole, _ := o.given("next", clock(12, 0))
	if holds(doc) != "aa bb cc" || strings.Contains(doc, "Counted aa-old") || strings.Contains(doc, "Counted bb-old") || strings.Contains(doc, "Counted cc-old") {
		t.Errorf("it holds %q", holds(doc))
	}
	wholly(t, doc, 300, "aa", "bb", "cc")
	for summary, want := range map[string]bool{"aa wrote summary 1.": true, "aa wrote summary 2.": false, "aa wrote summary 3.": true,
		"bb wrote summary 1.": false, "bb wrote summary 2.": false, "bb wrote summary 3.": true,
		"cc wrote summary 1.": false, "cc wrote summary 2.": false, "cc wrote summary 3.": true} {
		if strings.Contains(doc, summary) != want {
			t.Errorf("%q is there: %v", summary, !want)
		}
	}
	if !strings.Contains(whole, "Counted bb-old2 10.") {
		t.Error("the whole record is not whole")
	}
	// With room in the size, their older epochs come in the walk: the newest
	// agent's first.
	for i, id := range []string{"dd", "ee"} {
		o.builder("s1", id, clock(13, 0)).Turns(200, id+"-old").Compacted("1. "+id+" compacted.").Turns(100, id).At(clock(14, i)).HandedBack(id + " is built.")
	}
	doc, _, _ = o.given("later", clock(15, 0))
	wholly(t, doc, 100, "dd", "ee")
	wholly(t, doc, 200, "dd-old", "ee-old")
	if !strings.HasSuffix(holds(doc), "dd ee") || strings.Contains(doc, " compacted.") {
		t.Errorf("with room for them, it holds %q", holds(doc))
	}
}

// TestAnEpochNeedsNoPrompt: a compaction in the middle of a turn, as Claude
// Code makes one by itself, starts an epoch with no person's words in it. What
// was given back to a session after a compaction is no work of its own, and a
// stretch that holds only that is no epoch.
func TestAnEpochNeedsNoPrompt(t *testing.T) {
	o := newOrchard(t)
	restored := "# Context for continuing this work\n\nA made-up preamble.\n\n# Session: Count.\n- session: `5e551011-0000-4000-8000-000000000002`\n\nGiven back.\n"
	main := made.Session(t, o.folder, "5e551011-0000-4000-8000-000000000002", o.dir).Turns(1, "plums").
		Compacted("1. Plums.").Inserted("SessionStart", "restore", restored).Said("Mid-turn, on to the pears.").Ran("make pears", "ok").
		Compacted("1. Plums, pears.").Inserted("SessionStart", "restore", restored)
	doc, _, _ := o.render(charge.Lineage{}, main.Path, "--last", "1")
	if strings.Contains(doc, "Counted plums 1.") || !strings.Contains(doc, "Mid-turn, on to the pears.") || !strings.Contains(doc, "1. Plums.") {
		t.Errorf("--last 1 is not the stretch that started mid-turn:\n%s", doc)
	}
	doc, _, _ = o.render(charge.Lineage{}, main.Path, "--last", "2")
	if !strings.Contains(doc, "Counted plums 1.") || !strings.Contains(doc, "Mid-turn, on to the pears.") || strings.Contains(doc, "1. Plums.") {
		t.Errorf("--last 2 is not both stretches:\n%s", doc)
	}
	if doc, _, _ = o.render(charge.Lineage{}, main.Path); !strings.Contains(doc, "Counted plums 1.") || !strings.Contains(doc, "Mid-turn") {
		t.Errorf("the default holds not both:\n%s", doc)
	}
}

// TestASessionThatOpensWithASummaryKeepsIt: a fork's log, or one an older
// Claude Code went on in, opens with the summary of what is in another. With
// everything in it kept, that summary is still the only account of the work
// before it here.
func TestASessionThatOpensWithASummaryKeepsIt(t *testing.T) {
	o := newOrchard(t)
	main := made.Session(t, o.folder, "5e551011-0000-4000-8000-000000000003", o.dir).Compacted("1. Before this log.").Turns(2, "figs").
		Compacted("1. Before this log, and figs.").Turns(2, "nuts")
	doc, whole, _ := o.render(charge.Lineage{}, main.Path)
	if !strings.Contains(doc, "1. Before this log.\n") || !strings.Contains(doc, "Counted figs 1.") || strings.Contains(doc, "and figs.") {
		t.Errorf("the document:\n%s", doc)
	}
	if strings.Contains(whole, "Before this log") || strings.Count(whole, "Counted ") != 4 {
		t.Errorf("the whole record is every stretch, no summaries:\n%s", whole)
	}
}

// TestWithinItsPartsEarlierWorkGoesInWholeOrNotAtAll: where the lines are long,
// the parts are full before the size is. Then an earlier epoch that doesn't fit
// whole stays out, and of the newest, too long itself, the oldest turns go,
// marked; the older summaries go before any of it does.
func TestWithinItsPartsEarlierWorkGoesInWholeOrNotAtAll(t *testing.T) {
	o := newOrchard(t)
	wide := strings.Repeat("a wide line, ", 60)
	turns := func(l *made.Log, n int, about string) *made.Log {
		return l.Many(n, func(k int) {
			l.Asked(fmt.Sprintf("Count %s %d.", about, k+1)).Said(fmt.Sprintf("Counted %s %d: %s", about, k+1, wide))
		})
	}
	summary := func(n int) string {
		return fmt.Sprintf("%d. Summary %d: %s", n, n, strings.Repeat(fmt.Sprintf("fact %d, ", n), 900))
	}
	one := turns(o.builder("s1", "one", clock(9, 0)), 30, "plums").HandedBack("The plums are done.")
	two := o.builder("s1", "two", clock(10, 0))
	for n := range 5 {
		turns(two, 20, fmt.Sprintf("early%d", n)).Compacted(summary(n))
	}
	turns(two, 40, "pears").HandedBack("The pears are done.")
	three := turns(o.builder("s1", "three", clock(11, 0)), 20, "nuts")
	doc, _, _ := o.render(charge.Lineage{}, three.Path, "--parts", "8")
	if n := len(parts.Cut(doc)); holds(doc) != "two three" || strings.Count(doc, "Counted pears ") != 40 || n > 8 || strings.Contains(doc, "**Left out for length.**") {
		t.Errorf("8 parts hold %q in %d, %d of the pears", holds(doc), n, strings.Count(doc, "Counted pears "))
	}
	if strings.Contains(doc, "Summary 2:") || !strings.Contains(doc, "Summary 0:") || !strings.Contains(doc, "Summary 4:") ||
		!strings.Contains(doc, "3 of the 5 summaries the session headers count are not in this document, to keep it within the size it was given") {
		t.Error("of its summaries, not the first and the newest alone are left, with a note on the rest")
	}
	doc, _, _ = o.render(charge.Lineage{}, three.Path, "--parts", "6")
	if holds(doc) != "three" || strings.Count(doc, "Counted nuts ") != 20 || strings.Contains(doc, "**Left out for length.**") {
		t.Errorf("6 parts hold %q", holds(doc))
	}
	doc, _, _ = o.render(charge.Lineage{}, one.Path, "--parts", "2")
	if n := strings.Count(doc, "Counted plums "); holds(doc) != "one" || n == 30 || n < 5 || !strings.Contains(doc, "**Left out for length.**") || !strings.Contains(doc, "Counted plums 30:") {
		t.Errorf("2 parts hold %q, %d of the plums", holds(doc), n)
	}
}

// TestALineageIsReadAsFarAsItIsGiven: the hooks give the logs, in order, each as
// far as it had been written: an agent messaged again while its work is being
// handed on hands on what it had done. The names they are given are none a
// person gave, so a log the walk doesn't reach gives nothing.
func TestALineageIsReadAsFarAsItIsGiven(t *testing.T) {
	o := newOrchard(t)
	size := func(l *made.Log) int64 {
		info, err := os.Stat(l.Path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	far := o.builder("s1", "far", clock(8, 0)).Turns(1500, "far").HandedBack("The far are done.")
	one := o.builder("s1", "one", clock(9, 0)).Turns(3, "figs").HandedBack("The figs are done.")
	oneThen := size(one)
	two := o.builder("s1", "two", clock(10, 0)).Turns(3, "nuts")
	lineage := charge.Lineage{Ended: []charge.Agent{{Upto: logs.Upto{Path: far.Path, Size: size(far)}, Began: clock(8, 0), Ended: far.Now()},
		{Upto: logs.Upto{Path: one.Path, Size: oneThen}, Began: clock(9, 0), Ended: one.Now()},
		{Upto: logs.Upto{Path: two.Path, Size: size(two)}, Began: clock(10, 0), Ended: two.Now()}}}
	one.Asked("One more thing.").Said("On it.")
	doc, whole, _ := o.render(lineage, "--parts", "40")
	for name, d := range map[string]string{"document": doc, "whole record": whole} {
		if holds(d) != "one two" || strings.Contains(d, "One more thing.") || strings.Count(d, "Counted ") != 6 {
			t.Errorf("the %s holds %q:\n%s", name, holds(d), d)
		}
	}
	// In their order, whatever it is.
	if doc, _, _ := o.render(charge.Lineage{Ended: []charge.Agent{lineage.Ended[2], lineage.Ended[1]}}, "--parts", "40"); holds(doc) != "two one" {
		t.Errorf("in the order given: %q", holds(doc))
	}
}

// TestSessionsAPersonNamesAllGoIn: by when they started; one the size doesn't
// reach by its summaries, and by what it says of the rest.
func TestSessionsAPersonNamesAllGoIn(t *testing.T) {
	o := newOrchard(t)
	first := made.Session(t, o.folder, "5e551011-0000-4000-8000-00000000000a", o.dir).At(clock(9, 0)).Turns(300, "plums").
		Compacted("1. Plums were counted.").Turns(300, "pears")
	second := made.Session(t, o.folder, "5e551011-0000-4000-8000-00000000000b", o.dir).At(clock(10, 0)).Turns(700, "nuts")
	doc, whole, _ := o.render(charge.Lineage{}, second.Path, first.Path)
	if got := holds(doc); got != strings.TrimSuffix(filepath.Base(first.Path), ".jsonl")+" "+strings.TrimSuffix(filepath.Base(second.Path), ".jsonl") {
		t.Errorf("it holds %q", got)
	}
	if strings.Contains(doc, "Counted pears") || !strings.Contains(doc, "1. Plums were counted.") || strings.Count(doc, "Counted nuts ") != 700 ||
		!strings.Contains(doc, "- summaries: 1 standing in for its record; its work after the newest of them is not in this document\n") {
		b, _ := body(doc)
		t.Errorf("the first session, out of reach:\n%s", b[:min(len(b), 1500)])
	}
	if strings.Count(whole, "Counted ") != 1300 {
		t.Errorf("the whole record holds %d counts", strings.Count(whole, "Counted "))
	}
}

// TestTheNameIsTheSessionsNamed: a document is named for the session a person
// named, though its lineage comes before it, and with -n for that name.
func TestTheNameIsTheSessionsNamed(t *testing.T) {
	o := newOrchard(t)
	o.builder("s1", "one", clock(9, 0)).Asked("Build one.").HandedBack("One.")
	two := o.builder("s1", "two", clock(10, 0)).Asked("Build two.").HandedBack("Two.")
	out := filepath.Join(o.root, "out") + string(filepath.Separator)
	for _, args := range [][]string{{two.Path, "-o", out}, {two.Path, "--last", "1", "-n", "Made Name", "-o", out}} {
		if code, _, notes := run(args...); code != 0 {
			t.Fatalf("%q: exit %d: %s", args, code, notes)
		}
	}
	for _, name := range []string{"orchard_agent-two+1_transcript.md", "orchard_agent-two+1_transcript_all.md",
		"made-name_agent-two_transcript_last-1.md", "made-name_agent-two_transcript_all.md"} {
		if _, err := os.Stat(filepath.Join(out, name)); err != nil {
			t.Error(err)
		}
	}
}

// TestAHandoverStandsAsALineWhateverItsShape: what an agent was handed is not
// repeated, as transcripts are handed on now, as they were while they ended
// with a resume line, and as they were with a label on each part.
func TestAHandoverStandsAsALineWhateverItsShape(t *testing.T) {
	now := "# Context for continuing this work\n\nmade up\n\n# Session: Build one.\n- session: `agent-one`\n\n\U000025CF Handed on."
	for name, handed := range map[string]string{
		"now":      now,
		"before":   now + "\n\n[Claude Resuming...]",
		"labelled": "[The transcript of the planner before you, part 1 of 1]\n" + now + "\n\n[Claude Resuming...]",
	} {
		t.Run(name, func(t *testing.T) {
			o := newOrchard(t)
			o.builder("s1", "one", clock(9, 0)).Asked("Build one.").HandedBack("One is built.")
			kind := "handover"
			if name == "labelled" {
				kind = "carry" // a hook that isn't pipefall's
			}
			two := o.builder("s2", "two", clock(10, 0)).Inserted("SubagentStart", kind, handed).Asked("Carry on.").Said("Continuing theta.")
			both, _, _ := o.render(charge.Lineage{}, two.Path)
			alone, _, _ := o.render(charge.Lineage{}, two.Path, "--last", "1")
			if holds(both) != "one two" || !strings.Contains(both, "agent-one is in this document]") {
				t.Errorf("the lineage:\n%s", both)
			}
			if holds(alone) != "two" || !strings.Contains(alone, "agent-one is not: `transcript \"") {
				t.Errorf("--last 1:\n%s", alone)
			}
			for _, doc := range []string{both, alone} {
				if strings.Count(doc, "[the transcript of 1 session it was handed, ") != 1 || strings.Contains(doc, "Handed on.") || strings.Contains(doc, "made up") ||
					strings.Contains(doc, "Resuming") || strings.Contains(doc, "the planner") || !strings.HasSuffix(doc, "\U000025CF Continuing theta.\n") {
					t.Errorf("the handover is not one line:\n%s", doc)
				}
			}
		})
	}
}
