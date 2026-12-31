package transcript

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/made"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/proc"
	"github.com/elijahmontenegro/pipefall/internal/render"
)

// written is a log as far as it is written now.
func written(t *testing.T, l *made.Log) logs.Upto {
	t.Helper()
	info, err := os.Stat(l.Path)
	if err != nil {
		t.Fatal(err)
	}
	return logs.Upto{Path: l.Path, Size: info.Size()}
}

// after is the lineage of an agent of the charge that has compacted, as the hooks find
// it then: what the charge's others have finished, and its own work.
func (o orchard) after(self *made.Log) charge.Lineage {
	o.t.Helper()
	now := self.Now().Add(time.Second)
	return charge.LineageOf(o.folder, "builder", self.ID, now).With(written(o.t, self), now)
}

// What an opening says of the record, and to whom.
const (
	yourOwn     = "This is the verbatim record of the sessions you are picking up. Treat it as your own prior\n"
	yourCharges = "This is the record of your charge: one role, carried by the agents before you and now by\nyou."
	yourBrief   = "Your brief comes after this record and says what to do now."
	yourWork    = "It ends with your own work, which continues from where it stops."
	yourSummary = "**It supersedes any compaction summary you were given.**"
	readRecord  = "The compaction summary you were given says to read the `.jsonl`"
)

// TestTheOpeningIsForItsReader: whose record it is, and what the reader holds beside it.
// A session or an agent that has compacted holds a summary of its own work, and a new
// agent of a charge a brief; and only what other agents of a charge did is told to one
// as its charge's.
func TestTheOpeningIsForItsReader(t *testing.T) {
	o := newOrchard(t)
	first := o.builder("s1", "first", clock(9, 0)).Asked("Plant the pears.").HandedBack("The pears are planted.")
	alone := o.after(first.Asked("Water them.").Compacted("1. Pears are planted."))
	first.HandedBack("The pears are watered.")
	second := o.builder("s2", "second", clock(10, 0)).Asked("Plant the plums.").Said("Digging.").Compacted("1. The plums are begun.")
	long := o.builder("s2", "long", clock(11, 0)).Turns(1100, "figs").Finished("The figs are picked, but one.").Compacted("1. Figs.").Said("On to the last fig.")
	session := made.Session(t, o.folder, "5e551011-0000-4000-8000-000000000004", o.dir).Turns(2, "nuts").Compacted("1. Nuts.")
	helper := made.Agent(t, o.folder, "s1", "helper", "reader", o.dir).At(clock(9, 0)).Turns(2, "leaves").Compacted("1. Leaves.")

	lineage := func(l *made.Log) charge.Lineage { return charge.Lineage{}.With(written(t, l), l.Now()) }
	for _, c := range []struct {
		who     string
		lineage charge.Lineage
		args    []string
		holds   string
		says    []string // of those above, what the opening says; the rest it doesn't
	}{
		{"a session that compacted", lineage(session), nil, "5e551011-0000-4000-8000-000000000004", []string{yourOwn, yourSummary, readRecord}},
		{"an agent of no charge that compacted", lineage(helper), nil, "helper", []string{yourOwn, yourSummary, readRecord}},
		{"an agent of a charge that compacted, the first of it", alone, nil, "first", []string{yourOwn, yourSummary, readRecord}},
		{"an agent of a charge that compacted, after others", o.after(second), nil, "first second", []string{yourCharges, yourWork, yourSummary, readRecord}},
		{"one whose own work leaves no room for the others'", o.after(long), []string{"--cap", "0"}, "long", []string{yourOwn, yourSummary, readRecord}},
		{"a new agent of a charge", charge.LineageOf(o.folder, "builder", "new", clock(10, 30)), nil, "first second", []string{yourCharges, yourBrief}},
		{"a new agent of a charge, after one", charge.LineageOf(o.folder, "builder", "new", clock(9, 30)), nil, "first", []string{yourCharges, yourBrief}},
		{"who names an agent of a charge", charge.Lineage{}, []string{second.Path}, "first second", []string{yourCharges, yourBrief}},
		{"who names an agent of no charge", charge.Lineage{}, []string{helper.Path}, "helper", []string{yourOwn, yourSummary, readRecord}},
		{"who names several agents of a charge", charge.Lineage{}, []string{first.Path, second.Path}, "first second", []string{yourOwn, yourSummary, readRecord}},
	} {
		doc, whole, _ := o.render(c.lineage, c.args...)
		if holds(doc) != c.holds || holds(whole) != c.holds {
			t.Errorf("%s: the document holds %q, the whole record %q, not %q", c.who, holds(doc), holds(whole), c.holds)
		}
		for _, words := range []string{yourOwn, yourCharges, yourBrief, yourWork, yourSummary, readRecord} {
			said := strings.Contains(strings.Join(c.says, "|"), words)
			if strings.Contains(doc, words) != said {
				t.Errorf("%s: %q is said: %v", c.who, words, !said)
			}
			// The whole record is the record too, and says of itself only that it is whole.
			if words != readRecord && strings.Contains(whole, words) != said {
				t.Errorf("%s: %q is said in the whole record: %v", c.who, words, !said)
			}
		}
		for what, text := range map[string]string{"document": doc, "whole record": whole} {
			if !strings.HasPrefix(text, logs.PreambleHeads[0]+"\n\nThis is the ") || !strings.HasSuffix(strings.SplitN(text, "\n\n# Session: ", 2)[0], closing) {
				t.Errorf("%s: the %s opens:\n%s", c.who, what, text[:min(len(text), 2000)])
			}
		}
	}
}

