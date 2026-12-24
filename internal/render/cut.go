package render

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/elijahmontenegro/pipefall/internal/paste"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// The marks a rung is written between until the document has said each
// thing once: private-use characters, which no log carries.
const (
	LadderOpen  = "\U0000E000"
	LadderClose = "\U0000E001"
	// SessionMark opens a line in front of each session's record in a document
	// of several, the session's name after it, by which FitSize says whose work
	// it left out.
	SessionMark = "\U0000E005"
)

// IsMark reports whether a line is one of those marks, which no document keeps.
func IsMark(line string) bool {
	return line == LadderOpen || line == LadderClose || strings.HasPrefix(line, SessionMark)
}

const (
	// summaryTail ends the ladder: what follows is the record itself.
	summaryTail = "## The record from here is verbatim"
	// rungNote says, in the ladder, that --rungs left older summaries out.
	rungNote = "**Older compaction summaries are omitted.**"
	// cutTail stands at the cut when --no-summaries leaves the ladder out.
	cutTail = "## Everything before this point is missing from this document\n\n" +
		"Not summarised \U00002014 omitted. The compaction summaries covering it were " +
		"left out deliberately. Nothing below refers back to them, so where " +
		"the record here rests on earlier ground, that ground is not in this " +
		"document. The record from here is verbatim."
	// stoppedHead heads the summary that a log ends on, for a reader who does not
	// hold it.
	stoppedHead = "## The record stops right after that compaction, with this summary"
	// silenceTail stands at a cut no summary accounts for: a long silence
	// with no compaction before it, under --since-gap.
	silenceTail = "## Everything before this point is missing from this document\n\n" +
		"Not summarised \U00002014 omitted. The cut is at a long silence, and no " +
		"compaction summary covers the work before it, so where the record here " +
		"rests on earlier ground, that ground is not in this document. The " +
		"record from here is verbatim."
)

// bound is a place the cut can land: a compaction, with the summary written
// there, or a long silence.
type bound struct {
	at      int
	summary bool
	text    string
}

// sheetKey is what of the options a sheet depends on.
type sheetKey struct{ dropReported, resuming, gist bool }

// sheet is a log's blocks as the options show them, before the cut: after the
// passes that are the same wherever the cut falls.
type sheet struct {
	out     []string
	hits    []gistHit
	offsets []int // where each block starts in the text, in characters, and where the last ends
	bounds  []bound
	epochs  []int // each epoch, oldest first: the bound it starts at, or -1 for the log's start
	notes   []string
}

// sheet is the log's blocks as o shows them, made once for every cut.
func (l *Log) sheet(o Options) *sheet {
	key := sheetKey{o.DropReported && o.ShowTools, o.Resuming, o.GistCommands}
	if s := l.sheets[key]; s != nil {
		return s
	}
	r := *l.r
	r.opts = o
	r.out = slices.Clone(l.r.out)
	s := &sheet{}
	note := func(format string, a ...any) {
		s.notes = append(s.notes, fmt.Sprintf("transcript: "+format, a...))
	}
	if key.dropReported {
		calls, reports, kept := r.hideReported()
		if o.Resuming {
			r.showTails()
		}
		var left []string
		if calls > 0 {
			left = append(left, text.Commas(int64(calls))+" tool calls")
		}
		if reports > 0 {
			left = append(left, text.Commas(int64(reports))+" agent reports and task notices")
		}
		if len(left) > 0 {
			note("left out %s the assistant reported on afterwards", strings.Join(left, " and "))
		}
		if kept > 0 {
			note("kept %s tool calls by their descriptions: the step they are in has no report yet", text.Commas(int64(kept)))
		}
	}
	if r.ticks > 0 {
		note("collapsed %s repeats of a loop prompt", text.Commas(int64(r.ticks)))
	}
	if r.lookups > 0 || r.repeats > 0 {
		note("dropped %s lookups and %s repeated commands", text.Commas(int64(r.lookups)), text.Commas(int64(r.repeats)))
	}
	if o.GistCommands {
		r.out, s.hits = gistOldCommands(r.out, fullCommandExchanges)
	}
	s.out = r.out
	s.offsets = make([]int, len(s.out)+1)
	run := 0
	for i, b := range s.out {
		s.offsets[i] = run
		run += text.Len(b) + 1
	}
	s.offsets[len(s.out)] = run
	for _, sm := range r.summaries {
		if sm.at < len(s.out) {
			s.bounds = append(s.bounds, bound{sm.at, true, sm.text})
		}
	}
	// A silence is a boundary in a log that never compacted too, not only
	// beside a compaction.
	for _, g := range r.gapCuts {
		if g < len(s.out) {
			s.bounds = append(s.bounds, bound{at: g})
		}
	}
	sort.SliceStable(s.bounds, func(i, j int) bool { return s.bounds[i].at < s.bounds[j].at })
	s.epochs = epochs(s.out, s.bounds)
	l.sheets[key] = s
	return s
}

