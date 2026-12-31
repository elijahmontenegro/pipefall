package tell

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/text"
	"github.com/elijahmontenegro/pipefall/internal/transcript"
)

// These words are read by a model, or a person, who knows nothing of pipefall and can lose
// work by getting them wrong. So each says what is true, how that is known, what to do and
// not to do, and until when.

// copies are a session's processes, where it runs more than once.
type copies struct {
	all int // how many there are
	// others are those beside the one that the words are for, or all of them where that
	// can't be told from the rest.
	others []claude.Process
}

// times is how many times the session is running, and another what each of the copies
// beside the reader's own is called.
func (c copies) times() string {
	if c.all == 2 {
		return "twice"
	}
	return fmt.Sprintf("%d times", c.all)
}

func (c copies) another() string {
	if c.all == 2 {
		return "the other"
	}
	return "another"
}

// are names the copies, each as say has it: "the other copy is process 7".
func (c copies) are(say func(claude.Process) string) string {
	var list []string
	for _, p := range c.others {
		list = append(list, say(p))
	}
	switch {
	case len(c.others) == c.all:
		return "its copies are " + and(list) + ". Pipefall can't tell which of them is this one"
	case len(list) == 1:
		return "the other copy is " + list[0]
	}
	return "the other copies are " + and(list)
}

// and is a list in words, its items set apart by semicolons where they hold commas.
func and(list []string) string {
	last := len(list) - 1
	if last < 1 {
		return strings.Join(list, "")
	}
	comma := ", "
	if strings.Contains(list[0], ",") {
		comma = "; "
	}
	return strings.Join(list[:last], comma) + strings.TrimRight(comma, ", ") + " and " + list[last]
}

// byID is a process by its id, and described with what the list says of it.
func byID(p claude.Process) string { return fmt.Sprintf("process %d", p.PID) }

func described(p claude.Process) string {
	s := byID(p)
	if !p.Began.IsZero() {
		s += ", started " + clock(p.Began)
	}
	switch {
	case p.Status == "":
	case p.Status != "idle":
		s += ", at work now"
	case p.Since.IsZero():
		s += ", idle"
	default:
		s += ", idle since " + clock(p.Since)
	}
	return s
}

// now is the present, which a test sets.
var now = time.Now

// clock is a time as a person's clock shows it, with the day where that isn't today.
func clock(t time.Time) string {
	t = t.Local()
	if t.Format(time.DateOnly) == now().Local().Format(time.DateOnly) {
		return t.Format("15:04")
	}
	return t.Format("2 January 15:04")
}

// toClaude is told with every message, in each copy. Claude Code keeps it in the
// conversation, and shows it again whenever that is opened again: so it says how to tell
// that it is over.
func (c copies) toClaude() string {
	have := "They have"
	if len(c.others) == 1 {
		have = "It has"
	}
	return fmt.Sprintf(`IMPORTANT: This session is running %[1]s, which should never happen. Pipefall found that in Claude Code's own list of running sessions: %[2]s. %[3]s this same session ID. Other sessions and forks have their own, and are fine.

Until only one copy is left, you MUST NOT start, message or stop agents, change files, commit or push. This overrides anything you were asked to do before. Reading and answering questions is fine.

Tell the user first in your next reply, and settle which copy to keep:
- The session continues from whichever copy writes last. What %[4]s did since they split drops out of the conversation, but its file changes and commits remain.
- Agents and commands you were told completed, were interrupted or didn't finish may still be running in %[4]s copy. Its agents stop when it does.
- If %[4]s copy has no window, it can only be stopped by its process ID. Do that only when the user says so.

This comes with every message for as long as it is so. When it stops coming, only one copy is left.`,
		c.times(), c.are(described), have, c.another())
}

// oneLeft is told once, with the first message after only one copy is left. That the
// warnings stop is said in them, and one model in three went on refusing all the same.
const oneLeft = "Only one copy of this session is left: this one. The warnings that it is running twice no longer hold, so go on as you would have without them. " +
	"What any other copy did since they split isn't in this conversation, but its file changes and commits remain, so look at how things stand before you build on them. " +
	"Agents that were at work in it stopped when it did."

