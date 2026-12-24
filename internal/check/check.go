// Package check says whether what pipefall put into a conversation went in as it
// should: an agent's handover, as it started, and an agent's or a session's last
// restore, after it compacted. The id says which conversation; with none, it is the
// newest agent of a charge to start in the project, or, with --restore, the one
// restored last.
//
// It reads the conversation's own log, where Claude Code records what its hooks
// printed (logs.Hooks), and what pipefall keeps, this version's and those
// before it:
//   - the parts are in order and none is missing, and joined as Claude Code joins
//     them, they equal a transcript pipefall made (and which one), byte for byte;
//     so does what the model was sent;
//   - or one line went in in place of the transcript, or nothing did;
//   - what failed: the hooks, by Claude Code's records, and pipefall, by its
//     errors.log.
//
// Of an agent it says more, once it has replied: which of the charge's agents its
// handover or its restore holds, whose work was left out of it to fit the parts, or,
// when no handover went in, whether one was due; the model it runs on; and its
// memory, every line of its index among what it was given.
//
// Claude Code records a hook's output only when it printed something, so the
// check never counts on a record of a hook that printed nothing: whether a
// handover was due is worked out from the logs, and pipefall's own failures
// are read from its errors.log.
package check

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/cli"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/missing"
	"github.com/elijahmontenegro/pipefall/internal/ordered"
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/render"
	"github.com/elijahmontenegro/pipefall/internal/sent"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

const usage = `usage: pipefall check [ID] [--restore] [--show] [--project DIR] [--data DIR] [--wait SECONDS]

Did what pipefall put in go in as it should? ID is an agent's, for the handover it
started with and the last restore after it compacted, or a session's, for its last
restore. With no ID, it is the newest agent of a charge to start in the project.

  --restore        with no ID, the session or agent pipefall restored last in the
                   project
  --project DIR    the project's folder (default: this one)
  --data DIR       the state folder to use (default: pipefall's)
  --wait SECONDS   how long to wait for an agent's first reply (default: 300)
  --show           say only what the model was sent: Claude Code's heading, and
                   whether the text after it is the transcript, byte for byte
`

// Poll is how often the check looks for the agent's first reply.
var Poll = 2 * time.Second

// checker checks a project's conversations.
type checker struct {
	stdout, stderr io.Writer
	project        string
	sessions       string // Claude Code's folder of the project's sessions
	place          string // where pipefall keeps what it makes for the project
	show           bool   // say only what the model was sent
	wait           time.Duration
}

// Main runs `pipefall check` and returns its exit status.
func Main(args []string, stdout, stderr io.Writer) int {
	// --restore stands alone, or takes the session as --restore=ID.
	a, err := cli.ParseWith(args, []string{"project", "data", "wait", "restore"}, []string{"restore", "show"})
	if errors.Is(err, cli.ErrHelp) {
		fmt.Fprint(stdout, usage)
		return 0
	}
	ids := a.Positional
	session, named := a.Options["restore"]
	if named {
		ids = append(ids, session)
	}
	if err == nil && (len(ids) > 1 || named && session == "") {
		err = errors.New("name one id, or none")
	}
	wait := 300
	if value, ok := a.Options["wait"]; ok && err == nil {
		if n, ok := text.ParseInt(value); ok && n >= 0 {
			wait = n
		} else {
			err = fmt.Errorf("--wait %q is not a number of seconds", value)
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "pipefall check: %v\n\n%s", err, usage)
		return 1
	}
	c := checker{stdout: stdout, stderr: stderr, project: claude.ProjectDir(a.Options["project"]),
		show: a.Flags["show"], wait: time.Duration(wait) * time.Second}
	c.sessions = claude.SessionsFolder(c.project)
	c.place = own.Place(a.Options["data"], c.sessions)
	restore, id := named || a.Flags["restore"], first(ids)
	log := func() string { return filepath.Join(c.sessions, id+".jsonl") }
	switch {
	case id == "" && restore:
		if id = c.lastRestored(); id == "" {
			fmt.Fprintf(stderr, "pipefall has restored nothing in %s yet: name a session or an agent\n", c.project)
			return 1
		}
		what := "agent"
		if claude.Exists(log()) {
			what = "session"
		}
		fmt.Fprintf(stdout, "the %s pipefall restored last here: %s\n", what, id)
	case id == "":
		if id = newestStart(c.sessions, c.project); id == "" {
			fmt.Fprintf(stderr, "no agent of a charge has started in %s yet\n", c.project)
			return 1
		}
		fmt.Fprintf(stdout, "the newest agent of a charge to start here: %s\n", id)
	}
	if claude.Exists(log()) {
		return c.session(id, log())
	}
	agent := strings.TrimPrefix(id, "agent-")
	if restore && claude.AgentLog(c.sessions, agent) == "" {
		fmt.Fprintf(stderr, "no log of session %s in %s\n", id, c.sessions)
		return 1
	}
	return c.agent(agent)
}