// said is what a document says at its end of one agent at work, that a session started
// and that last wrote at a time.
func said(id, by, wrote, told, then string) string {
	return "**Another agent of your charge, `agent-" + id + "`, is at work right now, on this task:**\n\n" + told + "\n\n" +
		"**That task is taken: don't continue it, redo it or undo it.** It isn't in this record, and what has\nbeen changed for it so far may already be in the files. " +
		"That agent was started by\n" + by + ", and last wrote on " + wrote + " UTC. " + then + "\n"
}

const (
	forANewAgent = "Your own task is in the brief\nthat follows. If that only says to carry on, or gives you a task that is taken, there is none for\nyou yet: say so in your report, and stop."
	forOneAtWork = "Go on with your own work."
	carryItOn    = "If it only says to carry on, continue the step this record ends on."
)

// TestWhoGoesOnIsToldWhoElseIsAtWork: a new agent of a charge is given every task that
// the charge has finished, those too of an agent that is on another now; and at the end,
// in front of its brief, which task that is, in the words it was told, which is not in
// the record. Its brief's "carry on" is not made to mean the step the record ends on, as
// that one can be taken. With no one at work, nothing is said, and it is.
func TestWhoGoesOnIsToldWhoElseIsAtWork(t *testing.T) {
	o := newOrchard(t)
	o.builder("s1", "first", clock(9, 0)).Asked("Plant the pears.").HandedBack("The pears are planted.")
	busy := o.builder("s1", "busy", clock(10, 0)).Asked("Plant the plums.").Said("Digging for plums.").HandedBack("The plums are planted.").
		Asked("Plant the figs.").HandedBack("The figs are planted.")
	next := func(at time.Time) charge.Lineage { return charge.LineageOf(o.folder, "builder", "new", at) }
	doc, _, _ := o.render(next(clock(10, 30)))
	if _, note := parted(doc); note != "" || !strings.Contains(doc, carryItOn) || !strings.HasSuffix(doc, "The figs are planted.\n") {
		t.Errorf("with no one at work:\n%s", doc)
	}

	busy.At(clock(11, 0)).Asked("Plant the nuts.\n\nIn two rows.").Said("Digging for nuts.").Asked("Make it three.").Said("Three rows, then.").At(clock(13, 0)).HandedBack("The nuts are planted.")
	doc, whole, _ := o.render(next(clock(12, 0)))
	const nuts = "\U0000276F Plant the nuts.\n\n  In two rows.\n\n\U0000276F Make it three."
	record, note := parted(doc)
	if holds(doc) != "first busy" || !strings.HasSuffix(record, "The figs are planted.") || strings.Count(doc, "The plums are planted.") != 1 || note != said("busy", "the session s1", "2026-03-01 at 11:00", nuts, forANewAgent) {
		t.Errorf("while one is on its third task, it holds %q and ends:\n%s", holds(doc), doc[max(0, len(doc)-1500):])
	}
	for what, text := range map[string]string{"the document": doc, "the whole record": whole} {
		if strings.Contains(text, "Digging for nuts.") || strings.Contains(text, "Three rows, then.") || strings.Contains(text, carryItOn) {
			t.Errorf("%s holds what has no report yet, or has the reader carry it on", what)
		}
	}
	if _, note := parted(whole); note != "" || strings.Contains(whole, "Plant the nuts.") {
		t.Errorf("the whole record speaks of a moment:\n%s", note)
	}

	// Two at work; one of them has finished nothing yet.
	o.builder("s2", "other", clock(11, 30)).Asked("Mend the fence.").Said("Measuring.").At(clock(14, 0)).HandedBack("The fence is mended.")
	os.MkdirAll(claude.SessionsList(), 0o755)
	os.WriteFile(filepath.Join(claude.SessionsList(), fmt.Sprintf("%d.json", os.Getpid())),
		fmt.Appendf(nil, `{"sessionId":"s2","kind":"interactive","name":"Orchard","procStart":"%d"}`, max(proc.Self().Start, 1)), 0o644)
	doc, _, _ = o.render(next(clock(12, 0)))
	want := "**2 other agents of your charge are at work right now, each on a task of its own:**\n\n`agent-busy`, started by the session s1, last wrote on 2026-03-01 at 11:00 UTC:\n\n" + nuts +
		"\n\n`agent-other`, started by the session \"Orchard\", last wrote on 2026-03-01 at 11:30 UTC:\n\n\U0000276F Mend the fence." +
		"\n\n**Those tasks are taken: don't continue them, redo them or undo them.** They aren't in this record,\nand what has been changed for them so far may already be in the files. " + forANewAgent + "\n"
	if _, note := parted(doc); holds(doc) != "first busy" || note != want {
		t.Errorf("two at work: it holds %q and ends:\n%s", holds(doc), note)
	}

	// One that has compacted goes on with its own work, and is told of the other.
	squeezed := o.builder("s1", "squeezed", clock(12, 30)).Asked("Water it all.").Said("Watering.").Compacted("1. Half watered.")
	doc, _, _ = o.render(o.after(squeezed))
	if _, note := parted(doc); holds(doc) != "first busy squeezed" || !strings.Contains(note, "`agent-busy`, started by the session s1, last wrote on 2026-03-01 at 11:00 UTC:\n\n"+nuts) || !strings.HasSuffix(note, " "+forOneAtWork+"\n") {
		t.Errorf("one that compacted: it holds %q and ends:\n%s", holds(doc), note)
	}
	// Who names an agent reads of what is over.
	if doc, _, _ = o.render(charge.Lineage{}, squeezed.Path); strings.Contains(doc, "at work right now") {
		t.Errorf("a person is told who is at work:\n%s", doc)
	}
}

