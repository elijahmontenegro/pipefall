package charge

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/logs"
)

// The lineage of a charge is the work its next agent goes on from: every
// agent of the charge in the project, whichever session started it, in the
// order they ended. Agents of one charge may run side by side, so it is taken
// from their logs' times, never from which agent was handed which.
//
// Only work that has ended is in it. An agent still running is left out until
// it ends, and then goes in whole. It is running only when all three hold:
//
//   - its own log shows no end: its last message is no report handed back
//     (SubagentHandback), no turn ended (end_turn), no API failure (its
//     context full, a usage limit, a safeguard) and no interruption. An end
//     after which the agent was messaged again is no end;
//   - the session that started it has recorded no end for it since;
//   - that session is still running, as Claude Code lists it.
//
// Where any of that is missing or can't be read, the agent has ended: work a
// restart cut off is never lost. How long ago an agent wrote something decides
// nothing.

// Agent is one agent of a charge, its log as far as it had been written at the
// time asked about.
type Agent struct {
	logs.Upto
	// Began is when the agent started, with the work before it in its context.
	Began time.Time `json:"began"`
	// Ended is the time of the log's last record then: the agent's end, once
	// it has ended.
	Ended time.Time `json:"ended"`
}

// ID is the agent's id with its prefix, as its log is named: "agent-...".
func (a Agent) ID() string { return claude.Stem(a.Path) }

// Session is the id of the session that started the agent, whose folder holds
// its log.
func (a Agent) Session() string { return filepath.Base(filepath.Dir(filepath.Dir(a.Path))) }

// Lineage is a charge's agents in a project, as they stood at one time. A
// session, which goes on from its own log alone, is a lineage of one.
type Lineage struct {
	// Ended are the agents whose work had ended, each with a reply of its own,
	// in the order they ended, the newest last.
	Ended []Agent `json:"ended"`
	// Running are the agents still at work then, left out until they end.
	Running []Agent `json:"running,omitempty"`
}

// Newest is how many of the agents in Ended, the last of them, hold the newest
// work of the lineage: everything that ended since the lineage last filled a
// context. That was the last start of an agent that has itself ended: what
// ended before it, some agent went on from. An agent still running doesn't count:
// it was handed the work, but no one can go on from it yet. So agents one after
// another give 1, the agent before; and however many ran side by side, none is
// passed over, since the first agent to start after its end finds it here.
func (l Lineage) Newest() int {
	var filled time.Time
	for _, a := range l.Ended {
		if a.Began.After(filled) {
			filled = a.Began
		}
	}
	n := 0
	for n < len(l.Ended) && !l.Ended[len(l.Ended)-1-n].Ended.Before(filled) {
		n++
	}
	return n
}

// LineageOf is the lineage of the charge agentType in a project, given by its
// folder of sessions, as it stood at a time, or as it stands now when at is
// zero. startingID is the agent starting, which is never in it; "" when none
// is.
func LineageOf(projectFolder, agentType, startingID string, at time.Time) Lineage {
	type candidate struct{ meta, log string }
	var candidates []candidate
	sessions, _ := os.ReadDir(projectFolder)
	for _, session := range sessions {
		folder := filepath.Join(projectFolder, session.Name(), "subagents")
		entries, err := os.ReadDir(folder)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !claude.MatchName(entry.Name(), "agent-", ".meta.json") {
				continue
			}
			name := strings.TrimSuffix(entry.Name(), ".meta.json")
			if startingID == "" || name != "agent-"+startingID {
				candidates = append(candidates, candidate{filepath.Join(folder, entry.Name()), filepath.Join(folder, name+".jsonl")})
			}
		}
	}
	// A project can hold hundreds of agents of every type, and an agent's start
	// waits for this, so several are read at once.
	stands := make([]*stand, len(candidates))
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(8, len(candidates)) {
		wg.Go(func() {
			for i := range next {
				if c := candidates[i]; OfType(c.meta, c.log, agentType) {
					stands[i] = standOf(c.log, at)
				}
			}
		})
	}
	for i := range candidates {
		next <- i
	}
	close(next)
	wg.Wait()
	var l Lineage
	for _, s := range stands {
		switch {
		case s == nil || s.Size == 0:
		case s.running():
			l.Running = append(l.Running, s.Agent)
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
	return l
}

// Of is the lineage an agent's log ends, as it stood when that agent ended:
// the work the next agent went on from. It ends with the agent itself, even
// one still running. ok is false when the log is not an agent's of a charge.
func Of(log string) (l Lineage, ok bool) {
	if filepath.Base(filepath.Dir(log)) != "subagents" {
		return Lineage{}, false
	}
	agentType, readable := claude.AgentType(claude.MetaFile(log))
	if !readable {
		agentType = claude.HookType(log)
	}
	folder := filepath.Dir(filepath.Dir(filepath.Dir(log)))
	if agentType == "" || Find(agentType, claude.ProjectOf(folder, log)) == nil {
		return Lineage{}, false
	}
	self := standOf(log, time.Time{})
	if self == nil || self.Size == 0 {
		return Lineage{}, false
	}
	l = LineageOf(folder, agentType, strings.TrimPrefix(self.ID(), "agent-"), self.Ended)
	l.Ended = append(l.Ended, self.Agent)
	return l, true
}
