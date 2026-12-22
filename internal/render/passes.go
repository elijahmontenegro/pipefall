package render

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/elijahmontenegro/pipefall/internal/clean"
	"github.com/elijahmontenegro/pipefall/internal/ordered"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// The passes below run over the list of blocks the records were read into,
// in this order: the calls the assistant reported on are left out, the last
// calls in flight show what they returned, old shell commands lose their
// bodies, pastes cut by shape are put back where nothing else accounts for
// them, and the breaks in the session are marked. The list holds each block
// followed by a blank entry, unless the next block sits directly under it.

// hideReported marks reported every call, and every agent's report and
// task notice, before the assistant's last words: what they established is
// in the prose that follows. With resuming unset, every one goes. A step that was
// cut off has no report to cover them, so there the assistant's own words about its
// calls stay: each call since the last report that was run with a description keeps
// its line, with only that. It gives how many calls and how many reports it hid,
// and how many calls it kept so.
func (r *renderer) hideReported() (calls, reports, kept int) {
	keepFrom := r.saidAt
	if !r.opts.Resuming {
		keepFrom = len(r.out)
	}
	at := map[int]bool{}
	for i := range r.toolAt {
		at[i] = true
	}
	for i := range r.reportsAt {
		at[i] = true
	}
	for i := range at {
		if i >= keepFrom || i >= len(r.out) {
			continue
		}
		if r.opts.Resuming && i >= r.reportedAt {
			if line, ok := gist(r.out[i], r.described[i]); ok {
				if r.opts.GistCommands {
					r.out[i] = line
				}
				kept++
				continue
			}
		}
		switch {
		case r.reportsAt[i]:
			reports++
		case !strings.HasPrefix(r.out[i], result):
			calls++
		}
		r.out[i] = reported
	}
	return calls, reports, kept
}

// gist is a call's line with what it was given elided and its description kept; ok
// is false where the line has none.
func gist(line, description string) (string, bool) {
	tail := ") \U00002014 " + description
	call, ok := strings.CutSuffix(line, tail)
	open := strings.IndexByte(call, '(')
	if !ok || description == "" || open < 0 {
		return line, false
	}
	return call[:open+1] + clean.Ellipsis + tail, true
}

// showTails puts under each of the last calls in flight what it returned,
// unless it failed, which shows already, or wrote a file, which the call
// says: the end of it, where a run puts its summary.
func (r *renderer) showTails() {
	var flight []int
	for i := range r.callOf {
		if r.saidAt <= i && i < len(r.out) && r.out[i] != reported {
			flight = append(flight, i)
		}
	}
	sort.Ints(flight)
	if len(flight) > tailResults {
		flight = flight[len(flight)-tailResults:]
	}
	for _, i := range flight {
		id := r.callOf[i]
		res, ok := r.returned[id]
		if !ok || truthy(res.Get("is_error")) {
			continue
		}
		if t := r.tools[id]; t.name.Kind == ordered.String && mutatingTools[t.name.Text] {
			continue
		}
		rows := failureRows(resultText(contentOf(res)))
		if len(rows) == 0 {
			continue
		}
		var kept []string
		if len(rows) > tailResultLines {
			kept = append(kept, fmt.Sprintf("%s %d lines above", clean.Ellipsis, len(rows)-tailResultLines))
			rows = rows[len(rows)-tailResultLines:]
		}
		for _, l := range rows {
			kept = append(kept, cutRow(l))
		}
		pad := "\n" + strings.Repeat(" ", text.Len(result)+1)
		r.out[i] += "\n" + result + " " + strings.Join(kept, pad)
	}
}

// gistOldCommands elides the body of each shell call before the last keep
// exchanges, keeping its description: a body from that far back answers
// about a repository that has since moved. A call with no description is
// left whole, since the body is all it has. An exchange is a prompt and
// what it caused, so the calls after the last prompt are the last
// exchange's. It gives the blocks it changed and the runes each saved.
func gistOldCommands(lines []string, keep int) ([]string, []gistHit) {
	out := append([]string(nil), lines...)
	prompts := 0
	var hits []gistHit
	for i := len(out) - 1; i >= 0; i-- {
		line := out[i]
		if strings.HasPrefix(line, userGlyph) {
			prompts++
			continue
		}
		if prompts < keep || !shellCall(line) {
			continue
		}
		at := strings.LastIndex(line, ") \U00002014 ")
		if at < 0 {
			continue
		}
		open := strings.IndexByte(line, '(') + 1
		body := line[open:at]
		if body == "" || body == clean.Ellipsis {
			continue
		}
		out[i] = line[:open] + clean.Ellipsis + line[at:]
		hits = append(hits, gistHit{i, text.Len(body) - 1})
	}
	return out, hits
}

type gistHit struct{ at, saved int }

