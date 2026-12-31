package charge

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/logs"
)

// stand is how an agent's log stood at a time.
type stand struct {
	Agent
	begun   bool // it held what the agent was told, or a reply of its own
	replied bool // it held a reply of the agent's own
	over    bool // it showed the agent's end
	// active is the time of the conversation's last record then.
	active time.Time
	// after is what the conversation went on with after that time.
	after turn
}

// turn is what a record is of an agent's conversation.
type turn int

const (
	noTurn  turn = iota // no part of it
	results             // what its calls returned, and what Claude Code adds to a turn
	asked               // what it was asked: a step, a message
	stopped             // an interruption, which is recorded as a user's words
	said                // a message of the agent's own: words, or a call
	failure             // an API failure, recorded as the agent's message
)

// entry is what a record of a log says that a stand needs.
type entry struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	APIError  bool   `json:"isApiErrorMessage"`
	// Companion and Note mark what Claude Code itself puts into a turn, as a
	// user's words: beside what a call returned, or before trying again. Summary
	// marks what it goes on from after a compaction.
	Companion bool `json:"turnCompanion"`
	Note      bool `json:"ownNote"`
	Summary   bool `json:"isCompactSummary"`
	Message   struct {
		ID         string          `json:"id"`
		Model      string          `json:"model"`
		StopReason string          `json:"stop_reason"`
		Content    json.RawMessage `json:"content"`
	} `json:"message"`
}

// block is one block of a message.
type block struct {
	Type string `json:"type"`
	Text string `json:"text"`
	Name string `json:"name"`
}

// blocks are a message's blocks: its content's, or one of text when the
// content is a string.
func (e *entry) blocks() []block {
	var words string
	if json.Unmarshal(e.Message.Content, &words) == nil {
		return []block{{Type: "text", Text: words}}
	}
	var list []block
	claude.Decode(e.Message.Content, &list)
	return list
}

// turn is what the record is of the conversation, and whether it ends it.
func (e *entry) turn() (kind turn, ends bool) {
	switch {
	case e.Type == "user" && e.Summary:
		return noTurn, false // no one said it: the agent goes on
	case e.Type == "user" && (e.Companion || e.Note):
		return results, false
	case e.Type == "user":
		kind = results
		for _, b := range e.blocks() {
			switch {
			case b.Type != "text":
			case strings.HasPrefix(b.Text, logs.Interrupted):
				return stopped, true
			default:
				kind = asked
			}
		}
		return kind, false
	case e.Type != "assistant":
		return noTurn, false
	case e.APIError:
		return failure, true
	case e.Message.Model == "<synthetic>":
		return noTurn, false // Claude Code's words, not the agent's
	case e.Message.StopReason == "end_turn":
		return said, true
	}
	for _, b := range e.blocks() {
		if b.Type == "tool_use" && logs.HandsBack(b.Name) {
			return said, true
		}
	}
	return said, false
}

// standOf reads how an agent's log stood at a time, or stands now when at is
// zero. It reads from the end back, only as far as the agent's last message
// and a reply, and when the agent started from the log's start. It gives nil
// when the log can't be read; Size is 0 when nothing was written by then.
func standOf(log string, at time.Time) *stand {
	s := &stand{Agent: Agent{Upto: logs.Upto{Path: log}}}
	last, settled := "", false // the last message's id, and whether all of it is read
	err := logs.Backward(log, 0, func(line []byte, end int64) bool {
		var e entry
		if !claude.Decode(line, &e) {
			return true
		}
		stamp, _ := logs.Time(e.Timestamp)
		kind, ends := e.turn()
		if s.Size == 0 {
			if !at.IsZero() && (stamp.IsZero() || stamp.After(at)) {
				if kind != noTurn {
					s.after = kind
				}
				return true
			}
			s.Size = end
		}
		if s.Ended.IsZero() {
			s.Ended = stamp
		}
		if kind == noTurn {
			return true
		}
		if s.active.IsZero() {
			s.active = stamp
		}
		s.begun = s.begun || kind == asked || kind == said
		s.replied = s.replied || kind == said
		// A message is written as several records, its words and each of its
		// calls, all with its id: any of them can show the end. What calls
		// returned comes between them and after them.
		switch {
		case settled || kind == results:
		case kind == said && (last == "" || e.Message.ID == last):
			last = e.Message.ID
			s.over = ends
			settled = ends || last == ""
		case last != "":
			settled = true
		default:
			s.over, settled = ends, true
		}
		return !settled || !s.replied
	})
	if err != nil {
		return nil
	}
	if s.Size > 0 {
		s.Began = logs.Began(log)
	}
	return s
}

// running reports whether the agent was still at work then.
func (s *stand) running() bool {
	switch {
	case s.over:
		return false
	case s.after == asked:
		return false // cut off by then, and messaged again only later
	case s.after != noTurn:
		return true
	}
	hosted, sure := s.hosted()
	return hosted && !claude.EndedInItsRun(s.Path) &&
		!endRecorded(claude.SessionLog(s.Path), strings.TrimPrefix(s.ID(), "agent-"), s.active, sure)
}

// hosted reports whether a process that runs the agent's session now can be the one that
// the agent works in, and whether it is that one for sure. The agent works in the process
// that started it, or that sent it its last message, and ends with it. So a process that
// began after that has nothing of the agent, however long the agent went on beside it: its
// session was open twice, and the process it worked in has been stopped since, which
// nothing records. Only a background session's agents go along from one of its processes to
// the next, and there it can be any.
func (s *stand) hosted() (hosted, sure bool) {
	for _, p := range claude.Running(s.Session()) {
		own := p.Kind == claude.Interactive && !p.Began.IsZero()
		if own && p.Began.After(s.Began) && !s.messaged(p.Began) {
			continue
		}
		hosted, sure = true, sure || own
	}
	return hosted, sure
}

