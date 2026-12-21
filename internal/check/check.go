// Package check says, after an agent of a charge starts, whether it started as
// it should: the agent named, or the newest agent of a charge to start in the
// project. It waits for the agent's first reply, then checks, from its own
// log and pipefall's errors.log:
//   - the handover the hook inserted, known by the hooks Claude Code records
//     as having printed it: which of the charge's agents it holds, its parts
//     in order and none missing, and joined as Claude Code joins them, equal
//     byte for byte to a transcript the hook rendered (and which one); or,
//     when none went in, whether one was due;
//   - the model it runs on, and what failed;
//   - its memory: every line of its memory's index among what it was given.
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

	"github.com/elijahmontenegro/pipefall/internal/carry"
	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/cli"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/missing"
	"github.com/elijahmontenegro/pipefall/internal/ordered"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/sent"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

const usage = `usage: pipefall check [AGENT_ID] [--show] [--project DIR] [--data DIR] [--wait SECONDS]
       pipefall check --restore [SESSION_ID] [--show] [--project DIR] [--data DIR]

After starting an agent of a charge: did it start as it should? With no
AGENT_ID, the newest agent of a charge to start in the project.
With --restore, after a session compacted: did its record go back in as it
should? With no SESSION_ID, the session pipefall restored last in the project.

  --project DIR    the project's folder (default: this one)
  --data DIR       the state folder to use (default: pipefall's)
  --wait SECONDS   how long to wait for the agent's first reply (default: 300)
  --restore        check a session's last restore instead
  --show           say only what the model was sent: Claude Code's heading, and
                   whether the text after it is the transcript, byte for byte
`

// Poll is how often the check looks for the agent's first reply.
var Poll = 2 * time.Second

