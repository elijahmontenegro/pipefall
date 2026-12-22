package logs

import (
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/ordered"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// Session is what a log says about itself.
type Session struct {
	Path string
	// Title is the newest title Claude Code gave the session.
	Title string
	// Cwd and Branch are the first a record carries.
	Cwd, Branch string
	// Started is the first record's timestamp, as written, and Ended the
	// last's. Claude Code opens a new agent's log with copies of what the person
	// had told the session that started it, each with the time it was said, which
	// can be a day before: the agent started after those, with its first step.
	Started, Ended string
	// Prompt is the newest last-prompt record's, else the first words the
	// user typed: a text that does not open with "<" or "[attachment:",
	// its white space squeezed.
	Prompt string
	// Turns counts the user and assistant records.
	Turns int
	// Compactions counts the summaries in the log: the boundaries between the
	// sessions it holds, so a log with 14 holds 15.
	Compactions int
}

// Scan reads what a log says about itself. With deep unset it stops at the
// first record by which it has both a title and a folder.
func Scan(path string, deep bool) Session {
	s := Session{Path: path}
	Each(path, func(r Record) error {
		s.Add(r.Value)
		if !deep && s.Title != "" && s.Cwd != "" {
			return text.ErrStop
		}
		return nil
	})
	return s
}

// Began is when the session or the agent whose log is at path started
// (Session.Started), or zero when its log gives no time. It reads the log no
// further than that.
func Began(path string) time.Time {
	var s Session
	Each(path, func(r Record) error {
		if s.Add(r.Value); s.Started != "" {
			return text.ErrStop
		}
		return nil
	})
	at, _ := Time(s.Started)
	return at
}

// Add takes in what the next record of the log, normalised, says about it.
func (s *Session) Add(d ordered.Value) {
	if d.Kind != ordered.Object {
		return
	}
	t := d.Get("type").Str()
	switch {
	case t == "ai-title" && Truthy(d.Get("aiTitle")):
		s.Title = plain(d.Get("aiTitle"))
	case t == "last-prompt" && Truthy(d.Get("lastPrompt")):
		s.Prompt = plain(d.Get("lastPrompt"))
	}
	if s.Cwd == "" && Truthy(d.Get("cwd")) {
		s.Cwd = plain(d.Get("cwd"))
	}
	if s.Branch == "" && Truthy(d.Get("gitBranch")) {
		s.Branch = plain(d.Get("gitBranch"))
	}
	if ts := d.Get("timestamp"); Truthy(ts) {
		// A message is queued while there is work for it to wait for: one before
		// any work is a copy.
		copied := s.Turns == 0 && d.Get("attachment").Get("type").Str() == "queued_command"
		if s.Started == "" && !copied {
			s.Started = plain(ts)
		}
		s.Ended = plain(ts)
	}
	if Truthy(d.Get("compactionSummary")) {
		s.Compactions++
	}
	if t != "user" && t != "assistant" {
		return
	}
	s.Turns++
	if t == "user" {
		content := d.Get("message").Get("content")
		summary := IsCompactionSummary(strings.Join(texts(content), "\n"))
		if summary {
			s.Compactions++
		}
		// A summary, or what a hook put in, is no one's prompt.
		if s.Prompt == "" && !summary && !Truthy(d.Get("hookContext")) {
			s.Prompt = firstWords(content)
		}
	}
}

// texts are the texts of a message's content: the whole of it when it is a
// string, else each text block's.
func texts(content ordered.Value) []string {
	if content.Kind == ordered.String {
		return []string{content.Text}
	}
	var out []string
	for _, b := range content.Arr {
		if b.Kind == ordered.Object && b.Get("type").Str() == "text" {
			out = append(out, b.Get("text").Str())
		}
	}
	return out
}

// firstWords are the words of the first text block in a user's message
// that someone typed, squeezed, or "".
func firstWords(content ordered.Value) string {
	for _, t := range texts(content) {
		first := text.Squeeze(t)
		if first != "" && !strings.HasPrefix(first, "<") && !strings.HasPrefix(first, "[attachment:") {
			return first
		}
	}
	return ""
}