// Epochs is how many epochs the log holds, as o shows it: an epoch is a
// stretch between two boundaries that holds work. A boundary is a compaction,
// where the session's context was emptied, or, under --since-gap, a long
// silence.
func (l *Log) Epochs(o Options) int { return len(l.sheet(o).epochs) }

// Open is how many of the log's newest epochs hold work that has no report yet, as o
// shows it: what came since a turn last ended, or the work was last handed back.
// reported says that the log holds such a report. Where it holds none, that work was
// going on before the log began. A log that doesn't record how its turns ended gives
// nothing to go by, and counts as reported.
func (l *Log) Open(o Options) (n int, reported bool) {
	sh, since := l.sheet(o), l.r.reportedAt
	if !l.r.stops && since == 0 {
		return 0, true
	}
	for i := len(sh.epochs) - 1; i >= 0; i-- {
		start, end := 0, len(sh.out)
		if from := sh.epochs[i]; from >= 0 {
			start = sh.bounds[from].at
		}
		if next := sh.epochs[i] + 1; next < len(sh.bounds) {
			end = sh.bounds[next].at
		}
		if end <= since || !slices.ContainsFunc(sh.out[max(start, since):end], work) {
			break
		}
		n++
	}
	return n, since > 0
}

// Told is what the log's agent was last given to do, as a document shows it: every
// prompt since its last report, or, where none has come since, the one before that.
func (l *Log) Told() string {
	var told []string
	for i := len(l.r.out) - 1; i >= 0 && (i >= l.r.reportedAt || len(told) == 0); i-- {
		if b := l.r.out[i]; strings.HasPrefix(b, userGlyph+" ") && !strings.HasPrefix(b, userGlyph+" [skill loaded: ") {
			told = append(told, b)
		}
	}
	slices.Reverse(told)
	return strings.Join(told, "\n\n")
}

// epochs are the stretches of blocks between the bounds that hold work.
func epochs(out []string, bounds []bound) []int {
	var list []int
	from, start := -1, 0
	for i := 0; i <= len(bounds); i++ {
		end := len(out)
		if i < len(bounds) {
			end = bounds[i].at
		}
		if slices.ContainsFunc(out[start:end], work) {
			list = append(list, from)
		}
		from, start = i, end
	}
	return list
}

