// Package render makes the text of a transcript from a session's log: what
// the user said, what the assistant said, the calls it made and the ones
// that failed, the breaks where the session was compacted, interrupted or
// left for days.
//
// A log's records are read in order into a list of blocks, each a prompt, a
// reply, a call or an outcome, an event; then passes over the list leave
// out what the assistant reported on, show what the last calls in flight
// returned, shorten old shell commands, and mark the session's breaks.
package render

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/clean"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/ordered"
	"github.com/elijahmontenegro/pipefall/internal/paste"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// The marks a transcript is written with: the user's, the assistant's, the
// corner under which a call or an event sits, and the one an outcome sits
// under.
const (
	userGlyph      = "\U0000276F"
	assistantGlyph = "\U000025CF"
	action         = "\U000023BF "
	result         = "  \U000023BF "
)

// The events a session's breaks are written as.
const (
	Compacted     = action + "Session compacted and summarized" + clean.Ellipsis
	LimitOutcome  = action + "Context limit reached"
	InterruptMark = action + "Interrupted by user"
)

const (
	// reported holds the place of a block left out, until the end, so
	// that no block's index moves.
	reported = "\U0000E002"
	// appendixOpen and appendixClose hold what a hook put after the
	// transcript it inserted.
	appendixOpen, appendixClose = "\U0000E003", "\U0000E004"
	// gapSeconds is the silence that is a gap of its own.
	gapSeconds = 6 * 3600
	// quotedMinLines is how many lines a prompt must have to be cut as a
	// pasted conversation, with paste.QuotedMinMarkers turns.
	quotedMinLines = 200
	// fullCommandExchanges is how many exchanges at the end keep their shell
	// commands whole.
	fullCommandExchanges = 10
)

// Options are how a session is rendered.
type Options struct {
	// ShowTools shows calls and their outcomes; unset under --no-tools.
	ShowTools bool
	// DropReported leaves out the calls the assistant reported on after
	// them; unset under --verbose.
	DropReported bool
	// GistCommands elides old shell commands' bodies; unset under --verbose
	// and --full-commands.
	GistCommands bool
	// Keep is how many of the log's epochs stay word for word, the newest of
	// them (Log.Epochs): the summaries the session wrote at each compaction
	// stand in for what came before those. None leaves the whole log to its
	// summaries, and All leaves nothing to them. A log with no boundary to cut
	// at is rendered whole anyway.
	Keep int
	// Ladder puts the compaction summaries behind a cut; unset under
	// --no-summaries. A paste cut by shape stays cut only when the
	// document has a ladder to account for it.
	Ladder bool
	// RungLimit keeps only the newest that many summaries behind the cut,
	// for --rungs; 0 keeps them all.
	RungLimit int
	// LadderMarks leaves each rung and each hook's appendix between its
	// marks, for the document to say each thing once across sessions;
	// unset, the render does that itself and the marks go.
	LadderMarks bool
	// Resuming marks the session the document resumes: the last of it. It
	// alone keeps the calls in flight after the assistant's last words, and the
	// descriptions of the calls in a step it had not reported on.
	Resuming bool
	// Held says that the document's reader holds the summary of the log's newest
	// compaction: it is their own log, and Claude Code gave it to them.
	Held bool
	// KeepBranches keeps what a rewind or a regenerated answer left behind.
	KeepBranches bool
	// SinceGap, in days, makes a gap of that length or more a boundary.
	SinceGap float64
	// Rendering are the stems of the logs the document renders, for an
	// inserted transcript to point at; the log's own when nil.
	Rendering map[string]bool
	// Corpus is what the document's sessions have said, shared so that a
	// later session's copies of an earlier one are restatements.
	Corpus *paste.Set
	// Seen are the records rendered from an earlier session of the
	// document, which this one leaves out and adds to.
	Seen map[string]bool
}

// The ends of Options.Keep.
const (
	None = 0
	All  = math.MaxInt
)

// Session is a log rendered.
type Session struct {
	Meta logs.Session
	// ID is the log's stem.
	ID string
	// Text is the header and the body, which ends on the last thing the
	// log records.
	Text string
	// Notes say what the render left out or changed, a line each.
	Notes []string
	Stats Stats
}