// messaged reports whether the agent was sent a message since a time: in the run of it
// that wrote its log last, as it can have run in two processes at once, and then their
// records lie in its log one among the other's. Each is linked to the one before it in its
// own run, and is followed back that way. What Claude Code itself says to an agent, such
// as that a command of its own has ended, comes from the process that the agent is in.
func (s *stand) messaged(since time.Time) (found bool) {
	next := ""
	logs.Backward(s.Path, s.Size, func(line []byte, _ int64) bool {
		var r struct {
			ID        string `json:"uuid"`
			Before    string `json:"parentUuid"`
			Compacted string `json:"logicalParentUuid"` // the one before a compaction
			Type      string `json:"type"`
			Timestamp string `json:"timestamp"`
			Origin    struct {
				Kind string `json:"kind"`
			} `json:"origin"`
		}
		if !claude.Decode(line, &r) || r.ID == "" || next != "" && r.ID != next {
			return true
		}
		if next = r.Before; next == "" {
			next = r.Compacted
		}
		if r.Type == "user" || r.Type == "assistant" {
			if at, _ := logs.Time(r.Timestamp); at.Before(since) {
				return false
			}
			found = r.Type == "user" && r.Origin.Kind != "" && r.Origin.Kind != "task-notification"
		}
		return !found && next != ""
	})
	return found
}

// finished is the work of an agent still at work that it has reported on: its log up to
// where the task it is on began, which is the first message after its last report, its
// own or one to it. A task that an API failure or an interruption stopped, and that went
// on since, has no report yet. ok is false while the agent is on its first.
func (s *stand) finished() (done Agent, ok bool) {
	done = s.Agent
	// Read from the end back: where the task under way begins, as far as is known; and
	// where it did before the message being read, whose records may lie apart.
	cut, before := s.Size, s.Size
	message, begins := "", false
	logs.Backward(s.Path, s.Size, func(line []byte, end int64) bool {
		if begins {
			cut, begins = end, false
		}
		var e entry
		if !claude.Decode(line, &e) {
			return true
		}
		kind, ends := e.turn()
		if kind == said && (message == "" || e.Message.ID != message) {
			message, before = e.Message.ID, cut
		}
		if kind == said && ends {
			done.Size, ok = before, true
			done.Ended, _ = logs.Time(e.Timestamp)
			return false
		}
		begins = kind == said || kind == asked
		return true
	})
	return done, ok
}

// lastCompaction is when a log last recorded a compaction, as far as it is taken,
// where that was after a time; else zero.
func lastCompaction(log logs.Upto, after time.Time) (at time.Time) {
	logs.Backward(log.Path, log.Size, func(line []byte, _ int64) bool {
		stamp, ok := newestStamp(line)
		if ok && !stamp.After(after) {
			return false
		}
		if ok && logs.IsBoundary(line) {
			at = stamp
		}
		return at.IsZero()
	})
	return at
}

// endRecorded reports whether the log of the session that started an agent
// records the agent's end since a time: a task's notice with its id and a
// status, as an agent run in the background gets; or, for an agent the
// session waited for, the result of the call that started it.
//
// A session opened again also writes a notice, with the status "stopped", for each agent
// that it finds no end of in the log. That is its guess, that the process before it is
// gone. Where the agent's own process runs (hosted, for sure), the session is open twice,
// and the guess is wrong.
func endRecorded(sessionLog, agent string, since time.Time, hosted bool) (found bool) {
	logs.Backward(sessionLog, 0, func(line []byte, _ int64) bool {
		if newest, ok := newestStamp(line); ok && newest.Before(since) {
			return false
		}
		if !bytes.Contains(line, []byte(agent)) {
			return true
		}
		var r struct {
			Type      string `json:"type"`
			Timestamp string `json:"timestamp"`
			Content   string `json:"content"` // a queue-operation's
			Result    struct {
				Agent  string `json:"agentId"`
				Status string `json:"status"`
			} `json:"toolUseResult"`
		}
		if !claude.Decode(line, &r) {
			return true
		}
		if at, _ := logs.Time(r.Timestamp); at.Before(since) {
			return true
		}
		found = r.Type == "queue-operation" && endNoticed(r.Content, agent, hosted) ||
			r.Type == "user" && r.Result.Agent == agent && r.Result.Status != "" && r.Result.Status != "async_launched"
		return !found
	})
	return found
}

// endNoticed reports whether a text holds a task's notice of the agent's end, no guess
// where the agent's own process runs.
func endNoticed(s, agent string, hosted bool) bool {
	for {
		_, rest, ok := strings.Cut(s, "<task-notification>")
		if !ok {
			return false
		}
		notice, after, _ := strings.Cut(rest, "</task-notification>")
		if strings.Contains(notice, "<task-id>"+agent+"</task-id>") && strings.Contains(notice, "<status>") &&
			!(hosted && strings.Contains(notice, "<status>stopped</status>")) {
			return true
		}
		s = after
	}
}

// newestStamp is the newest time a record's line gives, its own or one of
// something in it, found without reading the record: a session's log can be
// large. ok is false when it gives none.
func newestStamp(line []byte) (newest time.Time, ok bool) {
	mark := []byte(`"timestamp":"`)
	for {
		i := bytes.Index(line, mark)
		if i < 0 {
			return newest, ok
		}
		line = line[i+len(mark):]
		if j := bytes.IndexByte(line, '"'); j > 0 && j < 64 {
			if t, is := logs.Time(string(line[:j])); is {
				if ok = true; t.After(newest) {
					newest = t
				}
			}
		}
	}
}