// TestAChargeWithNothingFinishedYet: a second agent that starts while the first is on its
// first task has no record to go on from, and is told of the first all the same.
func TestAChargeWithNothingFinishedYet(t *testing.T) {
	o := newOrchard(t)
	o.builder("s1", "first", clock(9, 0)).Asked("Plant the pears.").Said("Digging.").At(clock(11, 0)).HandedBack("The pears are planted.")
	lineage := charge.LineageOf(o.folder, "builder", "second", clock(10, 0))
	if len(lineage.Ended) != 0 || len(lineage.Running) != 1 {
		t.Fatalf("%+v", lineage)
	}
	out := filepath.Join(t.TempDir(), "doc.md")
	w, err := Render(lineage, "--parts", "40", "-o", out)
	if err != nil || w.Document != out {
		t.Fatalf("%+v, %v", w, err)
	}
	data, _ := os.ReadFile(out)
	if want := logs.PreambleHeads[0] + "\n\n" + said("first", "the session s1", "2026-03-01 at 09:00", "\U0000276F Plant the pears.", forANewAgent); string(data) != want {
		t.Errorf("it is given:\n%s\nnot:\n%s", data, want)
	}
}

// TestWhatIsSaidOfOthersIsCountedInTheParts: a document kept within so many parts leaves
// out more of the oldest work to hold it, and never cuts it.
func TestWhatIsSaidOfOthersIsCountedInTheParts(t *testing.T) {
	o := newOrchard(t)
	o.builder("s1", "long", clock(9, 0)).Turns(900, "pears, one row after another, as many as there are").HandedBack("The pears are planted.")
	o.builder("s1", "busy", clock(10, 0)).Asked("Plant the plums.\n\n" + strings.Repeat("A long word on how to plant plums, and why.\n", 900)).Said("Digging.").At(clock(13, 0)).HandedBack("Done.")
	doc, _, _ := o.render(charge.LineageOf(o.folder, "builder", "new", clock(12, 0)), "--parts", "9")
	_, note := parted(doc)
	if n := len(parts.Cut(doc)); n > 9 || !strings.Contains(doc, "**Left out for length.**") || strings.Count(note, "how to plant plums, and why.") != 900 || !strings.HasSuffix(note, forANewAgent+"\n") {
		t.Errorf("%d parts, and it says %d times how to plant plums", n, strings.Count(note, "how to plant plums, and why."))
	}
}