// Write writes the session's text from the log's blocks: the cut where o
// keeps its epochs from, the passes that depend on it, and the header.
func (l *Log) Write(o Options) *Session {
	sh := l.sheet(o)
	r := *l.r // what a writing changes is its own
	r.opts = o
	r.out = slices.Clone(sh.out)
	s := &Session{Meta: r.meta, ID: r.id, Notes: slices.Clone(sh.notes)}
	note := func(format string, a ...any) { s.Notes = append(s.Notes, fmt.Sprintf("transcript: "+format, a...)) }
	c := r.cut(sh, note)
	r.stop(sh, &c)
	for _, h := range sh.hits {
		if h.at >= c.at {
			r.stats.Gisted++
			r.stats.Saved += h.saved
		}
	}
	if r.stats.Gisted > 0 {
		note("elided the command body of %s shell calls before the last %d exchanges, %s chars \U00002014 each keeps the description saying what it was for, and none of them can be run again",
			text.Commas(int64(r.stats.Gisted)), fullCommandExchanges, text.Commas(int64(r.stats.Saved)))
	}
	// A paste cut by shape is put back where the document summarised
	// nothing: with no ladder, nothing else accounts for it. Not under
	// --no-summaries, which asked for a document with a hole in it.
	if len(r.quotedCuts) > 0 && o.Ladder && c.summarised == 0 {
		for _, q := range r.quotedCuts {
			if i := q.at + c.shift; q.at >= c.at && i >= 0 && i < len(r.out) {
				r.out[i] = q.whole
				r.quoted--
				r.quotedRunes -= q.runes
				r.keptQuoted++
			}
		}
	}
	if r.stoodIn > 0 {
		note("%d transcript(s) a hook inserted not repeated; the sessions they render are in this document or on disk", r.stoodIn)
	}
	if r.keptQuoted > 0 {
		note("kept %d pasted transcript(s) whole, nothing else in this document accounts for them", r.keptQuoted)
	}
	if r.quoted > 0 {
		note("cut %d pasted transcript(s) by shape, %s chars", r.quoted, text.Commas(int64(r.quotedRunes)))
	}
	// Only what survived the cut is rendered, so only that is claimed; and
	// every summary the ladder printed, which sits before the cut.
	if o.Seen != nil {
		for u, i := range r.claimed {
			if i >= c.at {
				o.Seen[u] = true
			}
		}
		if c.summarised > 0 {
			for _, p := range c.pick {
				if u := r.summaryUID[p.at]; u != "" {
					o.Seen[u] = true
				}
			}
		}
	}
	out := markCompaction(r.out)
	out = append([]string{r.header(c), ""}, out...)
	if r.shared > 0 {
		note("skipped %s message(s) already rendered from an earlier session in this set", text.Commas(int64(r.shared)))
	}
	if r.elided > 0 {
		note("elided %d pasted transcript(s), %s chars of source", r.pastes, text.Commas(int64(r.elided)))
	}
	var kept []string
	for _, l := range out {
		if l != reported {
			kept = append(kept, l)
		}
	}
	// A block that is only the line older transcripts ended with goes, as it
	// always did; inside a message, such as a transcript pasted into a prompt,
	// it is that message's words and stays. The transcript adds none of its
	// own: it ends on the last thing the log records.
	lines := kept[:0]
	for _, l := range collapseBlanks(kept) {
		if text.TrimSpace(l) != paste.Resuming {
			lines = append(lines, l)
		}
	}
	for len(lines) > 0 && text.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	s.Text = strings.Join(lines, "\n") + "\n"
	if !o.LadderMarks {
		s.Text, _, _ = DedupeLadders(DedupeAppendices(s.Text), false)
	}
	s.Stats = r.stats
	return s
}

// cutAt is where the cut landed and what it put in front of the record.
type cutAt struct {
	// at is the first block, as read, that reaches the body; shift is
	// what to add to a block's index as read for its place in the cut.
	at, shift int
	// pick are the summaries at or before the cut; summarised, how many
	// of them the ladder prints, and omittedRungs, how many --rungs left
	// out.
	pick                     []summaryAt
	summarised, omittedRungs int
	// harness says the ladder stops short of the newest summary, which
	// the harness gives a session resumed in place.
	harness bool
	// none says that none of the log's epochs was kept, and missing, that
	// some of its work is after its newest summary, so in no summary either.
	none, missing bool
	// stopped says that the record ends with the summary the log ends on.
	stopped bool
	// omittedLines and omittedSummaries are what a cut with no ladder
	// left out.
	omittedLines, omittedSummaries int
}

