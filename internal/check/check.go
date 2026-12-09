// Package check says, after an agent of a charge starts, whether it started as
// it should: the agent named, or the newest agent of a charge to start in the
// project. It waits for the agent's first reply, then checks, from its own
// log and pipefall's errors.log:
//   - the handover the hook inserted: its parts whole and in order, and
//     joined, equal to a transcript the hook rendered (and which one), ending at the
//     line the transcript tool ends with; or, when none went in, whether one
//     was due;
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

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/cli"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

const usage = `usage: pipefall check [AGENT_ID] [--project DIR] [--data DIR] [--wait SECONDS]
       pipefall check --restore [SESSION_ID] [--project DIR] [--data DIR]

After starting an agent of a charge: did it start as it should? With no
AGENT_ID, the newest agent of a charge to start in the project.
With --restore, after a session compacted: did its record go back in as it
should? With no SESSION_ID, the session pipefall restored last in the project.

  --project DIR    the project's folder (default: this one)
  --data DIR       the state folder to use (default: pipefall's)
  --wait SECONDS   how long to wait for the agent's first reply (default: 300)
  --restore        check a session's last restore instead
`

// Poll is how often the check looks for the agent's first reply.
var Poll = 2 * time.Second

var labelled = regexp.MustCompile(`part (\d+) of (\d+)`)