// Stats are what a render counted for the header.
type Stats struct {
	Calls, Fails, Touched counter
	Skills                map[string]bool
	Background            int
	// Gisted and Saved are the shell calls whose body went, and the runes
	// it saved.
	Gisted, Saved int
}

// counter counts strings, and gives them most first, ties in the order
// first seen.
type counter struct {
	n     map[string]int
	order []string
}

func (c *counter) add(s string) {
	if c.n == nil {
		c.n = map[string]int{}
	}
	if _, ok := c.n[s]; !ok {
		c.order = append(c.order, s)
	}
	c.n[s]++
}

// toolInfo is what a call's result needs of it.
type toolInfo struct {
	known bool
	name  ordered.Value
}

type summaryAt struct {
	at   int
	text string
}

type quotedCut struct {
	at    int
	whole string
	runes int
}

type renderer struct {
	opts      Options
	path, id  string
	meta      logs.Session
	mixed     bool
	export    bool
	rendering map[string]bool
	dropped   map[string]bool
	judge     *paste.Judge
	worded    map[string]bool
	sent      *texts

	// out is the list of blocks, each followed by a blank entry unless the
	// block after it is attached.
	out []string
	// toolAt are the blocks that are a call or its outcome; reportsAt,
	// an agent's report or a task's notice; callOf, a call's block and the
	// call's id.
	toolAt    map[int]bool
	reportsAt map[int]bool
	callOf    map[int]string
	// returned is what each call returned, by its id; tools, what a
	// result needs of its call; caller, the call's tool, for the header.
	returned map[string]ordered.Value
	tools    map[string]toolInfo
	caller   map[string]string
	// muted are the calls left out, a lookup or a command run again, whose
	// results go with them; commands, the commands shown so far.
	muted    map[string]bool
	commands map[[2]string]bool
	// claimed are the records rendered, by uuid, and the block each landed
	// on, for a later session of the document to leave out.
	claimed map[string]int

	// turnOpen says a prompt or the assistant's words opened the turn the
	// next block is in; afterLookup, the last thing read was a lookup's
	// result, which is not shown; saidAt is the block of the assistant's
	// last words.
	turnOpen, afterLookup bool
	saidAt                int
	// reportedAt is the first block since the last report: since a turn ended, or
	// the work was handed back. described are the descriptions that calls were run
	// with, by their blocks. stops says that the log records why a message ended at
	// all, as early ones don't: without it, where the last report is can't be told.
	stops               bool
	reportedAt          int
	described           map[int]string
	lastTick, prevStamp string
	summaries           []summaryAt
	summaryUID          map[int]string
	gapCuts             []int
	quotedCuts          []quotedCut

	stats                       Stats
	ticks, shared, lookups      int
	repeats, stoodIn, elided    int
	pastes, quoted, quotedRunes int
	keptQuoted                  int
}

// Log is a session's log read into blocks, to be written as often as asked:
// reading a log is slow, and writing it again with another cut is not.
type Log struct {
	r      *renderer
	sheets map[sheetKey]*sheet
}

// Render renders the log at path.
func Render(path string, o Options) (*Session, error) {
	l, err := Read(path, o)
	if err != nil {
		return nil, err
	}
	return l.Write(o), nil
}