// agent checks an agent's start, and, once it has compacted, its last restore.
func (c checker) agent(id string) int {
	stdout := c.stdout
	log := firstReply(c.sessions, id, c.wait)
	if log == "" {
		fmt.Fprintf(c.stderr, "no session %s in %s, and no reply from an agent %s after %.0fs\n", id, c.project, id, c.wait.Seconds())
		return 1
	}
	agentType := claude.AgentType(log)
	if agentType == "" {
		agentType = "?"
	}
	ch := charge.Find(agentType, c.project)
	note := ""
	if ch == nil {
		note = " (takes no charge here)"
	}
	if !c.show {
		fmt.Fprintf(stdout, "agent %s: %s%s\n", id, agentType, note)
	}

	raw, err := os.ReadFile(log)
	if err != nil {
		fmt.Fprintf(c.stderr, "pipefall check: %v\n", err)
		return 1
	}
	records := decode(raw)
	given := attachments(records)
	started := began(log)

	found, err := scanRestore(log)
	if err != nil {
		fmt.Fprintf(c.stderr, "pipefall check: %v\n", err)
		return 1
	}
	if in, ok := insertion(raw, logs.HandoverKind); ok {
		c.holds(in, id)
		c.report("handover", in, id, log)
	} else if ch != nil || found.compactions == 0 {
		line := "handover: NONE was inserted"
		if ch != nil {
			line += due(charge.LineageOf(c.sessions, agentType, id, started))
		}
		fmt.Fprintln(stdout, line)
	}
	if found.compactions > 0 || found.restored {
		if !c.show {
			fmt.Fprintf(stdout, "compactions in its log: %d\n", found.compactions)
		}
		c.restore(found, id, log)
	}
	if c.show {
		return 0
	}

	var models []string
	for _, r := range records {
		if r["type"] != "assistant" {
			continue
		}
		if message, ok := r["message"].(map[string]any); ok {
			if model, ok := message["model"].(string); ok && model != "" && !slices.Contains(models, model) {
				models = append(models, model)
			}
		}
	}
	sort.Strings(models)
	quoted := make([]string, len(models))
	for i, model := range models {
		quoted[i] = "'" + model + "'"
	}
	// A hook's failure is an attachment record of its own, naming the hook; the
	// words alone may be anywhere in a log, in what an agent read or wrote.
	var hookErrors []string
	for _, a := range given {
		if a["type"] == "hook_non_blocking_error" {
			name, _ := a["hookName"].(string)
			if name == "" {
				name = "?"
			}
			hookErrors = append(hookErrors, name)
		}
	}
	failed := fmt.Sprint(len(hookErrors))
	if len(hookErrors) > 0 {
		failed += " (" + strings.Join(hookErrors, ", ") + ")"
	}
	fmt.Fprintf(stdout, "model: [%s]; hook errors in its log: %s; pipefall errors for it: %s\n",
		strings.Join(quoted, ", "), failed, c.failures(id))

	memory(stdout, ch, c.project, given, started)
	return 0
}

// holds names the agents of a charge whose work went into the conversation id, and
// what was left out of it to fit the parts.
func (c checker) holds(in logs.Insertion, id string) {
	held := slices.DeleteFunc(logs.SessionIDs(in.Text()), func(s string) bool { return s == id || s == "agent-"+id })
	if c.show || len(held) == 0 {
		return
	}
	fmt.Fprintf(c.stdout, "agents handed on: %d, the newest last: %s\n", len(held), strings.Join(held, ", "))
	for line := range strings.Lines(in.Text()) {
		if strings.HasPrefix(line, render.LeftOut) {
			fmt.Fprintf(c.stdout, "  %s\n", strings.TrimSpace(line))
		}
	}
}

