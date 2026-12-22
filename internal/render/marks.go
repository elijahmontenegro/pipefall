package render

import (
	"strings"

	"github.com/elijahmontenegro/pipefall/internal/clean"
	"github.com/elijahmontenegro/pipefall/internal/paste"
)

// Marks are which of the renderer's marks a document's body holds. The notes in
// front of a document explain those, and no others.
type Marks struct {
	// Sessions is how many sessions' headers there are.
	Sessions int
	// Calls says that there were tool calls, shown, or only counted in a header;
	// Unreported, that some keep their lines for their descriptions, in a step with
	// no report yet (hideReported); Elided, that content was cut out of a call or a
	// message.
	Calls, Unreported, Elided bool
	// Paths says that files are named by their paths, and Cloud that some are a
	// cloud sandbox's.
	Paths, Cloud bool
	// Compacted marks a compaction, and Forced one that came as the context was
	// full; Full, a full context with no compaction after it.
	Compacted, Forced, Full bool
	Interrupted             bool
	// Summaries says that compaction summaries stand in for older work.
	Summaries bool
}

// MarksOf reads a body's marks. What a session said can look like one: then a note
// is there that need not be, and none is ever missing.
func MarksOf(body string) (m Marks) {
	m.Cloud = strings.Contains(body, "/home/claude") || strings.Contains(body, "/mnt/user-data")
	before := ""
	for line := range strings.SplitSeq(body, "\n") {
		if before == LimitOutcome && line != Compacted {
			m.Full = true
		}
		switch {
		case line == Compacted:
			m.Compacted = true
			m.Forced = m.Forced || before == LimitOutcome
		case line == InterruptMark:
			m.Interrupted = true
		case strings.HasPrefix(line, "# Session: "):
			m.Sessions++
		case strings.HasPrefix(line, "- tools used: "):
			m.Calls = true
		case strings.HasPrefix(line, "- files changed: "):
			m.Paths = true
		case summaryLine(line):
			m.Summaries = true
		case callLine(line):
			m.Calls, m.Paths = true, true
			m.Unreported = m.Unreported || strings.Contains(line, "("+clean.Ellipsis+") \U00002014 ")
			m.Elided = m.Elided || strings.Contains(line, clean.Ellipsis)
		}
		m.Elided = m.Elided || strings.Contains(line, paste.ElidedNote) || strings.Contains(line, "[attachment: ")
		before = line
	}
	m.Full = m.Full || before == LimitOutcome
	return m
}

// callLine reports whether a line is a tool call's: a call's mark or the
// assistant's, maybe the subagent's label, then a tool's name and its parenthesis.
func callLine(line string) bool {
	s, ok := strings.CutPrefix(line, action)
	if !ok {
		if s, ok = strings.CutPrefix(line, assistantGlyph+" "); !ok {
			return false
		}
	}
	name, _, ok := strings.Cut(strings.TrimPrefix(s, "[subagent] "), "(")
	return ok && name != "" && !strings.ContainsAny(name, " \t[]`")
}

// summaryLine reports whether a line heads a summary, "### N of M".
func summaryLine(line string) bool {
	end, ok := summaryHeading(line, 0)
	return ok && end == len(line)
}