// Read reads the log at path. Of the options, those that decide what is read
// are ShowTools, KeepBranches, SinceGap, Rendering, Corpus and Seen; Write
// takes the rest.
//
// It goes through the log twice: once for what is only known at its end (what
// it says about itself, the records a rewind left behind, the messages that
// have words, what the user sent), and then to read it into blocks, each paste
// judged against what came before it on the way.
func Read(path string, o Options) (*Log, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	id := claude.Stem(path)
	r := &renderer{
		opts: o, path: path, id: id,
		meta:      logs.Session{Path: path},
		mixed:     !claude.IsAgent(path),
		export:    logs.IsExport(path),
		rendering: o.Rendering,
		toolAt:    map[int]bool{}, reportsAt: map[int]bool{}, callOf: map[int]string{},
		returned: map[string]ordered.Value{}, tools: map[string]toolInfo{},
		muted: map[string]bool{}, commands: map[[2]string]bool{}, caller: map[string]string{},
		claimed: map[string]int{}, summaryUID: map[int]string{}, described: map[int]string{},
		worded: map[string]bool{}, sent: &texts{has: map[string]bool{}},
		saidAt: -1,
	}
	r.stats.Skills = map[string]bool{}
	if r.rendering == nil {
		r.rendering = map[string]bool{id: true}
	}
	pruner := logs.PrunerOf(r.export)
	if err := logs.Each(path, func(rec logs.Record) error {
		r.meta.Add(rec.Value)
		pruner.Add(rec.Value)
		if key, ok := worded(rec.Value); ok {
			r.worded[key] = true
		}
		r.sent.addUser(rec.Value)
		return nil
	}); err != nil {
		return nil, err
	}
	if !o.KeepBranches {
		r.dropped = pruner.Dropped()
	}
	r.judge = &paste.Judge{Corpus: o.Corpus, Dropped: r.dropped}
	if err := logs.Each(path, func(rec logs.Record) error {
		r.judge.Add(rec.Value)
		r.record(rec)
		return nil
	}); err != nil {
		return nil, err
	}
	// Only the reading needed these, and in a long log they are large.
	r.sent, r.worded, r.judge = nil, nil, nil
	return &Log{r: r, sheets: map[sheetKey]*sheet{}}, nil
}

// Claimed reports whether the log holds, among the records it rendered, one
// of those seen.
func (l *Log) Claimed(seen map[string]bool) bool {
	for u := range l.r.claimed {
		if seen[u] {
			return true
		}
	}
	return false
}

// emit appends a block, directly under the one before when attach is set: a
// call and its outcome are one unit. A block the same as the one before is
// not repeated. tool and report say the block is a call or an outcome, or
// an agent's report or a task's notice.
func (r *renderer) emit(s string, attach, tool, report bool) bool {
	t := text.TrimSpace(s)
	if t == "" {
		return false
	}
	for k := len(r.out) - 1; k >= 0; k-- {
		if p := text.TrimSpace(r.out[k]); p != "" {
			if p == t {
				return false
			}
			break
		}
	}
	if attach && len(r.out) > 0 && text.TrimSpace(r.out[len(r.out)-1]) == "" {
		r.out = r.out[:len(r.out)-1]
	}
	r.out = append(r.out, s)
	r.afterLookup = false
	if tool {
		r.toolAt[len(r.out)-1] = true
	}
	if report {
		r.reportsAt[len(r.out)-1] = true
	}
	r.out = append(r.out, "")
	return true
}

// last is the index of the block emit appended last.
func (r *renderer) last() int { return len(r.out) - 2 }

// record reads one record of the log.
func (r *renderer) record(rec logs.Record) {
	if restored, ok := logs.RestoreOf(rec.Value); ok {
		r.restore(rec, restored)
	}
	d, synthetic, ok := r.admit(rec)
	if !ok {
		return
	}
	msg := d.Get("message")
	content := msg.Get("content")
	r.gap(d)
	uid := ""
	if u := d.Get("uuid"); truthy(u) {
		uid = asText(u)
	}
	if r.dropped[uid] {
		return
	}
	role := msg.Get("role").Str()
	// A loop's tick carries the user's words on a timer; the same tick
	// again is one fact, so a run of them is its first.
	if truthy(d.Get("isMeta")) && role == "user" {
		t := text.Squeeze(joinTexts(content, " ", false))
		if t == "" || t == r.lastTick {
			r.ticks++
			return
		}
		r.lastTick = t
	}
	if uid != "" {
		if r.opts.Seen[uid] {
			r.shared++
			return
		}
		r.claimed[uid] = len(r.out)
	}
	side := ""
	if truthy(d.Get("isSidechain")) && r.mixed {
		side = "[subagent] "
	}
	// An export hangs a compaction's summary on the reply that came first
	// after it, which carries its own words too.
	if cs := d.Get("compactionSummary"); truthy(cs) {
		r.summaries = append(r.summaries, summaryAt{len(r.out), summaryBody(asText(cs))})
		r.emit(Compacted, false, false, false)
	}
	// What the harness says alongside a turn is one line under it; an
	// image a call opened goes with the call.
	if role == "user" && truthy(d.Get("turnCompanion")) {
		if image, line, ok := companion(content); ok {
			if image && r.afterLookup {
				return
			}
			withCall := image && len(r.out) >= 2 && r.toolAt[r.last()]
			r.emit(result+" "+line, true, withCall, false)
			return
		}
	}
	if role == "user" && !allResults(content) {
		r.turnOpen = false
	}
	switch role {
	case "user":
		r.user(d, content, uid, side)
	case "assistant":
		r.assistant(d, msg, content, side, synthetic)
	}
}