// due says, of an agent that was given no handover, whether one was due: what
// of its charge had ended when it started, or who was at work.
func due(lineage charge.Lineage) string {
	switch n := len(lineage.Ended); {
	case n > 0:
		newest := lineage.Ended[n-1]
		return fmt.Sprintf(", though %d of the charge's agents had ended, the newest %s (session %s): see the errors below",
			n, newest.ID(), newest.Session())
	case len(lineage.Running) > 0:
		return fmt.Sprintf(", though it was to be told who of its charge was at work, %d then: see the errors below", len(lineage.Running))
	}
	return " (its first agent: none earlier)"
}

// firstReply is the agent's log once it holds a reply, or "" after wait.
func firstReply(projectFolder, id string, wait time.Duration) string {
	deadline := time.Now().Add(wait)
	for {
		if log := claude.AgentLog(projectFolder, id); log != "" {
			if replied, _ := claude.HasReplied(log); replied {
				return log
			}
		}
		if !time.Now().Before(deadline) {
			return ""
		}
		time.Sleep(min(Poll, time.Until(deadline)))
	}
}

// newestStart is the id of the newest agent of a charge to start in the
// project, or "".
func newestStart(projectFolder, project string) string {
	isCharge := map[string]bool{"": false}
	newest, newestTime := "", time.Time{}
	for _, log := range claude.AgentLogs(projectFolder) {
		agentType := claude.AgentType(log)
		takes, known := isCharge[agentType]
		if !known {
			takes = charge.Find(agentType, project) != nil
			isCharge[agentType] = takes
		}
		if !takes {
			continue
		}
		if at := began(log); newest == "" || at.After(newestTime) {
			newest, newestTime = strings.TrimPrefix(claude.Stem(log), "agent-"), at
		}
	}
	return newest
}

// began is when an agent started, or, where its log gives no time, when that
// was last written.
func began(log string) time.Time {
	if at := logs.Began(log); !at.IsZero() {
		return at
	}
	if info, err := os.Stat(log); err == nil {
		return info.ModTime()
	}
	return time.Time{}
}

// decode is a log's records, skipping any line that is not a JSON object.
func decode(raw []byte) []map[string]any {
	var records []map[string]any
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(nil, len(raw)+1)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var record map[string]any
		if json.Unmarshal(line, &record) == nil && record != nil {
			records = append(records, record)
		}
	}
	return records
}

// attachments are what Claude Code gave the agent beside its prompt.
func attachments(records []map[string]any) []map[string]any {
	var given []map[string]any
	for _, r := range records {
		if r["type"] != "attachment" {
			continue
		}
		if a, ok := r["attachment"].(map[string]any); ok {
			given = append(given, a)
		}
	}
	return given
}

// insertion is the first of a log's insertions of pipefall's of this kind, as
// the hooks Claude Code records say: the handover, or a restore.
func insertion(raw []byte, kind string) (logs.Insertion, bool) {
	var hooks logs.Hooks
	at := int64(0)
	for line := range bytes.Lines(raw) {
		here := at
		at += int64(len(line))
		if !bytes.Contains(line, []byte(`"hook_success"`)) && !bytes.Contains(line, []byte(`"hook_additional_context"`)) {
			continue
		}
		d, err := ordered.Decode(bytes.TrimSpace(line))
		if err != nil {
			continue
		}
		if in, ok := hooks.Read(d); ok && in.Kind == kind {
			in.At = here
			return in, true
		}
	}
	return logs.Insertion{}, false
}

