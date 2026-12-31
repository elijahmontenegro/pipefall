package charge

import (
	"slices"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/logs"
)

// The lineage of a charge is the work an agent of it goes on from: every other
// agent of the charge in the project, whichever session started it, in the
// order they ended; and, for an agent that has compacted, its own work after
// theirs. Agents of one charge may run side by side, so it is taken from their
// logs' times, never from which agent was handed which.
//
// Only finished work is in it, and a task is what is finished, not an agent: one agent
// can do several, one after another. So of an agent still running, its log is in it as
// far as its last report. The task it is on since is left out until it has reported on
// that too, and the lineage names the agent (Running), so that whoever goes on from it
// can be told. It is running only when all three hold:
//
//   - its own log shows no end: its last message hands no work back
//     (logs.HandsBack), ends no turn (end_turn), and is no API failure (its
//     context full, a usage limit, a safeguard) and no interruption. An end
//     after which the agent was messaged again is no end;
//   - the session that started it has recorded no end for it since, nor the run
//     of the workflow that did;
//   - that session is still running, as Claude Code lists it, in the process that the
//     agent works in, the one that started it or sent it its last message; or it is a
//     background session, whose agents go along from one process to the next.
//
// Where any of that is missing or can't be read, the agent has ended: work a
// restart cut off is never lost. How long ago an agent wrote something decides
// nothing.

// Agent is one agent of a charge, its log as far as it had been written at the
// time asked about, or, of one still at work then, as far as its last report.
type Agent struct {
	logs.Upto
	// Began is when the agent started, with the work before it in its context.
	Began time.Time `json:"began"`
	// Compacted is when it last compacted, and was given the work before it again;
	// zero where it never did, or where that can't be the last time the lineage
	// filled a context (fill).
	Compacted time.Time `json:"compacted,omitzero"`
	// Ended is the time of the log's last record then: the agent's end, once
	// it has ended; for the finished work of one still at work, its last report.
	Ended time.Time `json:"ended"`
}

// ID is the agent's id with its prefix, as its log is named: "agent-...".
func (a Agent) ID() string { return claude.Stem(a.Path) }

// Session is the id of the session that started the agent, whose folder holds
// its log.
func (a Agent) Session() string { return claude.Stem(claude.SessionLog(a.Path)) }

// Lineage is the work a conversation goes on from, as it stood at one time. For an
// agent of a charge, that is the charge's agents, and once it has compacted, itself
// after them. A session, or an agent with no charge, goes on from its own log
// alone.
type Lineage struct {
	// Ended is the work that had ended, by agent, each with a reply of its own,
	// in the order it ended, the newest last: of one still at work, as far as its last
	// report.
	Ended []Agent `json:"ended"`
	// Running are the agents still at work then, with all that they had written. The
	// task each is on is in no one's record until it ends.
	Running []Agent `json:"running,omitempty"`
	// Own says that the last in Ended is the conversation itself, which has
	// compacted and goes on.
	Own bool `json:"own,omitempty"`
}

// Any reports whether there is anything to tell who goes on from the lineage: work that
// has ended, or a task that another is on.
func (l Lineage) Any() bool { return len(l.Ended)+len(l.Running) > 0 }

// Newest is how many of the agents in Ended, the last of them, hold the newest
// work of the lineage: everything that ended since the lineage last filled a
// context. That was when an agent that has itself ended last started, or
// compacted, whichever came last: what ended before it, that agent went on from.
// The conversation itself counts among them, as what ended before its own last
// compaction was given to it then. An agent still on its first task doesn't count: it
// was handed the work, but no one can go on from it yet. So agents one after another
// give 1, the agent before; and however many ran side by side, no finished task is
// passed over, since the first to start or compact after its end finds it here.
func (l Lineage) Newest() int {
	filled := l.filled()
	n := 0
	for n < len(l.Ended) && !l.Ended[len(l.Ended)-1-n].Ended.Before(filled) {
		n++
	}
	return n
}

// filled is when an agent in Ended last had its context filled with the work
// before it.
func (l Lineage) filled() (at time.Time) {
	for _, a := range l.Ended {
		for _, t := range []time.Time{a.Began, a.Compacted} {
			if t.After(at) {
				at = t
			}
		}
	}
	return at
}

// fill finds when the agents last compacted, where that can be the last time the
// lineage filled a context: from the one that ended last back, until one ended
// before that. A charge has more agents every day, and their logs are not read
// through for it. In a lineage of one nothing rests on it.
func (l Lineage) fill() Lineage {
	for i := len(l.Ended) - 1; i >= 0 && len(l.Ended) > 1; i-- {
		filled := l.filled()
		if !l.Ended[i].Ended.After(filled) {
			break
		}
		if at := lastCompaction(l.Ended[i].Upto, filled); !at.IsZero() {
			l.Ended[i].Compacted = at
		}
	}
	return l
}

// With is the lineage of a conversation that has compacted: its own log after the
// charge's agents, as far as it had been written at a time.
func (l Lineage) With(log logs.Upto, at time.Time) Lineage {
	l.Ended = append(l.Ended, Agent{Upto: log, Began: logs.Began(log.Path), Ended: at})
	l.Own = true
	return l.fill()
}

// LineageOf is the lineage of the charge agentType in a project, given by its
// folder of sessions, as it stood at a time, or as it stands now when at is
// zero. itself is the agent that goes on from it, which is never in it here (With);
// "" when none does.
func LineageOf(projectFolder, agentType, itself string, at time.Time) Lineage {
	list := claude.AgentLogs(projectFolder)
	if itself != "" {
		list = slices.DeleteFunc(list, func(log string) bool { return claude.Stem(log) == "agent-"+itself })
	}
	stands := make([]*stand, len(list))
	claude.AtOnce(len(list), func(i int) {
		if claude.AgentType(list[i]) == agentType {
			stands[i] = standOf(list[i], at)
		}
	})
	var l Lineage
	for _, s := range stands {
		switch {
		case s == nil || s.Size == 0 || !s.begun: // or started a moment ago, and told nothing yet
		case s.running():
			l.Running = append(l.Running, s.Agent)
			if done, ok := s.finished(); ok {
				l.Ended = append(l.Ended, done)
			}
		case s.replied:
			l.Ended = append(l.Ended, s.Agent)
		}
	}
	byEnd := func(a, b Agent) int {
		if c := a.Ended.Compare(b.Ended); c != 0 {
			return c
		}
		return strings.Compare(a.Path, b.Path)
	}
	slices.SortFunc(l.Ended, byEnd)
	slices.SortFunc(l.Running, byEnd)
	return l.fill()
}

// Of is the lineage an agent's log ends, as it stood when that agent ended:
// the work the next agent went on from. It ends with the agent itself, even
// one still running. ok is false when the log is not an agent's of a charge.
func Of(log string) (l Lineage, ok bool) {
	if !claude.IsAgent(log) {
		return Lineage{}, false
	}
	agentType, folder := claude.AgentType(log), claude.ProjectFolder(log)
	if agentType == "" || Find(agentType, claude.ProjectOf(folder, log)) == nil {
		return Lineage{}, false
	}
	self := standOf(log, time.Time{})
	if self == nil || self.Size == 0 {
		return Lineage{}, false
	}
	l = LineageOf(folder, agentType, strings.TrimPrefix(self.ID(), "agent-"), self.Ended)
	l.Ended = append(l.Ended, self.Agent)
	return l.fill(), true
}