// Main runs `pipefall check` and returns its exit status.
func Main(args []string, stdout, stderr io.Writer) int {
	// --restore takes its session after it, or as --restore=ID, or none.
	a, err := cli.ParseWith(args, []string{"project", "data", "wait", "restore"}, []string{"restore", "show"})
	show := a.Flags["show"]
	if errors.Is(err, cli.ErrHelp) {
		fmt.Fprint(stdout, usage)
		return 0
	}
	if session, ok := a.Options["restore"]; (ok || a.Flags["restore"]) && err == nil {
		rest := a.Positional
		if !ok && len(rest) > 0 {
			session, rest = rest[0], rest[1:]
		}
		if len(rest) > 0 || (ok && session == "") {
			fmt.Fprintf(stderr, "pipefall check: --restore takes one session id, or none, and nothing else\n\n%s", usage)
			return 1
		}
		return checkRestore(stdout, stderr, session, a.Options["project"], a.Options["data"], show)
	}
	if err == nil && len(a.Positional) > 1 {
		err = errors.New("name one agent id, or none")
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
	project := claude.ProjectDir(a.Options["project"])
	projectFolder := claude.SessionsFolder(project)
	var id string
	if len(a.Positional) == 1 {
		id = a.Positional[0]
	} else if id = newestStart(projectFolder, project); id == "" {
		fmt.Fprintf(stderr, "no agent of a charge has started in %s yet\n", project)
		return 1
	} else {
		fmt.Fprintf(stdout, "the newest agent of a charge to start here: %s\n", id)
	}
	log := firstReply(projectFolder, id, time.Duration(wait)*time.Second)
	if log == "" {
		fmt.Fprintf(stderr, "no reply from agent %s in %s after %ds\n", id, project, wait)
		return 1
	}
	agentType, _ := claude.AgentType(claude.MetaFile(log))
	if agentType == "" {
		agentType = "?"
	}
	c := charge.Find(agentType, project)
	note := ""
	if c == nil {
		note = " (takes no charge here)"
	}
	if !show {
		fmt.Fprintf(stdout, "agent %s: %s%s\n", id, agentType, note)
	}

	raw, err := os.ReadFile(log)
	if err != nil {
		fmt.Fprintf(stderr, "pipefall check: %v\n", err)
		return 1
	}
	records := decode(raw)
	given := attachments(records)
	started := start(records, log)
	folder := filepath.Join(carry.DataRoot(a.Options["data"]), filepath.Base(projectFolder))

	if in, ok := insertion(raw, logs.HandoverKind); !ok {
		line := "handover: NONE was inserted"
		if c != nil {
			line += due(charge.LineageOf(projectFolder, agentType, id, started))
		}
		fmt.Fprintln(stdout, line)
	} else {
		if held := logs.SessionIDs(in.Text()); !show && len(held) > 0 {
			fmt.Fprintf(stdout, "agents handed on: %d, the newest last: %s\n", len(held), strings.Join(held, ", "))
		}
		report(stdout, in, renderings(folder), "a transcript", log, show)
	}
	if show {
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
	errorsLog := filepath.Join(folder, "errors.log")
	fmt.Fprintf(stdout, "model: [%s]; hook errors in its log: %s; pipefall errors for it: %d (%s)\n",
		strings.Join(quoted, ", "), failed, failures(errorsLog, id), errorsLog)

	memory(stdout, c, project, given, started)
	return 0
}

// due says, of an agent that was given no handover, whether one was due: what
// of its charge had ended when it started.
func due(lineage charge.Lineage) string {
	switch n := len(lineage.Ended); {
	case n > 0:
		newest := lineage.Ended[n-1]
		return fmt.Sprintf(", though %d of the charge's agents had ended, the newest %s (session %s): see the errors below",
			n, newest.ID(), newest.Session())
	case len(lineage.Running) > 0:
		return " (none of the charge's agents had ended: those there were, were still running)"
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
// project, by the first time its log records, or "". An agent's type is its
// meta file's, or, where that file can't be read, the one its log's
// SubagentStart hook names.
func newestStart(projectFolder, project string) string {
	isCharge := map[string]bool{}
	newest, newestTime := "", time.Time{}
	sessions, _ := os.ReadDir(projectFolder)
	for _, session := range sessions {
		folder := filepath.Join(projectFolder, session.Name(), "subagents")
		entries, err := os.ReadDir(folder)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !claude.MatchName(entry.Name(), "agent-", ".jsonl") {
				continue
			}
			log := filepath.Join(folder, entry.Name())
			agentType, readable := claude.AgentType(claude.MetaFile(log))
			if !readable {
				agentType = claude.HookType(log)
			}
			if agentType == "" {
				continue
			}
			takes, known := isCharge[agentType]
			if !known {
				takes = charge.Find(agentType, project) != nil
				isCharge[agentType] = takes
			}
			if !takes {
				continue
			}
			if began := startOf(log); newest == "" || began.After(newestTime) {
				newest, newestTime = strings.TrimPrefix(claude.Stem(log), "agent-"), began
			}
		}
	}
	return newest
}

// startOf is when an agent started: the first time among its log's first
// lines, else its log's own time.
func startOf(log string) time.Time {
	if f, err := os.Open(log); err == nil {
		defer f.Close()
		reader := bufio.NewReaderSize(f, 1<<16)
		for range 50 {
			line, err := reader.ReadBytes('\n')
			var r struct {
				Timestamp string `json:"timestamp"`
			}
			if json.Unmarshal(line, &r) == nil && r.Timestamp != "" {
				if t, err := time.Parse(time.RFC3339Nano, r.Timestamp); err == nil {
					return t
				}
			}
			if err != nil {
				break
			}
		}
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
	for line := range bytes.SplitSeq(raw, []byte("\n")) {
		if !bytes.Contains(line, []byte(`"hook_success"`)) && !bytes.Contains(line, []byte(`"hook_additional_context"`)) {
			continue
		}
		d, err := ordered.Decode(bytes.TrimSpace(line))
		if err != nil {
			continue
		}
		if in, ok := hooks.Read(d); ok && in.Kind == kind {
			return in, true
		}
	}
	return logs.Insertion{}, false
}

// report says how what pipefall put in compares with the transcript it
// rendered (noun): the parts in order, by the hooks that printed them, none
// missing, and joined, equal byte for byte to which of the candidates; then
// how what the model was sent compares with it (modelSaw). A part that went
// missing (its process crashed or was killed, or it could not say its piece)
// leaves a gap in the transcript's parts, which this names. With show, only
// what the model was sent is said.
func report(stdout io.Writer, in logs.Insertion, candidates []string, noun, log string, show bool) {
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
		for _, candidate := range candidates {
			data, err := os.ReadFile(candidate)
			if err != nil {
				continue
			}
			content := string(data)
			cut := parts.CutWith(content, j)
			if content == parts.JoinWith(in.Items, j) {
				matched, path, total, joiner = filepath.Base(candidate), candidate, len(cut), j
				break match
			}
			// The parts that did go in, at their places among the transcript's.
			if gaps, ok := missing.Gaps(in, cut); ok {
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
	if !show {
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
		fmt.Fprintf(stdout, "joined parts equal %s: %s\n", noun, matched)
		fmt.Fprintf(stdout, "lines: %d\n", len(text.SplitLines(joined, false)))
	}
	modelSaw(stdout, log, in, path, joined, joiner)
}

// modelSaw says how the text the model was sent, after Claude Code's heading
// for this insertion, compares with the transcript, byte for byte, from the
// request record the log keeps of it; never what either says. With no such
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
	block, found := sent.Find(log, 0, first(in.All))
	if !found {
		same := transcript != "" && joined == content
		fmt.Fprintf(stdout, "what the model was sent: no record of it in the log (an older Claude Code); "+
			"the parts joined here with %q, a rebuild, equal the transcript: %v\n", joiner, same)
		return
	}
	fmt.Fprintf(stdout, "Claude Code's heading: %q\n", block.Heading)
	switch same, at := sent.Compare(block.After, content); {
	case transcript == "":
		fmt.Fprintln(stdout, "the model's text after the heading equals the transcript: false (no transcript of pipefall's matches its parts)")
	case same:
		fmt.Fprintln(stdout, "the model's text after the heading equals the transcript: true")
	default:
		fmt.Fprintf(stdout, "the model's text after the heading equals the transcript: false, first difference at byte %d\n", at)
	}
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

// renderings are the hook's renderings in a project's folder, newest first.
func renderings(folder string) []string {
	entries, _ := os.ReadDir(folder)
	type found struct {
		path string
		time time.Time
	}
	var all []found
	for _, entry := range entries {
		name := entry.Name()
		// Until 0.5 a rendering's name ended in the number of sessions it held.
		if !claude.MatchName(name, "", ".md") || !strings.Contains(name, "-parts") && !strings.Contains(name, "-last") || strings.HasSuffix(name, ".rendering.md") {
			continue
		}
		path := filepath.Join(folder, name)
		if info, err := os.Stat(path); err == nil {
			all = append(all, found{path, info.ModTime()})
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].time.After(all[j].time) })
	paths := make([]string, len(all))
	for i, f := range all {
		paths[i] = f.path
	}
	return paths
}

// start is when the agent started: its first record's time, else its log's.
func start(records []map[string]any, log string) time.Time {
	for _, r := range records {
		if stamp, ok := r["timestamp"].(string); ok {
			if t, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
				return t
			}
		}
	}
	if info, err := os.Stat(log); err == nil {
		return info.ModTime()
	}
	return time.Now()
}

// failures counts the entries errors.log holds for the agent.
func failures(errorsLog, id string) int {
	data, err := os.ReadFile(errorsLog)
	if err != nil {
		return 0
	}
	head := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(id) + ` part \d+`)
	return len(head.FindAllIndex(data, -1))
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