// TestTheLastSummaryIsForWhoDoesNotHoldIt: where an agent stopped right after it
// compacted, its last summary is the last account of what was going on. The next agent
// is given it with the record; the agent itself was given it by Claude Code.
func TestTheLastSummaryIsForWhoDoesNotHoldIt(t *testing.T) {
	o := newOrchard(t)
	o.builder("s1", "first", clock(9, 0)).Asked("Plant the pears.").HandedBack("The pears are planted.")
	second := o.builder("s1", "second", clock(10, 0)).Asked("Plant the plums.").Said("Digging.").Compacted("1. Two of the plums are in.")
	const summary = "1. Two of the plums are in."
	if doc, _, _ := o.render(o.after(second)); strings.Contains(doc, summary) {
		t.Errorf("the agent is given its own summary again:\n%s", doc)
	}
	for who, lineage := range map[string]charge.Lineage{"the next agent": charge.LineageOf(o.folder, "builder", "next", time.Time{}), "a person": {}} {
		args := []string{}
		if len(lineage.Ended) == 0 {
			args = append(args, second.Path)
		}
		doc, whole, _ := o.render(lineage, args...)
		if !strings.HasSuffix(strings.TrimSpace(doc), summary) || !strings.Contains(doc, "- summaries: 1 at its end, where it stopped") {
			t.Errorf("%s is not given the summary at the end:\n%s", who, doc[max(0, len(doc)-900):])
		}
		if strings.Contains(whole, summary) {
			t.Errorf("%s: the whole record is every stretch, no summaries", who)
		}
	}
}