// admit is a record as the render reads it, whether it is an API failure
// standing in for the assistant, and whether it is a message at all: a
// queued message becomes the prompt it was, and an API failure is passed
// over unless it is the context limit. A line that is not JSON says so.
func (r *renderer) admit(rec logs.Record) (d ordered.Value, synthetic, ok bool) {
	d = rec.Value
	if d.Kind == ordered.Missing {
		r.emit(fmt.Sprintf("[unparseable line %d]", rec.Line), false, false, false)
		return d, false, false
	}
	if d.Kind != ordered.Object {
		return d, false, false
	}
	if q, ok := r.queued(d); ok {
		d = q
	}
	msg := d.Get("message")
	if kind := d.Get("type").Str(); msg.Kind != ordered.Object || kind != "user" && kind != "assistant" {
		return d, false, false
	}
	// An API failure is written as the assistant's, though the model said
	// nothing: the call was retried and the work went on. The context limit
	// is kept: it is where the session ran out.
	synthetic = truthy(d.Get("isApiErrorMessage")) || msg.Get("model").Str() == "<synthetic>"
	if synthetic {
		body := joinTexts(msg.Get("content"), " ", false)
		if text.IndexFold(body, "prompt is too long") < 0 && text.IndexFold(body, "context limit reached") < 0 {
			return d, true, false
		}
	}
	return d, synthetic, true
}

// restore stands one line in for a restore: pipefall's insertion, after the
// session or the agent compacted, of its own record up to there, with its
// charge's before it where it carries one. This record holds its own already, so
// a restore is never rendered, and restores never nest. The line leaves the turn
// as it was: no one said anything.
func (r *renderer) restore(rec logs.Record, restored logs.Restore) {
	if u := rec.Value.Get("uuid"); truthy(u) && r.dropped[asText(u)] {
		return
	}
	r.emit(action+"[inserted by the "+restored.Hook+" hook] "+restoreLine(restored, r.mixed), false, false, false)
}

// restoreLine says what a restore was, or a handover that can't name what it
// held, without what it held, in a session's log or in an agent's.
func restoreLine(restored logs.Restore, session bool) string {
	own, given := "the session's own record up to this compaction", "restored"
	switch {
	case restored.Hook == "SubagentStart":
		own, given = "the transcript of the charge's work before this agent", "handed on"
	case !session:
		own = "the agent's record up to this compaction"
	}
	switch {
	case restored.Parts > 0:
		in := fmt.Sprintf("in %d parts", restored.Parts)
		if restored.Parts == 1 {
			in = "in 1 part"
		}
		lines := "lines"
		if restored.Lines == 1 {
			lines = "line"
		}
		return fmt.Sprintf("[%s, %s here by pipefall %s, %s %s, is not repeated]", own, given, in, text.Commas(int64(restored.Lines)), lines)
	case restored.Late:
		return "[" + own + " was to be " + given + " here by pipefall, but was not ready in time]"
	}
	return "[" + own + " was to be " + given + " here by pipefall, but could not be made]"
}