// cut makes the cut: the record before the epochs kept goes, and in its place
// the summaries the session wrote at each compaction up to there, or, with no
// ladder, a seam saying what is missing.
func (r *renderer) cut(sh *sheet, note func(string, ...any)) cutAt {
	o := r.opts
	var c cutAt
	if o.Keep == All {
		return c
	}
	// from is the boundary the record kept starts at: with nothing kept, the
	// last one, before which everything has a summary.
	from := len(sh.bounds) - 1
	kept := min(max(o.Keep, 0), len(sh.epochs))
	if kept > 0 {
		from = sh.epochs[len(sh.epochs)-kept]
	}
	if from < 0 {
		if len(r.summaries) == 0 {
			note("%s never compacted, so it holds one session and the whole record is verbatim", shortID(r.id))
		}
		return c
	}
	for _, b := range sh.bounds[:from+1] {
		if b.summary {
			c.pick = append(c.pick, summaryAt{b.at, b.text})
		}
	}
	at := sh.bounds[from].at
	if kept == 0 {
		at = len(r.out)
		c.none = true
		newest := -1
		for i, b := range sh.bounds {
			if b.summary {
				newest = i
			}
		}
		c.missing = len(sh.epochs) > 0 && sh.epochs[len(sh.epochs)-1] >= newest
	}
	offsets := sh.offsets
	if o.Held && len(c.pick) > 0 && c.pick[len(c.pick)-1].at != r.summaries[len(r.summaries)-1].at {
		c.harness = true
	}
	c.at = at
	if o.Ladder && len(c.pick) > 0 {
		shown, cutRungs := c.pick, 0
		if o.RungLimit > 0 && len(c.pick) > o.RungLimit {
			shown = c.pick[len(c.pick)-o.RungLimit:]
			cutRungs = len(c.pick) - o.RungLimit
		}
		var rungs []string
		if cutRungs > 0 {
			rungs = append(rungs, fmt.Sprintf("%s %d of this session's %d are not in this document; the %d below are its newest.",
				rungNote, cutRungs, len(c.pick), len(shown)), "")
		}
		chars := 0
		for n, sm := range shown {
			rungs = append(rungs, LadderOpen, fmt.Sprintf("### %d of %d", n+1, len(shown)), "", sm.text, LadderClose, "")
			chars += text.Len(sm.text)
		}
		c.summarised, c.omittedRungs = len(shown), cutRungs
		if kept > 0 {
			rungs = append(append(rungs, summaryTail, ""), r.out[at:]...)
			c.shift = len(rungs) - len(r.out)
		}
		r.out = rungs
		msg := fmt.Sprintf("summarized the first %s chars of %s into the %d summaries the session wrote there, %s chars",
			text.Commas(int64(offsets[at])), shortID(r.id), len(shown), text.Commas(int64(chars)))
		if cutRungs > 0 {
			msg += fmt.Sprintf("; %d older rungs left out", cutRungs)
		}
		if c.harness {
			msg += "; its newest is left to the harness"
		}
		note("%s", msg)
	} else {
		for _, b := range r.out[:at] {
			if text.TrimSpace(b) != "" {
				c.omittedLines += strings.Count(b, "\n") + 1
			}
		}
		c.omittedSummaries = len(c.pick)
		c.harness = false
		seam := cutTail
		if len(c.pick) == 0 {
			seam = silenceTail
		}
		if kept == 0 {
			r.out = nil
		} else {
			r.out = append([]string{seam, ""}, r.out[at:]...)
			c.shift = 2 - at
		}
		if len(c.pick) == 0 {
			note("cut the first %s chars of %s at a long silence; no compaction summary covers them, so that span has no account in this document",
				text.Commas(int64(offsets[at])), shortID(r.id))
		} else {
			chars := 0
			for _, p := range c.pick {
				chars += text.Len(p.text)
			}
			note("cut the first %s chars of %s and left out the %d summaries covering them, %s chars \U00002014 that span has no account in this document",
				text.Commas(int64(offsets[at])), shortID(r.id), len(c.pick), text.Commas(int64(chars)))
		}
	}
	if c.none {
		return c
	}
	// How much of the verbatim tail the session still holds live: from its
	// last compaction after the cut, or the cut itself.
	last := at
	for _, sm := range r.summaries {
		last = max(last, sm.at)
	}
	live := offsets[len(offsets)-1] - offsets[min(last, len(offsets)-1)]
	if len(r.summaries) == 0 {
		note("all %s of it is in %s's live context, which never compacted", text.Commas(int64(live)), shortID(r.id))
	} else {
		note("%s of it is after the session's last compaction, so that much is already in its live context", text.Commas(int64(live)))
	}
	return c
}