// TestEachNoteStandsWithItsMark: a note explains a mark, and is there only when the record
// holds it. What is said of reasoning stands in all, being of what is not there.
func TestEachNoteStandsWithItsMark(t *testing.T) {
	calls, elided, compacted, full, interrupted := "- **Tool calls appear only at the end", "- **`\U00002026` inside a tool call is content cut out of it**",
		"- **`\U000023BF Session compacted and summarized\U00002026` is where context was lost at the time.**", "- **`\U000023BF Context limit reached`, with no compaction under it,**",
		"- **`\U000023BF Interrupted by user`** ends a turn"
	reasoning, paths, several, summaries := "- **Reasoning is mostly not here.**", "- **Paths** are relative", "- **The sessions' headers stand together at the start, oldest first,**",
		"- **`### N of M` sections, where present,"
	for _, c := range []struct {
		name  string
		marks render.Marks
		want  []string
	}{
		{"none", render.Marks{Sessions: 1}, []string{reasoning}},
		{"calls", render.Marks{Sessions: 1, Calls: true}, []string{calls, reasoning}},
		{"content cut out", render.Marks{Sessions: 1, Elided: true}, []string{elided, reasoning}},
		{"a compaction", render.Marks{Sessions: 1, Compacted: true}, []string{compacted, reasoning}},
		{"a full context", render.Marks{Sessions: 1, Full: true}, []string{full, reasoning}},
		{"an interruption", render.Marks{Sessions: 1, Interrupted: true}, []string{interrupted, reasoning}},
		{"paths", render.Marks{Sessions: 1, Paths: true}, []string{reasoning, paths}},
		{"a sandbox's paths", render.Marks{Sessions: 1, Cloud: true}, []string{reasoning, paths}},
		{"several sessions", render.Marks{Sessions: 2}, []string{reasoning, several}},
		{"summaries", render.Marks{Sessions: 1, Summaries: true}, []string{reasoning, summaries}},
		{"all", render.Marks{Sessions: 3, Calls: true, Unreported: true, Elided: true, Paths: true, Cloud: true, Compacted: true, Forced: true, Full: true, Interrupted: true, Summaries: true},
			[]string{calls, elided, compacted, full, interrupted, reasoning, paths, several, summaries}},
	} {
		got := notes(c.marks)
		if len(got) != len(c.want) {
			t.Errorf("%s: %d notes, not %d: %q", c.name, len(got), len(c.want), got)
			continue
		}
		for i, note := range got {
			if !strings.HasPrefix(note, c.want[i]) {
				t.Errorf("%s: note %d is %q, not %q", c.name, i+1, note, c.want[i])
			}
		}
	}
	for _, c := range []struct {
		words string
		with  render.Marks
	}{
		{"In that step, each\n  command run with a description keeps its line, as `Bash(\U00002026)` and that description.", render.Marks{Calls: true, Unreported: true}},
		{"`\U000023BF Context limit\n  reached` above it means the break was forced", render.Marks{Compacted: true, Forced: true}},
		{"are a cloud sandbox, not the local machine.", render.Marks{Paths: true, Cloud: true}},
	} {
		without := c.with
		without.Unreported, without.Forced, without.Cloud = false, false, false
		if !strings.Contains(strings.Join(notes(c.with), "\n"), c.words) || strings.Contains(strings.Join(notes(without), "\n"), c.words) {
			t.Errorf("%q is not said with its mark alone", c.words)
		}
	}
}

// TestADocumentExplainsWhatItHolds: the notes go by the body as it is given: a session with
// nothing in it to explain says so by saying little; and what a limit leaves out of a
// document is not explained in it.
func TestADocumentExplainsWhatItHolds(t *testing.T) {
	o := newOrchard(t)
	plain := made.Session(t, o.folder, "5e551011-0000-4000-8000-000000000005", o.dir).Turns(3, "figs")
	doc, _, _ := o.render(charge.Lineage{}, plain.Path)
	front, _, _ := strings.Cut(doc, "\n# Session: ")
	if n := strings.Count(front, "\n- **"); n != 1 || !strings.Contains(front, "\n- **Reasoning is mostly not here.**") {
		t.Errorf("a plain session's transcript has %d notes:\n%s", n, front)
	}
	// What goes to fit the parts takes its note with it. The whole record keeps both.
	long := made.Session(t, o.folder, "5e551011-0000-4000-8000-000000000006", o.dir).Asked("Count the seeds.").Said("Counting.").Interrupted()
	long.Many(60, func(k int) {
		long.Asked(fmt.Sprintf("Count row %d.", k)).Said(strings.Repeat("a wide line, ", 90))
	})
	const interrupted = "- **`\U000023BF Interrupted by user`**"
	doc, whole, _ := o.render(charge.Lineage{}, long.Path, "--parts", "3")
	if strings.Contains(doc, interrupted) || !strings.Contains(doc, render.LeftOut) || !strings.Contains(whole, interrupted) {
		t.Errorf("a note on what was left out: in the document %v, in the whole record %v", strings.Contains(doc, interrupted), strings.Contains(whole, interrupted))
	}
	// Cut off by a full context, after a step that was reported on.
	stopped := o.builder("s1", "stopped", clock(9, 0)).Asked("Plant the pears.").RanFor("Dig the holes", "dig 4", "ok").HandedBack("The pears are planted.").
		Asked("Plant the plums.").RanFor("Dig two more", "dig 2", "ok").Said("Two holes are dug.").RanFor("Fetch the plums", "fetch plums", "ok").Failed("Prompt is too long")
	doc, _, _ = o.render(charge.LineageOf(o.folder, "builder", "next", time.Time{}))
	front, rest, _ := strings.Cut(doc, "\n# Session: ")
	for _, want := range []string{"This record ends partway through a step, with no report of it yet.", "with no compaction under it,** is where an agent stopped with\n  its context full"} {
		if !strings.Contains(front, want) {
			t.Errorf("no %q in front of what %s left:\n%s", want, stopped.ID, front)
		}
	}
	if strings.Contains(rest, "Dig the holes") || !strings.Contains(rest, "\U000023BF Bash(\U00002026) \U00002014 Dig two more\n\U000025CF Two holes are dug.\n\U000023BF Bash(fetch plums) \U00002014 Fetch the plums\n") {
		t.Errorf("what it was doing:\n%s", rest)
	}
	// Reported on since, it holds no such step.
	stopped.At(clock(12, 0)).Asked("Carry on.").HandedBack("The plums are planted.")
	doc, _, _ = o.render(charge.LineageOf(o.folder, "builder", "next", time.Time{}))
	if strings.Contains(doc, "Dig two more") || strings.Contains(doc, "This record ends partway") || !strings.Contains(doc, "with no compaction under it,**") {
		t.Errorf("a step reported on since:\n%s", doc)
	}
}

