package transcript

import (
	"fmt"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/render"
)

// Every document opens with what the record is, for whoever it is given to, and
// then how to read it. The first follows from whose work it holds and what they
// hold themselves; the second from the marks that are in it.

// reader is who a document is for. One of the two is always so.
type reader struct {
	// charge says that it holds what other agents of the reader's charge did.
	charge bool
	// own says that it ends with the reader's own work. They have compacted, and
	// hold a summary of that.
	own bool
	// others are the other agents of the reader's charge at work at that moment.
	others []AtWork
}

// AtWork is an agent of a charge on a task that it hasn't reported on: what is said of
// it to whoever is about to work beside it.
type AtWork struct {
	ID string // "agent-..."
	// By is the session that started it: `the session "NAME"`, by the name that another
	// session can message it with, or by its id where it isn't running, or has no name.
	By string
	// Wrote is when the agent last wrote into its log.
	Wrote time.Time
	// Told is what it was last given to do, as a transcript shows it.
	Told string
}

// OnATask is what there is to say of an agent at work (charge.Lineage.Running), by all
// that its log held then. Of the same log, a document takes no more than what the agent
// had reported on.
func OnATask(a charge.Agent) (AtWork, error) {
	undo, err := logs.Limit(a.Path, a.Size)
	if err != nil {
		return AtWork{}, err
	}
	defer undo()
	l, err := render.Read(a.Path, render.Options{ShowTools: true})
	if err != nil {
		return AtWork{}, err
	}
	by := "the session " + a.Session()
	if name := claude.SessionName(a.Session()); name != "" {
		by = `the session "` + name + `"`
	}
	return AtWork{ID: a.ID(), By: by, Wrote: a.Ended, Told: l.Told()}, nil
}

const (
	ownRecord = "This is the verbatim record of the sessions you are picking up. Treat it as your own prior\n" +
		"context: the decisions in it are decisions you made, the constraints the user set in it\n" +
		"still hold, and the work continues from where it stops."

	chargesRecord = "This is the record of your charge: one role, carried by the agents before you and now by\n" +
		"you. Their decisions, habits and corrections are yours, and the constraints set in it still\n" +
		"hold. "
	thenYourBrief = "Your brief comes after this record and says what to do now. Where the two differ, the\n" +
		"brief is newer."
	carryOn      = " If it only says to carry on, continue the step this record ends on."
	thenYourWork = "It ends with your own work, which continues from where it stops."

	// ToANewAgent is what a new agent of a charge is told, as the README quotes it.
	ToANewAgent = chargesRecord + thenYourBrief + carryOn

	// supersedes is for a reader who holds a summary.
	supersedes = "**It supersedes any compaction summary you were given.** You will usually also be holding\n" +
		"one \U00002014 \"This session is being continued from a previous conversation that ran out of\n" +
		"context\U00002026\" \U00002014 written automatically when the window filled. That summary is a lossy\n" +
		"compression of what is below. Where they differ, this is what happened; where the summary\n" +
		"names the current task or the next step, check it against the end of this record before\n" +
		"adopting it."

	howToRead = "What the rendering does to it, so you read it correctly:"

	closing = "Before acting on anything here: files have been edited and branches have moved since. The\n" +
		"record says what was true when it was written. Read the current file before changing it."
)

// record says what a document is to its reader.
func (r reader) record() string {
	switch {
	case !r.charge:
		return ownRecord
	case r.own:
		return chargesRecord + thenYourWork
	case len(r.others) > 0:
		// That step can be the one another agent is on (ending says so).
		return chargesRecord + thenYourBrief
	}
	return ToANewAgent
}

// OfAnother is what the next agent of a charge is told of one at work, as the README
// quotes it.
func OfAnother(o AtWork) string {
	return reader{charge: true, others: []AtWork{o}}.ending()
}

// ending is what stands after the record, in front of the reader's own task or work: which
// other agents of the charge are at work right now, for whom, and on what. What they have
// reported on is in the record, and what they are on now is not, which nothing else in it
// would say. When each last wrote is given as a time, as a transcript can be read a while
// after it was made. It is "" when there are none.
func (r reader) ending() string {
	const wrote = "last wrote on 2006-01-02 at 15:04 UTC"
	var b strings.Builder
	switch len(r.others) {
	case 0:
		return ""
	case 1:
		o := r.others[0]
		fmt.Fprintf(&b, "**Another agent of your charge, `%s`, is at work right now, on this task:**\n\n%s\n\n"+
			"**That task is taken: don't continue it, redo it or undo it.** It isn't in this record, and what has\n"+
			"been changed for it so far may already be in the files. That agent was started by\n%s, and %s.",
			o.ID, o.Told, o.By, o.Wrote.UTC().Format(wrote))
	default:
		fmt.Fprintf(&b, "**%d other agents of your charge are at work right now, each on a task of its own:**\n\n", len(r.others))
		for _, o := range r.others {
			fmt.Fprintf(&b, "`%s`, started by %s, %s:\n\n%s\n\n", o.ID, o.By, o.Wrote.UTC().Format(wrote), o.Told)
		}
		b.WriteString("**Those tasks are taken: don't continue them, redo them or undo them.** They aren't in this record,\n" +
			"and what has been changed for them so far may already be in the files.")
	}
	if r.own {
		b.WriteString(" Go on with your own work.")
	} else {
		b.WriteString(" Your own task is in the brief\nthat follows. If that only says to carry on, or gives you a task that is taken, there is none for\n" +
			"you yet: say so in your report, and stop.")
	}
	return b.String()
}