// stop ends the last session's record with the summary of its newest compaction,
// where the log ends on that: it is the last account of what was going on, and
// Claude Code gives it only to a reader whose own log this is. A record of every
// epoch asked for as such holds no summary, this one neither.
func (r *renderer) stop(sh *sheet, c *cutAt) {
	n := len(r.summaries)
	if !r.opts.Resuming || r.opts.Held || !r.opts.Ladder || r.opts.Keep == All || c.none || n == 0 {
		return
	}
	last := r.summaries[n-1]
	if last.at >= len(sh.out) || slices.ContainsFunc(sh.out[last.at:], work) {
		return
	}
	c.stopped = true
	r.out = append(r.out, LadderOpen, stoppedHead, "", last.text, LadderClose)
}

// work reports whether a block is work: something said, asked, called or
// reported. A break is none, nor a gap, the context limit, a note standing for
// a paste taken out, a block left out, or what a hook put in: a session that
// compacted and was given its record back has done nothing yet.
func work(block string) bool {
	b := text.TrimSpace(strings.TrimLeft(text.TrimSpace(block), userGlyph))
	return b != "" && b != reported && b != Compacted && b != LimitOutcome && b != InterruptMark &&
		!gapLine(b) && !limitLine(b) && !strings.HasPrefix(b, paste.ElidedNote) && !inserted(b)
}

// inserted reports whether a block, trimmed, is what a hook put in: a
// transcript, or the line that stands for one.
func inserted(b string) bool {
	s, ok := strings.CutPrefix(b, action)
	return ok && strings.HasPrefix(strings.TrimPrefix(s, "[subagent] "), "[inserted by the ")
}

// header is the session's header: its title, where it ran, its id, what
// stands in for what was cut, when, and what its tools did.
func (r *renderer) header(c cutAt) string {
	m := r.meta
	title := m.Title
	if title == "" {
		title = text.Head(text.Squeeze(m.Prompt), 70)
	}
	if title == "" {
		title = r.id
	}
	head := []string{"# Session: " + title}
	if m.Cwd != "" {
		p := "- project: `" + m.Cwd + "`"
		if m.Branch != "" {
			p += " (" + m.Branch + ")"
		}
		head = append(head, p)
	} else {
		head = append(head, "- source: claude.ai export (no working directory)")
	}
	head = append(head, "- session: `"+r.id+"`")
	switch {
	case c.summarised > 0:
		line := fmt.Sprintf("- summaries: %d standing in for everything before its record below", c.summarised)
		if c.none {
			line = fmt.Sprintf("- summaries: %d standing in for its record", c.summarised)
		}
		if c.harness {
			line += ", the newest left to the harness"
		}
		if c.omittedRungs > 0 {
			line += fmt.Sprintf(", and %d older ones omitted", c.omittedRungs)
		}
		if c.stopped {
			line += ", and 1 at its end, where it stopped"
		}
		if c.missing {
			line += "; its work after the newest of them is not in this document"
		}
		head = append(head, line)
	case c.omittedLines > 0 && c.omittedSummaries == 0:
		head = append(head, fmt.Sprintf("- omitted: the first %s lines, which no compaction summary covers", text.Commas(int64(c.omittedLines))))
	case c.omittedLines > 0:
		head = append(head, fmt.Sprintf("- omitted: the first %s lines, and the %d compaction summaries covering them",
			text.Commas(int64(c.omittedLines)), c.omittedSummaries))
	}
	if c.stopped && c.summarised == 0 {
		head = append(head, "- summaries: 1 at its end, where it stopped")
	}
	if r.stats.Gisted > 0 {
		head = append(head, fmt.Sprintf("- commands: %d shell calls before the last %d exchanges show `(\U00002026)` in place of their body; their descriptions stand in",
			r.stats.Gisted, fullCommandExchanges))
	}
	if m.Started != "" {
		span := strings.ReplaceAll(text.Head(m.Started, 19), "T", " ")
		switch {
		case m.Ended != "" && text.Head(m.Ended, 10) != text.Head(m.Started, 10):
			span += " \U00002192 " + strings.ReplaceAll(text.Head(m.Ended, 19), "T", " ")
		case m.Ended != "":
			span += " \U00002192 " + text.Head(dropRunes(m.Ended, 11), 8)
		}
		head = append(head, "- when: "+span+" UTC")
	}
	if len(r.stats.Calls.order) > 0 {
		var used []string
		for _, name := range r.stats.Calls.mostCommon() {
			if len(used) == 10 {
				break
			}
			used = append(used, fmt.Sprintf("%s %d", name, r.stats.Calls.n[name]))
		}
		head = append(head, "- tools used: "+strings.Join(used, ", "))
	}
	if len(r.stats.Skills) > 0 {
		var skills []string
		for k := range r.stats.Skills {
			skills = append(skills, k)
		}
		sort.Strings(skills)
		head = append(head, "- skills: "+strings.Join(skills, ", "))
	}
	if t := &r.stats.Touched; len(t.order) > 0 {
		head = append(head, r.touchedLines(t)...)
	}
	return strings.Join(head, "\n")
}