// report says how what pipefall put into the conversation id (what: a handover or
// a restore) compares with the transcript it made: the parts in order, none missing,
// and joined, equal byte for byte to which transcript; then how what the model was sent
// compares with it (modelSaw). A part that went missing (its process crashed or was
// killed, or it could not say its piece) leaves a gap in the transcript's parts, which
// this names. Where one line went in in place of the transcript, it says that. With
// show, only what the model was sent is said.
func (c checker) report(what string, in logs.Insertion, id, log string) {
	stdout := c.stdout
	if in.Late || in.Failed {
		line := parts.Late
		if in.Failed {
			line = parts.Failed
		}
		fmt.Fprintf(stdout, "%s: one line went in in place of the transcript: %s\n", what, line)
		if len(in.Items) == 0 {
			return
		}
	}
	inOrder := missing.InOrder(in)
	matched, path, total := "NONE", "", 0
	var gone []int
	// The parts were cut for the join last seen when they were made: the one
	// seen now, or before any other was seen, the one measured.
	joiner := sent.Joiner()
	joiners := []string{joiner}
	if joiner != sent.Default {
		joiners = append(joiners, sent.Default)
	}
match:
	for _, j := range joiners {
		for _, candidate := range c.transcripts(id) {
			data, err := os.ReadFile(candidate)
			if err != nil {
				continue
			}
			content := string(data)
			cut := parts.CutWith(content, j)
			if content == parts.JoinWith(in.Items, j) {
				matched, path, total, joiner, inOrder = filepath.Base(candidate), candidate, len(cut), j, true
				break match
			}
			// The parts that did go in, at their places among the transcript's.
			if gaps, _, ok := missing.Went(in, cut); ok {
				how := " (some of its parts)"
				if len(gaps) == 0 {
					how = " (its parts, out of order)"
				}
				matched, path, total, gone, joiner = filepath.Base(candidate)+how, candidate, len(cut), gaps, j
				break match
			}
		}
	}
	joined := parts.JoinWith(in.Items, joiner)
	if !c.show {
		whole := inOrder && len(gone) == 0 && matched != "NONE" && in.Between == 0 && len(in.Items) == total
		line := fmt.Sprintf("parts in order: %v, whole: %v (%d of %d parts)", inOrder, whole, len(in.Items), max(total, len(in.Items)))
		if len(gone) > 0 {
			var names []string
			for _, n := range gone {
				names = append(names, fmt.Sprint(n))
			}
			line += "; missing: parts " + strings.Join(names, ", ") + ": their hooks printed nothing Claude Code took in"
		}
		if in.Others > 0 {
			line += fmt.Sprintf("; other hooks' texts in the same block: %d, %d of them between its parts", in.Others, in.Between)
		}
		fmt.Fprintln(stdout, line)
		fmt.Fprintf(stdout, "joined parts equal a transcript: %s\n", matched)
		fmt.Fprintf(stdout, "lines: %d\n", len(text.SplitLines(joined, false)))
	}
	modelSaw(stdout, log, in, path, joined, joiner)
}

// modelSaw says how the text the model was sent, after Claude Code's heading
// for this insertion, compares with the transcript, byte for byte, from the
// request record the log keeps of it; never what either says. Where the transcript
// names Claude Code's reminder tag, it says how often, for Claude Code writes the
// bracket of each its own way (sent.Written), and that is no difference. With no such
// record, as an older Claude Code kept none, it says the parts were joined
// here, as the join last seen joins them: a rebuild. Where the record shows a
// join other than that, it keeps it for the parts to come, and says so.
func modelSaw(stdout io.Writer, log string, in logs.Insertion, transcript, joined, joiner string) {
	var content string
	if transcript != "" {
		if data, err := os.ReadFile(transcript); err == nil {
			content = string(data)
		}
	}
	block, found := sent.Find(log, in)
	if !found {
		same := transcript != "" && joined == content
		fmt.Fprintf(stdout, "what the model was sent: no record of it in the log (an older Claude Code); "+
			"the parts joined here with %q, a rebuild, equal the transcript: %v\n", joiner, same)
		return
	}
	fmt.Fprintf(stdout, "Claude Code's heading: %q\n", block.Heading)
	same, at, tags := sent.Compare(block.Own, content)
	line := fmt.Sprintf("the model's text after the heading equals the transcript: %v", same && transcript != "")
	switch {
	case transcript == "":
		line += " (no transcript of pipefall's matches its parts)"
	case !same:
		line += fmt.Sprintf(", first difference at byte %d", at)
	}
	if tags > 0 {
		line += fmt.Sprintf(` (<system-reminder> tags in it, whose "<" Claude Code writes as "&lt;": %d)`, tags)
	}
	fmt.Fprintln(stdout, line)
	if seen, ok := sent.Observed(block.After, in.All); ok && seen != joiner {
		if learned, err := sent.Learn(seen, log); err == nil && learned {
			fmt.Fprintln(stdout, sent.Changed(joiner, seen))
		}
	}
}

