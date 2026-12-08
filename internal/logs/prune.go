package logs

import (
	"strings"

	"github.com/elijahmontenegro/pipefall/internal/ordered"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// The records a rewind or a regenerated answer left behind are pruned from
// what is rendered. Each rule gathers the tree of records as the log is read,
// one Add at a time, and then gives the uuids of the records to leave out.

// Regenerations gathers a claude.ai export's tree. An export is one chain
// from its first message, and asking for another answer forks it: the old
// reply and the new become siblings. The conversation that was had is the
// path from the last message back to the first, so a branch off that path,
// and everything under it, is a discarded attempt.
//
// A Claude Code log is not shaped so: it starts a new root at every
// compaction, and most of its parents with several children are a tool call
// and its result. Rewinds gathers that.
type Regenerations struct {
	up    map[string]parent
	kids  map[parent][]string
	order []string
}

// parent is a record's parentUuid: set false when it has none.
type parent struct {
	id  string
	set bool
}

func parentOf(d ordered.Value) parent {
	p := d.Get("parentUuid")
	if p.Kind == ordered.Missing || p.Kind == ordered.Null {
		return parent{}
	}
	return parent{plain(p), true}
}

// uuidOf is a record's uuid, and whether it has one that counts.
func uuidOf(d ordered.Value) (string, bool) {
	u := d.Get("uuid")
	if !Truthy(u) {
		return "", false
	}
	return plain(u), true
}

// Add takes the next record of the export, normalised.
func (g *Regenerations) Add(d ordered.Value) {
	if g.up == nil {
		g.up = map[string]parent{}
		g.kids = map[parent][]string{}
	}
	u, ok := uuidOf(d)
	if !ok || d.Get("message").Kind != ordered.Object {
		return
	}
	if _, seen := g.up[u]; seen {
		return
	}
	p := parentOf(d)
	g.up[u] = p
	g.order = append(g.order, u)
	g.kids[p] = append(g.kids[p], u)
}

// Dropped are the uuids of the records off the path that was followed.
func (g *Regenerations) Dropped() map[string]bool {
	live := map[string]bool{}
	if len(g.order) > 0 {
		node := parent{g.order[len(g.order)-1], true}
		for node.set && node.id != "" && !live[node.id] {
			live[node.id] = true
			node = g.up[node.id]
		}
	}
	dropped := map[string]bool{}
	for _, u := range g.order {
		if live[u] || dropped[u] {
			continue
		}
		g.dropUnder(u, dropped)
	}
	return dropped
}

func (g *Regenerations) dropUnder(u string, dropped map[string]bool) {
	stack := []string{u}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if dropped[n] {
			continue
		}
		dropped[n] = true
		stack = append(stack, g.kids[parent{n, true}]...)
	}
}

// Rewinds gathers a Claude Code log's tree. Rewinding records the new message
// as another child of the same parent and leaves the old continuation in the
// file. Two rules find what was left:
//
//   - Siblings that are all user messages are a rewind: the newest is the one
//     followed, and every other one goes with everything under it. Siblings
//     of any other kind, such as a tool call and its result landing seconds
//     apart, are no fork at all.
//   - A user's message nothing ever answered, with no message anywhere below
//     it, was rewound away from, though it may have no sibling. The log's
//     last message is exempt: a turn in flight is unanswered too.
type Rewinds struct {
	// Skip reports whether the renderer leaves a user's message out anyway,
	// by its content; such a message is no rewind. Nil means
	// SkipUserMessage, the renderer's own rule.
	Skip func(content ordered.Value) bool

	said  map[string]bool // whether the record carries a message
	kids  map[parent][]string
	order []string
	ts    map[string]stamp
	role  map[string]string
	// rewound holds the messages the second rule may take: a user's, not
	// meta, with words, not left out anyway, and not only tool results.
	rewound map[string]bool
}

// stamp orders siblings: the timestamp as written, then the file's order.
type stamp struct {
	ts string
	n  int
}