// touchedLines are the header's lines on the files the session changed: by
// folder, ten folders at most, and the memory folder by name.
func (r *renderer) touchedLines(t *counter) []string {
	var dirs counter
	files := map[string]map[string]bool{}
	total := 0
	for _, fp := range t.order {
		n := t.n[fp]
		total += n
		sp := shortPath(fp, r.meta.Cwd)
		d := "."
		if i := strings.LastIndex(sp, "/"); i >= 0 {
			d = sp[:i]
		}
		if dirs.n == nil {
			dirs.n = map[string]int{}
		}
		if _, ok := dirs.n[d]; !ok {
			dirs.order = append(dirs.order, d)
		}
		dirs.n[d] += n
		if files[d] == nil {
			files[d] = map[string]bool{}
		}
		files[d][fp] = true
	}
	var lines []string
	var mem []string
	for _, fp := range t.order {
		if strings.Contains(strings.ReplaceAll(fp, "\\", "/"), "/memory/") {
			mem = append(mem, fp)
		}
	}
	if len(mem) > 0 {
		sort.Strings(mem)
		root := strings.ReplaceAll(mem[0], "\\", "/")
		root = root[:strings.Index(root, "/memory/")] + "/memory"
		have := filesIn(root)
		edits := 0
		for _, fp := range mem {
			edits += t.n[fp]
		}
		held := ""
		if have > 0 {
			held = fmt.Sprintf("%d files, ", have)
		}
		lines = append(lines, fmt.Sprintf("- memory: `%s` \U00002014 %s%d edited here in %d edit%s", root, held, len(mem), edits, plural(edits, "", "s")))
	}
	lines = append(lines, fmt.Sprintf("- files changed: %d in %d director%s, %d edits", len(t.order), len(dirs.order), plural(len(dirs.order), "y", "ies"), total))
	ranked := dirs.mostCommon()
	for k, d := range ranked {
		if k == 10 {
			break
		}
		n, edits := len(files[d]), dirs.n[d]
		lines = append(lines, fmt.Sprintf("%s %s/  %d file%s, %d edit%s", result, d, n, plural(n, "", "s"), edits, plural(edits, "", "s")))
	}
	if len(ranked) > 10 {
		rest := 0
		for _, d := range ranked[10:] {
			rest += dirs.n[d]
		}
		more := len(ranked) - 10
		lines = append(lines, fmt.Sprintf("%s \U00002026 %d more director%s, %d edit%s", result, more, plural(more, "y", "ies"), rest, plural(rest, "", "s")))
	}
	return lines
}

// plural is one when n is 1, else many.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// filesIn counts the files in a folder, a link to a file counted as one; 0
// when it cannot be read.
func filesIn(dir string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if e.Type().IsRegular() {
			n++
			continue
		}
		if e.Type()&os.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(dir, e.Name())); err == nil && st.Mode().IsRegular() {
				n++
			}
		}
	}
	return n
}

// mostCommon are the counted strings, most first, ties in the order first
// seen.
func (c *counter) mostCommon() []string {
	out := append([]string(nil), c.order...)
	sort.SliceStable(out, func(i, j int) bool { return c.n[out[i]] > c.n[out[j]] })
	return out
}