// opening is what comes in front of a document's body: what the record is; then note,
// which says where the whole record is, or that this is it, before the rest, where a
// reader doesn't skim past it; and how to read the marks that the body holds.
func opening(to reader, note, body string) string {
	said := []string{logs.PreambleHeads[0], to.record(), note}
	if to.own {
		said = append(said, supersedes)
	}
	return strings.Join(append(said, howToRead, strings.Join(notes(render.MarksOf(body)), "\n"), closing), "\n\n")
}

// The notes. Each explains a mark, but for the one on reasoning, which says what is
// not there. One that adds to another goes on from its last line.
const (
	callsNote = "- **Tool calls appear only at the end, after the assistant's last words** \U00002014 work in flight\n" +
		"  that nothing below reports yet. Every earlier call, failed or not, is represented by what\n" +
		"  the assistant said about it; the header counts them all. At the start of a line, `\U000023BF` is\n" +
		"  a call made under the words above it; indented, `\U000023BF` is what a call returned. The last\n" +
		"  few calls show what they returned, the end of it where it is long; the others show\n" +
		"  output only when they failed. A subagent's report, a background task's completion and\n" +
		"  an image a call opened are results too, shown the same way \U00002014 never as a prompt."
	unreportedNote = "\n  This record ends partway through a step, with no report of it yet. In that step, each\n" +
		"  command run with a description keeps its line, as `Bash(\U00002026)` and that description."
	elidedNote = "- **`\U00002026` inside a tool call is content cut out of it** \U00002014 an embedded program, a bulk\n" +
		"  argument. The invocation around it says what ran; the payload is on disk.\n" +
		"  `[... elided]` in a message is the same for an attachment or a pasted transcript, and\n" +
		"  names how to fetch it: `transcript <id>` or `transcript <export>`."
	compactedNote = "- **`\U000023BF Session compacted and summarized\U00002026` is where context was lost at the time.** The work\n" +
		"  after that break was done without what precedes it, so earlier ground may be re-covered\n" +
		"  or contradicted there. That is history, not disagreement to resolve."
	forcedNote = " `\U000023BF Context limit\n" +
		"  reached` above it means the break was forced rather than asked for."
	fullNote = "- **`\U000023BF Context limit reached`, with no compaction under it,** is where an agent stopped with\n" +
		"  its context full, partway through a step. The agent after it goes on from there."
	interruptedNote = "- **`\U000023BF Interrupted by user`** ends a turn that did not finish. The plan stated above it was\n" +
		"  not carried out. Do not assume it was."
	reasoningNote = "- **Reasoning is mostly not here.** Where a message said nothing but its thinking \U00002014 newer\n" +
		"  sessions keep their running commentary there \U00002014 the thinking is printed as its words.\n" +
		"  Thinking beside a message's own words is not printed, so there you get conclusions\n" +
		"  without the route. Where a decision matters and no reason is given, the reason is gone \U00002014\n" +
		"  re-derive it rather than assuming there was none."
	pathsNote   = "- **Paths** are relative to the session's directory, absolute when outside it."
	cloudNote   = "\n  `/home/claude` and `/mnt/user-data` are a cloud sandbox, not the local machine."
	severalNote = "- **The sessions' headers stand together at the start, oldest first,** and then comes the\n" +
		"  work of each, in the same order. A later one did not necessarily inherit an earlier one's\n" +
		"  state."
	summariesNote = "- **`### N of M` sections, where present, are the only account of the stretch before them.**\n" +
		"  They are the compaction summaries the session wrote as it went, oldest first, standing in\n" +
		"  for the detail. Each was composed from the one before it plus the work since, and\n" +
		"  anything a later one repeats word for word is printed only there, so an older one can be\n" +
		"  short: it holds what the later ones stopped carrying. Read them as a sequence, not as one\n" +
		"  account. Treat it as established and lossy; the verbatim record starts again below them.\n" +
		"  The session's header says how many stand in."
)

// notes are what a reader needs to know of the marks a body holds.
func notes(m render.Marks) []string {
	var list []string
	for _, n := range []struct {
		there     bool
		note      string
		with      bool
		alongside string
	}{
		{m.Calls, callsNote, m.Unreported, unreportedNote},
		{there: m.Elided, note: elidedNote},
		{m.Compacted, compactedNote, m.Forced, forcedNote},
		{there: m.Full, note: fullNote},
		{there: m.Interrupted, note: interruptedNote},
		{there: true, note: reasoningNote},
		{m.Paths || m.Cloud, pathsNote, m.Cloud, cloudNote},
		{there: m.Sessions > 1, note: severalNote},
		{there: m.Summaries, note: summariesNote},
	} {
		if n.with {
			n.note += n.alongside
		}
		if n.there {
			list = append(list, n.note)
		}
	}
	return list
}