// allResults reports whether content is a list of tool results only.
func allResults(content ordered.Value) bool {
	if content.Kind != ordered.Array {
		return false
	}
	for _, b := range content.Arr {
		if b.Kind != ordered.Object || b.Get("type").Str() != "tool_result" {
			return false
		}
	}
	return true
}

// gap writes a gap of six hours or more between this record and the one
// before it.
func (r *renderer) gap(d ordered.Value) {
	stamp := d.Get("timestamp").Str()
	if stamp != "" && r.prevStamp != "" {
		gap := 0.0
		t1, ok1 := logs.Time(stamp)
		t0, ok0 := logs.Time(r.prevStamp)
		if ok1 && ok0 {
			gap = t1.Truncate(time.Microsecond).Sub(t0.Truncate(time.Microsecond)).Seconds()
		}
		if gap >= gapSeconds {
			hours := gap / 3600
			span := strconv.FormatFloat(hours, 'f', 0, 64) + " hours"
			if hours >= 48 {
				span = strconv.FormatFloat(hours/24, 'f', 0, 64) + " days"
			}
			r.emit("--- "+span+" pass ---", false, false, false)
			if r.opts.SinceGap > 0 && hours >= r.opts.SinceGap*24 {
				r.gapCuts = append(r.gapCuts, r.last())
			}
		}
	}
	if stamp != "" {
		r.prevStamp = stamp
	}
}

// user reads a user record: its text blocks and the results of calls.
func (r *renderer) user(d, content ordered.Value, uid, side string) {
	if logs.SkipUserMessage(content) {
		// A compaction summary is kept aside for the ladder, but the seam
		// stays: it is the only evidence a /compact happened.
		if whole := joinTexts(content, "\n", false); logs.IsCompactionSummary(whole) {
			r.summaryUID[len(r.out)] = uid
			r.summaries = append(r.summaries, summaryAt{len(r.out), summaryBody(whole)})
			r.emit(Compacted, false, false, false)
		}
		return
	}
	for i, b := range blocksOf(content) {
		if b.Kind != ordered.Object {
			continue
		}
		switch b.Get("type").Str() {
		case "text":
			r.userText(d, b, i, side)
		case "tool_result":
			r.toolResult(b)
		}
	}
}

// blocksOf are a message's blocks: its content's, or one text block when
// the content is a string.
func blocksOf(content ordered.Value) []ordered.Value {
	switch content.Kind {
	case ordered.String:
		b := ordered.Value{Kind: ordered.Object}
		b.Set("type", ordered.Str("text"))
		b.Set("text", content)
		return []ordered.Value{b}
	case ordered.Array:
		return content.Arr
	}
	return nil
}

// userText reads one text block of a user record.
func (r *renderer) userText(d, b ordered.Value, i int, side string) {
	raw := b.Get("text").Str()
	span, restated := r.judge.Marks[paste.Block{UUID: d.Get("uuid").Str(), Index: i}]
	if truthy(d.Get("hookContext")) {
		var replaced bool
		raw, replaced = r.standIn(raw)
		if replaced {
			r.stoodIn++
		}
		restated = false
	}
	if restated {
		var cut int
		raw, cut = paste.Elide(raw, span)
		r.elided += cut
		r.pastes++
	}
	t := text.TrimSpace(raw)
	switch {
	case t == "":
	case strings.HasPrefix(t, "Base directory for this skill:"):
		skill := strings.ReplaceAll(strings.TrimRightFunc(text.Lines(t)[0], text.IsSpace), "\\", "/")
		skill = skill[strings.LastIndex(skill, "/")+1:]
		r.stats.Skills[skill] = true
		r.emit(userGlyph+" "+side+"[skill loaded: "+skill+"]", false, false, false)
	case text.HasPrefixLower(t, "<task-notification>"):
		// A background task's completion is the outcome of a call.
		if r.opts.ShowTools {
			r.emit(simplifyTaskNotifications(t), false, false, true)
		}
	case strings.HasPrefix(t, logs.Interrupted):
		r.emit(InterruptMark, true, false, false)
	case compactCommand(t):
		// What /compact did is the seam above it.
	default:
		r.prompt(d, t, side)
	}
}