// first is a list's first text, or "".
func first(list []string) string {
	if len(list) == 0 {
		return ""
	}
	return list[0]
}

// transcripts are those pipefall keeps that the conversation id may have been
// given, newest first; no whole record. Up to 0.5 a session's were in a folder of
// its own.
func (c checker) transcripts(id string) []string {
	type found struct {
		path string
		time time.Time
	}
	var all []found
	for _, folder := range []string{c.place, filepath.Join(c.place, "restore", id)} {
		entries, _ := os.ReadDir(folder)
		for _, entry := range entries {
			name := entry.Name()
			if !strings.HasSuffix(name, ".md") || strings.HasSuffix(name, "_transcript_all.md") || strings.HasSuffix(name, ".rendering.md") {
				continue
			}
			if info, err := entry.Info(); err == nil {
				all = append(all, found{filepath.Join(folder, name), info.ModTime()})
			}
		}
	}
	slices.SortStableFunc(all, func(a, b found) int { return b.time.Compare(a.time) })
	paths := make([]string, len(all))
	for i, f := range all {
		paths[i] = f.path
	}
	return paths
}

// lastRestored is the session or the agent that pipefall restored last in the
// project, by its records of the compactions, or "". Up to 0.5 they were in a folder
// of their own, and named the session so.
func (c checker) lastRestored() string {
	newest, newestTime := "", time.Time{}
	for _, folder := range []string{c.place, filepath.Join(c.place, "restore")} {
		entries, _ := os.ReadDir(folder)
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name(), ".event.json") {
				continue
			}
			var ev struct {
				Conversation string    `json:"conversation"`
				Hook         string    `json:"hook"`
				Session      string    `json:"session"`
				Created      time.Time `json:"created"`
			}
			data, err := os.ReadFile(filepath.Join(folder, entry.Name()))
			if err != nil || json.Unmarshal(data, &ev) != nil {
				continue
			}
			if ev.Hook == "SessionStart" {
				ev.Session = ev.Conversation
			}
			if ev.Session != "" && (newest == "" || ev.Created.After(newestTime)) {
				newest, newestTime = ev.Session, ev.Created
			}
		}
	}
	return newest
}

// failures counts the entries the project's errors.log holds for the
// conversation, whichever version wrote them, and says where that is.
func (c checker) failures(id string) string {
	path := filepath.Join(c.place, "errors.log")
	data, _ := os.ReadFile(path)
	head := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(id) + ` (?:restore|render|(?:restore )?part \d+)`)
	return fmt.Sprintf("%d (%s)", len(head.FindAllIndex(data, -1)), path)
}

// memory says how many lines of the charge's memory index the agent was given.
func memory(stdout io.Writer, c *charge.Charge, project string, given []map[string]any, started time.Time) {
	index := ""
	if c != nil {
		index = c.MemoryIndex(project)
	}
	if index == "" {
		fmt.Fprintln(stdout, "memory: none kept")
		return
	}
	content, err := text.ReadFile(index)
	if err != nil {
		fmt.Fprintf(stdout, "memory: no index yet at %s\n", index)
		return
	}
	var lines []string
	for _, line := range text.SplitLines(content, false) {
		if text.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	var seen strings.Builder
	for _, a := range given {
		strs(a, &seen)
	}
	found := 0
	for _, line := range lines {
		escaped := text.QuoteJSON(line)
		if strings.Contains(seen.String(), escaped[1:len(escaped)-1]) {
			found++
		}
	}
	note := ""
	if info, err := os.Stat(index); err == nil && found < len(lines) && info.ModTime().After(started) {
		note = " (the index changed after this agent started: lines added since are not among what it was given)"
	}
	fmt.Fprintf(stdout, "memory index lines: %d; found in what the agent was given: %d%s\n", len(lines), found, note)
}

// strs writes every string in v, keys too, escaped as QuoteJSON escapes them,
// each on a line of its own.
func strs(v any, out *strings.Builder) {
	switch v := v.(type) {
	case string:
		escaped := text.QuoteJSON(v)
		out.WriteString(escaped[1 : len(escaped)-1])
		out.WriteByte('\n')
	case map[string]any:
		for key, value := range v {
			strs(key, out)
			strs(value, out)
		}
	case []any:
		for _, value := range v {
			strs(value, out)
		}
	}
}