// shellCall reports whether a block is a shell call: a call's mark or the
// assistant's, maybe the subagent's label, then Bash, PowerShell or
// bash_tool and its parenthesis.
func shellCall(line string) bool {
	s, ok := strings.CutPrefix(line, action)
	if !ok {
		if s, ok = strings.CutPrefix(line, assistantGlyph+" "); !ok {
			return false
		}
	}
	s = strings.TrimPrefix(s, "[subagent] ")
	for _, name := range []string{"Bash(", "PowerShell(", "bash_tool("} {
		if strings.HasPrefix(s, name) {
			return true
		}
	}
	return false
}

// limitLine reports whether a block, trimmed, is the context limit as the
// assistant's words: "Prompt is too long" or "Context limit reached", in
// any case, maybe with the subagent's label, and nothing after but white
// space, dots and middle dots.
func limitLine(t string) bool {
	s, ok := strings.CutPrefix(t, assistantGlyph)
	if !ok {
		return false
	}
	s = strings.TrimPrefix(s, " ")
	if end, ok := text.FoldAt(s, 0, "[subagent] "); ok {
		s = s[end:]
	}
	for _, p := range []string{"prompt is too long", "context limit reached"} {
		if end, ok := text.FoldAt(s, 0, p); ok {
			return strings.TrimLeftFunc(s[end:], func(r rune) bool {
				return text.IsSpace(r) || r == '.' || r == 0xb7
			}) == ""
		}
	}
	return false
}

// gapLine reports whether a block, trimmed, is a gap's line.
func gapLine(t string) bool {
	s, ok := strings.CutPrefix(t, "--- ")
	if !ok {
		return false
	}
	n := 0
	for n < len(s) {
		r, w := utf8.DecodeRuneInString(s[n:])
		if !unicode.IsDigit(r) {
			break
		}
		n += w
	}
	if n == 0 {
		return false
	}
	s = s[n:]
	return s == " hours pass ---" || s == " days pass ---"
}

// markCompaction makes each break in the work one mark: the context limit
// where the log records it, and the compaction where one followed. A break
// sits directly under the turn it interrupted and the turn is over, so the
// blank lines after it go until the next block. A break before anything of
// the conversation, and the same break reported twice, go.
func markCompaction(lines []string) []string {
	var out []string
	lastContent := func() string {
		for k := len(out) - 1; k >= 0; k-- {
			if t := text.TrimSpace(out[k]); t != "" {
				return t
			}
		}
		return ""
	}
	started, skip := false, false
	for i, line := range lines {
		t := text.TrimSpace(line)
		limit := limitLine(t)
		if !started && (limit || line == Compacted || gapLine(t)) {
			continue
		}
		if limit || line == Compacted {
			if lastContent() == Compacted {
				skip = true
				continue
			}
			j := i + 1
			for j < len(lines) && (text.TrimSpace(lines[j]) == "" || limitLine(text.TrimSpace(lines[j]))) {
				j++
			}
			compacted := line == Compacted || j < len(lines) && lines[j] == Compacted
			for len(out) > 0 && text.TrimSpace(out[len(out)-1]) == "" {
				out = out[:len(out)-1]
			}
			if limit {
				out = append(out, LimitOutcome)
			}
			if compacted {
				out = append(out, Compacted)
			}
			out = append(out, "")
			skip = true
			continue
		}
		if skip {
			if t == "" {
				continue
			}
			skip = false
		}
		out = append(out, line)
		started = started || t != ""
	}
	return queuedPrompts(out)
}

// queuedPrompts makes a break, a prompt and the same break again one
// message typed early: sent while the session compacted, it is recorded
// with a compaction on either side. The first mark is what the turn got,
// an interruption; the second is the break.
func queuedPrompts(lines []string) []string {
	var seams []int
	for i, l := range lines {
		if l == Compacted || l == LimitOutcome && !(i+1 < len(lines) && lines[i+1] == Compacted) {
			seams = append(seams, i)
		}
	}
	out := append([]string(nil), lines...)
	drop := map[int]bool{}
	for k := 0; k+1 < len(seams); k++ {
		a, b := seams[k], seams[k+1]
		var between []string
		for _, l := range lines[a+1 : b] {
			if text.TrimSpace(l) != "" && l != LimitOutcome {
				between = append(between, l)
			}
		}
		if len(between) == 1 && strings.HasPrefix(between[0], userGlyph) {
			out[a] = InterruptMark
			if a > 0 && out[a-1] == LimitOutcome {
				drop[a-1] = true
			}
		}
	}
	if len(drop) == 0 {
		return out
	}
	kept := out[:0:0]
	for i, l := range out {
		if !drop[i] {
			kept = append(kept, l)
		}
	}
	return kept
}

// collapseBlanks makes each run of blank entries one, and drops those
// before the first block.
func collapseBlanks(lines []string) []string {
	var out []string
	for _, l := range lines {
		if text.TrimSpace(l) == "" {
			if len(out) > 0 && text.TrimSpace(out[len(out)-1]) != "" {
				out = append(out, "")
			}
			continue
		}
		out = append(out, l)
	}
	return out
}