// compactCommand reports whether a prompt is only /compact or /clear.
func compactCommand(t string) bool {
	return strings.EqualFold(t, "/compact") || strings.EqualFold(t, "/clear")
}

// prompt writes what the user said, or what reached the session in the
// user's place: another agent's report, a hook's insertion.
func (r *renderer) prompt(d ordered.Value, t, side string) {
	body := paste.StripPreamble(clean.Tags(t))
	if !r.opts.ShowTools {
		body = paste.StripToolLines(body)
	}
	body = text.TrimSpace(body)
	lines := text.Lines(body)
	if len(lines) == 0 {
		// The whole block was machinery.
		return
	}
	// A subagent's final report reaches its parent as a message from
	// another session: a delegated result, rendered as one.
	if d.Get("turnOrigin").Str() == "peer" {
		if r.opts.ShowTools {
			r.emit(indented(action+side, lines), false, false, true)
			r.turnOpen = true
		}
		return
	}
	marks := paste.QuotedTurns(body)
	mark := userGlyph + " " + side
	if hook := d.Get("hookContext"); truthy(hook) {
		mark = action + side + "[inserted by the " + asText(hook) + " hook] "
	}
	// A transcript-shaped paste is cut: the conversation it holds can be
	// rendered from its own record.
	whole, cut := "", false
	if len(lines) >= quotedMinLines && marks >= paste.QuotedMinMarkers {
		r.quoted++
		r.quotedRunes += text.Len(body)
		whole, cut = indented(mark, lines), true
		lines = []string{fmt.Sprintf("%s \U00002014 %s lines, %s turns. Render that conversation directly: it is a session id or an export name away]",
			paste.ElidedNote, text.Commas(int64(len(lines))), text.Commas(int64(marks)))}
	}
	r.emit(indented(mark, lines), false, false, false)
	if cut && len(r.out) >= 2 {
		r.quotedCuts = append(r.quotedCuts, quotedCut{r.last(), whole, text.Len(body)})
	}
	r.turnOpen = true
}

// indented is lines as one block: the first after mark, the others
// indented two spaces, blank ones left blank.
func indented(mark string, lines []string) string {
	var b strings.Builder
	b.WriteString(mark + lines[0])
	for _, l := range lines[1:] {
		b.WriteByte('\n')
		if text.TrimSpace(l) != "" {
			b.WriteString("  " + l)
		}
	}
	return b.String()
}

// toolResult reads what a call returned. Only a failure is shown; a lookup's
// result goes with the lookup.
func (r *renderer) toolResult(b ordered.Value) {
	id := idKey(b.Get("tool_use_id"))
	if truthy(b.Get("is_error")) {
		name, ok := r.caller[id]
		if !ok {
			name = "?"
		}
		r.stats.Fails.add(name)
	}
	if r.muted[id] {
		r.afterLookup = true
		return
	}
	tool := r.tools[id]
	r.returned[id] = b
	if r.opts.ShowTools {
		r.emit(formatResult(b, tool), true, true, false)
	}
}

// assistant reads an assistant record: what it said and the calls it made.
func (r *renderer) assistant(d, msg, content ordered.Value, side string, synthetic bool) {
	blocks := blocksOf(content)
	for i, b := range blocks {
		if b.Kind != ordered.Object {
			continue
		}
		switch b.Get("type").Str() {
		case "text":
			// Trimmed and then cleaned, so what cleaning leaves at the
			// ends stays, white space and line ends included.
			t := clean.Tags(text.TrimSpace(b.Get("text").Str()))
			if t == "" {
				continue
			}
			// claude.ai marks a reply it cut off mid-generation, and the
			// mark is an interruption, not words.
			if r.export && i == len(blocks)-1 && t == logs.Interrupted+" by user]" {
				r.emit(InterruptMark, true, false, false)
				r.turnOpen = false
				continue
			}
			r.say(assistantGlyph+" "+side+t, synthetic)
		case "thinking":
			// A message that said nothing but its thinking (newer sessions
			// keep their running commentary there) says its thinking, as
			// it would its words. Thinking beside words is not printed.
			if r.worded[messageKey(d, msg)] {
				continue
			}
			if t := clean.Tags(text.TrimSpace(b.Get("thinking").Str())); t != "" {
				r.say(assistantGlyph+" "+side+t, synthetic)
			}
		case "tool_use":
			r.toolUse(b, side)
		case "tool_result":
			// A claude.ai export puts a call's outcome in the same
			// assistant message as the call.
			r.toolResult(b)
		}
	}
	if why := msg.Get("stop_reason").Str(); why != "" {
		r.stops = true
		if why == "end_turn" {
			r.reported()
		}
	}
}