// Main runs `pipefall check` and returns its exit status.
func Main(args []string, stdout, stderr io.Writer) int {
	// --restore takes its session after it, or as --restore=ID, or none.
	a, err := cli.ParseWith(args, []string{"project", "data", "wait", "restore"}, []string{"restore"})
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
		return checkRestore(stdout, stderr, session, a.Options["project"], a.Options["data"])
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
	fmt.Fprintf(stdout, "agent %s: %s%s\n", id, agentType, note)

	raw, err := os.ReadFile(log)
	if err != nil {
		fmt.Fprintf(stderr, "pipefall check: %v\n", err)
		return 1
	}
	records := decode(raw)
	given := attachments(records)
	started := start(records, log)
	folder := filepath.Join(charge.DataRoot(a.Options["data"]), filepath.Base(projectFolder))

	if pieces := handover(given); pieces == nil {
		line := "handover: NONE was inserted"
		if c != nil {
			if earlier := charge.PreviousLogBefore(projectFolder, agentType, id, started); earlier != "" {
				line += fmt.Sprintf(", though %s (session %s) was there to hand over: see the errors below",
					filepath.Base(earlier), filepath.Base(filepath.Dir(filepath.Dir(earlier))))
			} else {
				line += " (its first agent: none earlier)"
			}
		}
		fmt.Fprintln(stdout, line)
	} else {
		// The hook fitted the parts to the budget the agent before this one
		// set; with no charge or no such agent here, the parts are taken as
		// all that was meant to go in.
		fits := func(string, []string) int { return len(pieces) }
		if c != nil {
			if earlier := charge.PreviousLogBefore(projectFolder, agentType, id, started); earlier != "" {
				if info, err := os.Stat(earlier); err == nil {
					budget := c.Budget(earlier, info.Size())
					fmt.Fprintf(stdout, "budget: %s\n", budget.Says(c, earlier))
					fits = func(rendering string, cut []string) int {
						if rendering == "" {
							return len(pieces)
						}
						return budget.Count(cut, parts.Count, rendering)
					}
				}
			}
		}
		report(stdout, pieces, renderings(folder), "a transcript", fits)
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

// handover is the parts the hook inserted, or nil.
func handover(given []map[string]any) []string {
	for _, a := range given {
		if a["type"] != "hook_additional_context" {
			continue
		}
		switch content := a["content"].(type) {
		case string:
			if content != "" {
				return []string{content}
			}
		case []any:
			var pieces []string
			for _, piece := range content {
				if s, ok := piece.(string); ok {
					pieces = append(pieces, s)
				}
			}
			if len(pieces) > 0 {
				return pieces
			}
		}
		return nil
	}
	return nil
}

// report says whether the parts are whole and in order, and which of the
// renderings (noun) they make. Whole: they are the parts a hook gives for a
// rendering of this many pieces when count of them go in: count is asked of
// the rendering they make and its pieces, or of "" and nil when they make
// none.
func report(stdout io.Writer, pieces []string, candidates []string, noun string, count func(rendering string, pieces []string) int) {
	var numbers []int
	totals := map[int]bool{}
	var body strings.Builder
	for _, piece := range pieces {
		first, rest, _ := strings.Cut(piece, "\n")
		number, total := -1, -1
		if m := labelled.FindStringSubmatch(first); m != nil {
			fmt.Sscan(m[1], &number)
			fmt.Sscan(m[2], &total)
		}
		numbers = append(numbers, number)
		totals[total] = true
		body.WriteString(rest)
	}
	joined := body.String()
	var listed []int
	for total := range totals {
		listed = append(listed, total)
	}
	sort.Ints(listed)

	inOrder := true
	for i, number := range numbers {
		if number < 1 || (i > 0 && number <= numbers[i-1]) {
			inOrder = false
		}
	}
	total := listed[0]
	// The rendering they make: all of it, or its first piece and its newest.
	rendering, matched, cut := "NONE", "", []string(nil)
	for _, candidate := range candidates {
		content, err := text.ReadFile(candidate)
		if err != nil {
			continue
		}
		if content == joined {
			rendering, matched, cut = filepath.Base(candidate), candidate, parts.Cut(content)
			break
		}
		if len(listed) == 1 && firstAndNewest(numbers, total) {
			if c := parts.Cut(content); chosen(c, numbers, total) == joined {
				rendering, matched, cut = filepath.Base(candidate)+" (its first part and its newest)", candidate, c
				break
			}
		}
	}
	// Whole: the parts are the ones the hook gives for a rendering of this
	// many pieces, all of them or, when not all go in, the first and the
	// newest.
	k := count(matched, cut)
	var expected []int
	for entry := 1; entry <= k; entry++ {
		if n := parts.Piece(entry, total, k); n > 0 {
			expected = append(expected, n)
		}
	}
	whole := len(listed) == 1 && slices.Equal(numbers, expected)
	line := fmt.Sprintf("parts in order: %v, whole: %v (%d parts, labelled of %v)", inOrder, whole, len(numbers), listed)
	from, to := parts.Left(total, k)
	if whole && from > 0 {
		line += fmt.Sprintf("; parts %d to %d, the oldest after the first, did not fit", from, to)
	}
	fmt.Fprintln(stdout, line)
	fmt.Fprintf(stdout, "joined parts equal %s: %s\n", noun, rendering)
	fmt.Fprintf(stdout, "lines: %d; ends at the resume line: %v\n", len(text.SplitLines(joined, false)),
		strings.HasSuffix(strings.TrimRightFunc(joined, text.IsSpace), parts.ResumeLine))
}

// firstAndNewest reports whether numbers are a rendering's first piece and its
// newest, of total, with some left out between.
func firstAndNewest(numbers []int, total int) bool {
	if len(numbers) < 2 || len(numbers) >= total || numbers[0] != 1 {
		return false
	}
	for i, n := range numbers[1:] {
		if n != total-len(numbers)+2+i {
			return false
		}
	}
	return true
}

// chosen is the pieces of a rendering cut into total, numbered as given,
// joined; or "" when it is not cut into total.
func chosen(pieces []string, numbers []int, total int) string {
	if len(pieces) != total {
		return ""
	}
	var b strings.Builder
	for _, n := range numbers {
		b.WriteString(pieces[n-1])
	}
	return b.String()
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
		if !claude.MatchName(name, "", ".md") || !strings.Contains(name, "-last") || strings.HasSuffix(name, ".rendering.md") {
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