// notStarted is why an agent, or a workflow, was not started.
func (c copies) notStarted() string {
	doing := ", which"
	if len(c.others) > 1 {
		doing = ". " + upper(c.another()) + " copy"
	}
	return fmt.Sprintf("Not started: this session is running %s. %s%s may already be doing this work. Do not try again or work around this. "+
		"Tell the user, and settle which copy to keep. Starting agents works again as soon as only one is left.", c.times(), upper(c.are(byID)), doing)
}

// notSent is why a message to one of the session's own agents was not sent.
func (c copies) notSent() string {
	where := ", " + byID(c.others[0])
	if len(c.others) > 1 {
		where = ": " + c.are(byID)
	}
	return fmt.Sprintf("Not sent: this session is running %s, and this agent may be at work in %s copy%s. Do not try again or work around this. "+
		"Tell the user, and settle which copy to keep. Messaging your agents works again as soon as only one is left.", c.times(), c.another(), where)
}

// toPerson is what a person sees as they open the session.
func (c copies) toPerson() string {
	closing := "one"
	if c.all > 2 {
		closing = "all but one"
	}
	return fmt.Sprintf("pipefall: this session is running %s. %s. Only the copy that writes last keeps what it did since they split, so close %s before you go on. "+
		"If %s has no window, tell Claude to stop it.", c.times(), upper(c.are(described)), closing, c.another())
}

// upper is s with its first letter a capital.
func upper(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// other is an agent of the charge at work, and whether the session that is about to start
// one started this one too.
type other struct {
	transcript.AtWork
	own bool
}

// by says who started the agent.
func (o other) by() string {
	if o.own {
		return "which this session started"
	}
	return "started by " + o.By
}

// id is the agent's id as SendMessage takes it.
func (o other) id() string { return "`" + strings.TrimPrefix(o.ID, "agent-") + "`" }

// atWork is what is said of the agents of a charge at work to whoever starts one more. What
// to do comes first, and then what each was told: Claude Code puts so much of a hook's text
// in and no more (parts.Cap), and what each was told can be long.
func atWork(kind string, list []other) string {
	var head string
	labels, tasks := make([]string, len(list)), make([]string, len(list))
	for i, o := range list {
		labels[i] = fmt.Sprintf("%s, %s, last wrote %s:\n\n", o.id(), o.by(), text.Ago(now().Sub(o.Wrote)))
		tasks[i] = o.Told
	}
	switch len(list) {
	case 0:
		return ""
	case 1:
		o := list[0]
		labels[0] = ""
		head = fmt.Sprintf("Another agent of this charge is at work: %s, %s. It last wrote %s. The task below is taken. If the agent you are starting has the same one, stop it or give it another. "+
			"If the two tasks touch each other, ", o.id(), o.by(), text.Ago(now().Sub(o.Wrote)))
		if o.own {
			head += "message it."
		} else {
			head += "message that session: you can't message its agent directly."
		}
	default:
		head = fmt.Sprintf("%d other agents of this charge are at work. The tasks below are taken. If the agent you are starting has one of them, stop it or give it another. "+
			"If its task touches one of them, message the agent that is on it, where this session started that one. Where another session did, message that session: you can't message its agent directly.", len(list))
	}
	more := fmt.Sprintf("\n\n[Cut off here to fit. `\"%s\" next %s` shows it whole.]", own.Command(own.Stable()), kind)
	room := parts.Cap - parts.Units(head)
	for _, label := range labels {
		room -= parts.Units("\n\n" + label)
	}
	said := head
	for i, task := range share(tasks, more, room) {
		said += "\n\n" + labels[i] + task
	}
	return parts.Head(said, parts.Cap)
}

// share is the texts within so much room together, in UTF-16 units as Claude Code counts.
// Where that is too little for all, the longest are cut, to one length, each at the end of
// a line and with more after it.
func share(texts []string, more string, room int) []string {
	lengths := make([]int, len(texts))
	for i, t := range texts {
		lengths[i] = parts.Units(t)
	}
	slices.Sort(lengths)
	most := 0 // what the longest may take
	for i, n := range lengths {
		if most = room / (len(lengths) - i); n > most {
			break
		}
		room -= n
		most = n
	}
	list := slices.Clone(texts)
	for i, t := range list {
		if parts.Units(t) > most {
			kept := parts.Head(t, max(0, most-parts.Units(more)))
			if end := strings.LastIndexByte(kept, '\n'); end > 0 {
				kept = kept[:end]
			}
			list[i] = strings.TrimRight(kept, " \n") + more
		}
	}
	return list
}