func (a stamp) after(b stamp) bool {
	if a.ts != b.ts {
		return a.ts > b.ts
	}
	return a.n > b.n
}

// Add takes the next record of the log, normalised.
func (g *Rewinds) Add(d ordered.Value) {
	if g.said == nil {
		g.said = map[string]bool{}
		g.kids = map[parent][]string{}
		g.ts = map[string]stamp{}
		g.role = map[string]string{}
		g.rewound = map[string]bool{}
	}
	u, ok := uuidOf(d)
	if !ok {
		return
	}
	if _, seen := g.said[u]; seen {
		return
	}
	msg := d.Get("message")
	g.said[u] = msg.Kind == ordered.Object
	p := parentOf(d)
	g.kids[p] = append(g.kids[p], u)
	if msg.Kind != ordered.Object {
		return
	}
	g.order = append(g.order, u)
	ts := d.Get("timestamp")
	g.ts[u] = stamp{"", len(g.order)}
	if Truthy(ts) {
		g.ts[u] = stamp{plain(ts), len(g.order)}
	}
	if r := msg.Get("role"); Truthy(r) {
		g.role[u] = plain(r)
	}
	if g.role[u] == "user" && !Truthy(d.Get("isMeta")) {
		g.rewound[u] = g.mayBeRewound(msg.Get("content"))
	}
}

func (g *Rewinds) mayBeRewound(c ordered.Value) bool {
	var said string
	switch c.Kind {
	case ordered.String:
		said = c.Text
	case ordered.Array:
		var words []string
		for _, b := range c.Arr {
			if b.Kind == ordered.Object {
				words = append(words, b.Get("text").Str())
			}
		}
		said = strings.Join(words, " ")
	}
	skip := g.Skip
	if skip == nil {
		skip = SkipUserMessage
	}
	if text.TrimSpace(said) == "" || skip(c) {
		return false
	}
	if c.Kind == ordered.Array && len(c.Arr) > 0 {
		for _, b := range c.Arr {
			if b.Kind != ordered.Object || b.Get("type").Str() != "tool_result" {
				return true
			}
		}
		return false
	}
	return true
}

// Dropped are the uuids of the records a rewind left behind.
func (g *Rewinds) Dropped() map[string]bool {
	dropped := map[string]bool{}
	if len(g.order) > 1 {
		for _, u := range g.order[:len(g.order)-1] {
			if g.rewound[u] && !g.answered(u) {
				dropped[u] = true
			}
		}
	}
	for p, children := range g.kids {
		if !p.set || len(children) < 2 {
			continue
		}
		users := true
		for _, c := range children {
			if g.role[c] != "user" {
				users = false
				break
			}
		}
		if !users {
			continue
		}
		survivor := children[0]
		for _, c := range children[1:] {
			if g.ts[c].after(g.ts[survivor]) {
				survivor = c
			}
		}
		for _, c := range children {
			if c == survivor {
				continue
			}
			stack := []string{c}
			for len(stack) > 0 {
				n := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if dropped[n] {
					continue
				}
				dropped[n] = true
				stack = append(stack, g.kids[parent{n, true}]...)
			}
		}
	}
	return dropped
}

// answered reports whether any record below u carries a message.
func (g *Rewinds) answered(u string) bool {
	stack := append([]string(nil), g.kids[parent{u, true}]...)
	seen := map[string]bool{}
	for len(stack) > 0 {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if g.said[x] {
			return true
		}
		if seen[x] {
			continue
		}
		seen[x] = true
		stack = append(stack, g.kids[parent{x, true}]...)
	}
	return false
}

// Abandoned are the records of the log at path its pruning rule leaves out:
// a claude.ai export's regenerated answers, a Claude Code log's rewinds.
func Abandoned(path string) map[string]bool {
	if IsExport(path) {
		var g Regenerations
		Each(path, func(r Record) error { g.Add(r.Value); return nil })
		return g.Dropped()
	}
	var g Rewinds
	Each(path, func(r Record) error { g.Add(r.Value); return nil })
	return g.Dropped()
}