// TestWhatWhoeverActsIsToldIsInNoRecord: what pipefall says with a message, before a call
// or as a session is opened is of that moment. Claude Code keeps it in the log, where a
// hook put it, and shows it again itself. A transcript is read after, and has none of it:
// neither a restore, nor a handover, nor what a person renders, nor the whole record.
func TestWhatWhoeverActsIsToldIsInNoRecord(t *testing.T) {
	o := newOrchard(t)
	const twice, taken = "IMPORTANT: This session is running twice, which should never happen.", "Another agent of this charge is at work: `a1b2c3`"
	const over = "Only one copy of this session is left: this one. The warnings that it is running twice no longer hold."
	work := func(l *made.Log, what string) *made.Log {
		return l.Asked("Plant the "+what+".").Inserted("UserPromptSubmit", "tell", twice).
			Said("Digging for "+what+".").Inserted("PreToolUse", "tell", taken).Inserted("UserPromptSubmit", "tell", over).
			Add("attachment", map[string]any{"attachment": map[string]any{"type": "hook_system_message", "hookName": "SessionStart:resume", "hookEvent": "SessionStart",
				"toolUseID": "made", "content": "pipefall: this session is running twice."}}).
			Ran("dig", "ok").Finished("The " + what + " are planted.")
	}
	session := work(made.Session(t, o.folder, "5e551011-0000-4000-8000-000000000007", o.dir), "nuts").Compacted("1. Nuts.")
	work(session, "figs")
	first := work(o.builder("s1", "first", clock(9, 0)), "pears")
	second := work(o.builder("s1", "second", clock(10, 0)), "plums").Compacted("1. Plums.")
	work(second, "quinces")
	for what, c := range map[string]struct {
		lineage charge.Lineage
		args    []string
		holds   string
	}{
		"a session's restore":   {charge.Lineage{}.With(written(t, session), session.Now()), nil, "The figs are planted."},
		"an agent's restore":    {o.after(second), nil, "The quinces are planted."},
		"a handover":            {charge.LineageOf(o.folder, "builder", "next", time.Time{}), nil, "The quinces are planted."},
		"what a person renders": {charge.Lineage{}, []string{first.Path, "--verbose"}, "The pears are planted."},
	} {
		doc, whole, _ := o.render(c.lineage, c.args...)
		for where, text := range map[string]string{what: doc, what + "'s whole record": whole} {
			if !strings.Contains(text, c.holds) {
				t.Errorf("%s holds no %q", where, c.holds)
			}
			for _, words := range []string{"running twice", "Only one copy", "Another agent of this charge", "[inserted by the "} {
				if strings.Contains(text, words) {
					t.Errorf("%s holds %q:\n%s", where, words, text)
				}
			}
		}
	}
}