// reported notes that what came so far has its report: the block after it can take
// the blank entry that the last one left.
func (r *renderer) reported() { r.reportedAt = len(r.out) - 1 }

// say writes the assistant's words, which open its turn. The words of an
// API failure are not the assistant's last words.
func (r *renderer) say(s string, synthetic bool) {
	if r.emit(s, r.turnOpen, false, false) && !synthetic {
		r.saidAt = r.last()
	}
	r.turnOpen = true
}

// toolUse reads a call. A lookup goes, and a command run again; a call that
// speaks to someone is words; any other is a call, under the turn it is in
// or opening one.
func (r *renderer) toolUse(b ordered.Value, side string) {
	input := b.Get("input")
	if input.Kind != ordered.Object {
		input = ordered.Value{Kind: ordered.Object}
	}
	name := b.Get("name")
	id := idKey(b.Get("id"))
	if name.Kind == ordered.String && lookupTools[name.Text] {
		r.muted[id] = true
		r.lookups++
		return
	}
	if cmd := input.Get("command"); truthy(cmd) {
		key := [2]string{idKey(name), asText(cmd)}
		if r.commands[key] {
			r.muted[id] = true
			r.repeats++
			return
		}
		r.commands[key] = true
	}
	tname := "?"
	if truthy(name) {
		tname = asText(name)
	}
	r.stats.Calls.add(tname)
	r.caller[id] = tname
	if mutatingTools[tname] {
		if fp := first(input, "file_path", "path"); truthy(fp) {
			r.stats.Touched.add(asText(fp))
		}
	}
	if truthy(input.Get("run_in_background")) {
		r.stats.Background++
	}
	r.tools[id] = toolInfo{known: true, name: name}
	if logs.HandsBack(tname) {
		defer r.reported()
	}
	if spoken := speech(tname, input); spoken != "" {
		if r.emit(assistantGlyph+" "+side+spoken, r.turnOpen, false, false) {
			r.saidAt = r.last()
		}
		r.turnOpen = true
		return
	}
	if !r.opts.ShowTools {
		return
	}
	// A call first in its turn has nothing above it to sit under, so it
	// takes the assistant's mark.
	glyph := assistantGlyph + " "
	if r.turnOpen {
		glyph = action
	}
	if r.emit(glyph+side+formatCall(name, input, r.meta.Cwd), r.turnOpen, true, false) {
		callID := ""
		if v := b.Get("id"); truthy(v) {
			callID = idKey(v)
		}
		r.callOf[r.last()] = callID
		if why := input.Get("description"); why.Kind == ordered.String {
			r.described[r.last()] = why.Text
		}
	}
	r.turnOpen = true
}

// idKey is a call's id as a key: a string as itself, anything else marked
// so that it never meets a string.
func idKey(v ordered.Value) string {
	switch v.Kind {
	case ordered.String:
		return v.Text
	case ordered.Missing, ordered.Null:
		return "\x00None"
	}
	return "\x00" + v.String()
}

func truthy(v ordered.Value) bool { return logs.Truthy(v) }

// shortID is enough of an id to name it: a uuid's first eight characters,
// a file's whole name.
func shortID(id string) string {
	if len(id) >= 14 && isHex(id[:8]) && id[8] == '-' && isHex(id[9:13]) && id[13] == '-' {
		return id[:8]
	}
	return id
}

func isHex(s string) bool {
	for _, c := range []byte(s) {
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F') {
			return false
		}
	}
	return true
}
