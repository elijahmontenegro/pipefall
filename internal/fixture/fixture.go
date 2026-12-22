// Package fixture is for tests: a made-up project with Claude Code's folders
// beside it, all under a temporary folder, and a stand-in for pipefall's
// renderer that writes a known document and counts its runs.
//
// A test binary's TestMain puts Transcript in carry.Transcript's place. While
// the project's environment says PIPEFALL_TEST_STANDIN=1, as it does unless a
// test changes it, the stand-in renders; otherwise the real renderer does.
package fixture

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/proc"
	"github.com/elijahmontenegro/pipefall/internal/targs"
	"github.com/elijahmontenegro/pipefall/internal/text"
	"github.com/elijahmontenegro/pipefall/internal/transcript"
)

// Project is a made-up project with Claude Code's folders beside it.
type Project struct {
	t       *testing.T
	Base    string // the temporary folder everything is under
	Claude  string // Claude Code's folder
	Project string // the project, with a space in its name, as a person would type it
	Real    string // the project as Claude Code takes it: claude.RealPath of Project
	Data    string // pipefall's data folder
	Folder  string // the project's folder of sessions
	Session string // the session's own folder
	Env     []string
}

// New makes a project whose stand-in transcript tool writes lines lines.
func New(t *testing.T, lines int) *Project {
	t.Helper()
	base := t.TempDir()
	p := &Project{t: t, Base: base, Claude: filepath.Join(base, "claude"), Project: filepath.Join(base, "the project")}
	p.Data = filepath.Join(p.Claude, "pipefall", "state")
	must(t, os.MkdirAll(filepath.Join(p.Project, ".claude", "agents"), 0o755))
	// The temporary folder can be reached through a link (/var on a Mac is
	// /private/var) or by a short name (a Windows runner's TEMP): Claude Code
	// names the project's folder after the path as RealPath takes it, and
	// gives the hooks that path.
	p.Real = claude.RealPath(p.Project)
	p.Folder = filepath.Join(p.Claude, "projects", claude.ProjectKey(p.Real))
	p.Session = filepath.Join(p.Folder, "session-1")
	must(t, os.MkdirAll(filepath.Join(p.Session, "subagents"), 0o755))
	must(t, os.WriteFile(filepath.Join(p.Folder, "session-1.jsonl"), nil, 0o644))
	p.Env = []string{
		"CLAUDE_CONFIG_DIR=" + p.Claude,
		"CLAUDE_PLUGIN_DATA=" + p.Data,
		"CLAUDE_PROJECT_DIR=" + p.Real,
		"PIPEFALL_TEST_STANDIN=1",
		"PIPEFALL_TEST_LINES=" + strconv.Itoa(lines),
		"PIPEFALL_TEST_ORDERLOG=1",
	}
	// A test that fails shows how its parts kept the order, and what they
	// logged as errors.
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		filepath.WalkDir(p.Data, func(path string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && (d.Name() == "order.log" || d.Name() == "errors.log") {
				data, _ := os.ReadFile(path)
				t.Logf("%s:\n%s", strings.TrimPrefix(path, p.Base), data)
			}
			return nil
		})
	})
	return p
}

// Set changes one variable of the project's environment.
func (p *Project) Set(name, value string) {
	for i, kv := range p.Env {
		if strings.HasPrefix(kv, name+"=") {
			p.Env[i] = name + "=" + value
			return
		}
	}
	p.Env = append(p.Env, name+"="+value)
}

// FollowedInOrder reports, from the parts' own order notes, whether the parts
// listed went in one after another: each said its piece after it had seen the
// one listed before it end, by that part's own process, after that part had
// said its piece. match picks one start's notes by their key. The error says
// where the order isn't shown.
//
// The order is the notes' order in their log, where each is appended as it
// happens: a test's own clock of when each process ended misjudges on a busy
// machine, where it learns of the ends out of order, and a wall clock can
// step back between two notes of one process.
func (p *Project) FollowedInOrder(match func(key string) bool, went []int) error {
	groups := map[string][]note{}
	filepath.WalkDir(p.Data, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != parts.OrderLog {
			return nil
		}
		data, _ := os.ReadFile(path)
		for i, line := range strings.Split(string(data), "\n") {
			var n parts.OrderNote
			if json.Unmarshal([]byte(line), &n) == nil && match(n.Key) {
				groups[path+" "+n.Key] = append(groups[path+" "+n.Key], note{n, i})
			}
		}
		return nil
	})
	if len(groups) == 0 {
		return errors.New("no order notes for this start")
	}
	var first error
	for _, notes := range groups {
		err := followed(notes, went)
		if err == nil {
			return nil
		}
		if first == nil {
			first = err
		}
	}
	return first
}

// note is an order note and its place in its log.
type note struct {
	parts.OrderNote
	at int
}

// Noted reports whether a part of a start match picks has noted that it did
// did (an order note: "says", "followed", "missing").
func (p *Project) Noted(match func(key string) bool, part int, did string) bool {
	found := false
	filepath.WalkDir(p.Data, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != parts.OrderLog {
			return nil
		}
		data, _ := os.ReadFile(path)
		for _, line := range strings.Split(string(data), "\n") {
			var n parts.OrderNote
			if json.Unmarshal([]byte(line), &n) == nil && match(n.Key) && n.Part == part && n.Did == did {
				found = true
			}
		}
		return nil
	})
	return found
}

// Says is when each part of a start match picks said its piece, by its own
// note: from it, a test measures how late an outside observer learned of each
// part's end.
func (p *Project) Says(match func(key string) bool) map[int]time.Time {
	says := map[int]time.Time{}
	filepath.WalkDir(p.Data, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != parts.OrderLog {
			return nil
		}
		data, _ := os.ReadFile(path)
		for _, line := range strings.Split(string(data), "\n") {
			var n parts.OrderNote
			if json.Unmarshal([]byte(line), &n) == nil && match(n.Key) && n.Did == "says" {
				says[n.Part] = n.Time
			}
		}
		return nil
	})
	return says
}

// Observe reports, without failing, where a test, an outside process as Claude
// Code is, learned of the parts listed ending out of order, with how late it
// learned of each: its end stamp after the part's own note of saying its
// piece. The parts' own notes are what show the order (FollowedInOrder). When
// they show it, a reversal in the stamps is the observer's own lag: on a busy
// runner that reaches seconds (5.1 s on an Intel Mac in CI), against the
// AfterExit between two parts' ends, so no bound on it would both hold there
// and still see a misorder at that scale.
func (p *Project) Observe(match func(key string) bool, ended map[int]time.Time, list []int) {
	p.t.Helper()
	says := p.Says(match)
	for i := 1; i < len(list); i++ {
		a, b := list[i-1], list[i]
		if ended[b].After(ended[a]) {
			continue
		}
		p.t.Logf("the observer learned of part %d's end %s before part %d's: of part %d's %s after its note of saying its piece, of part %d's %s after",
			b, ended[a].Sub(ended[b]).Round(time.Millisecond), a,
			a, ended[a].Sub(says[a]).Round(time.Millisecond), b, ended[b].Sub(says[b]).Round(time.Millisecond))
	}
}

// followed checks one start's notes.
func followed(notes []note, went []int) error {
	says := map[int]note{}
	for _, n := range notes {
		if n.Did == "says" {
			if _, twice := says[n.Part]; twice {
				return fmt.Errorf("part %d said its piece twice", n.Part)
			}
			says[n.Part] = n
		}
	}
	for i, k := range went {
		said, ok := says[k]
		if !ok {
			return fmt.Errorf("part %d has no note of saying its piece", k)
		}
		if i == 0 {
			continue
		}
		j := went[i-1]
		var seen *note
		for _, n := range notes {
			if n.Did == "followed" && n.Part == k && n.Before == j {
				seen = &n
			}
		}
		switch {
		case seen == nil:
			return fmt.Errorf("part %d has no note of following part %d", k, j)
		case seen.BeforePID != says[j].PID:
			return fmt.Errorf("part %d followed pid %d, but part %d said its piece as pid %d", k, seen.BeforePID, j, says[j].PID)
		case seen.at < says[j].at:
			return fmt.Errorf("part %d saw part %d end before it said its piece", k, j)
		case said.at < seen.at:
			return fmt.Errorf("part %d said its piece before it saw part %d end", k, j)
		}
	}
	return nil
}

// Setenv puts the project's environment into this test process.
func (p *Project) Setenv() {
	for _, kv := range p.Env {
		name, value, _ := strings.Cut(kv, "=")
		p.t.Setenv(name, value)
	}
}

// Environ is this process's environment with the project's on top.
func (p *Project) Environ() []string {
	return append(os.Environ(), p.Env...)
}

// Define writes an agent definition: in the project's agents folder, or in
// where.
func (p *Project) Define(name, extra, where string) {
	if extra == "" {
		extra = "pipefall: true"
	}
	if where == "" {
		where = filepath.Join(p.Project, ".claude", "agents")
	}
	must(p.t, os.MkdirAll(where, 0o755))
	text := fmt.Sprintf("---\nname: %s\ndescription: test\nmemory: local\n%s\n---\n\nYou are an agent of a charge.\n", name, extra)
	must(p.t, os.WriteFile(filepath.Join(where, name+".md"), []byte(text), 0o644))
}

// Agent writes an agent's log and meta file in the session, the log age old,
// its reply stamped so. A nil meta writes the agent type; records are added
// after the hook's mark, before the reply.
func (p *Project) Agent(id, agentType string, replied bool, meta []byte, age time.Duration, records ...map[string]any) string {
	log := filepath.Join(p.Session, "subagents", "agent-"+id+".jsonl")
	all := []map[string]any{{"type": "attachment", "attachment": map[string]any{
		"type": "hook_success", "hookName": "SubagentStart:" + agentType}}}
	all = append(all, records...)
	if replied {
		all = append(all, map[string]any{"type": "assistant", "timestamp": time.Now().Add(-age).UTC().Format(time.RFC3339Nano),
			"message": map[string]any{"model": "test-model", "content": []any{}}})
	}
	var b strings.Builder
	for _, r := range all {
		line, err := json.Marshal(r)
		must(p.t, err)
		b.Write(line)
		b.WriteByte('\n')
	}
	must(p.t, os.WriteFile(log, []byte(b.String()), 0o644))
	if meta == nil {
		meta, _ = json.Marshal(map[string]string{"agentType": agentType})
	}
	must(p.t, os.WriteFile(filepath.Join(p.Session, "subagents", "agent-"+id+".meta.json"), meta, 0o644))
	if age > 0 {
		past := time.Now().Add(-age)
		must(p.t, os.Chtimes(log, past, past))
	}
	return log
}

// Live lists a session among those running now, as Claude Code lists them: with
// this test's process, which runs while the test does.
func (p *Project) Live(session string) {
	self := proc.Self()
	data, _ := json.Marshal(map[string]any{"pid": self.PID, "sessionId": session, "kind": "interactive",
		"procStart": strconv.FormatUint(max(self.Start, 1), 10)})
	folder := filepath.Join(p.Claude, "sessions")
	must(p.t, os.MkdirAll(folder, 0o755))
	must(p.t, os.WriteFile(filepath.Join(folder, strconv.Itoa(self.PID)+".json"), data, 0o644))
}

// exactOnly is the characters of a matcher Claude Code compares as exact
// strings rather than as a regular expression.
var exactOnly = regexp.MustCompile(`^[A-Za-z0-9_\-, |]*$`)

// Fires reports whether Claude Code runs a hook group with this matcher for
// an event whose value (for SubagentStart, the agent's type) is value, by the
// rule its hooks reference gives ("Matcher patterns"):
//   - "*", "" or no matcher: every value;
//   - only letters, digits, `_`, `-`, spaces, `,` and `|`: an exact string,
//     or a list of exact strings separated by `|` or `,`, with optional
//     surrounding whitespace;
//   - any other character: a JavaScript regular expression, tested with
//     RegExp.prototype.test, which succeeds on a match anywhere in the value.
//
// Go's regexp stands in for JavaScript's, which agrees with it on what
// pipefall's matchers hold: escaped characters, an alternation in a group,
// and ^ and $ with no multiline flag.
func Fires(matcher, value string) bool {
	switch {
	case matcher == "*" || matcher == "":
		return true
	case exactOnly.MatchString(matcher):
		for _, name := range strings.FieldsFunc(matcher, func(r rune) bool { return r == '|' || r == ',' }) {
			if strings.TrimSpace(name) == value {
				return true
			}
		}
		return false
	}
	re, err := regexp.Compile(matcher)
	return err == nil && re.MatchString(value)
}

// HandoverCommand and RestoreCommand are a part's command as Claude Code
// records it for pipefall's settings entry: the binary, its arguments.
func HandoverCommand(part, count int) string {
	return fmt.Sprintf("C:/work/home/.claude/pipefall/bin/9.9.9/pipefall.exe handover --part %d --parts %d", part, count)
}

func RestoreCommand(part, count int) string {
	return fmt.Sprintf("/home/someone/.claude/pipefall/bin/9.9.9/pipefall restore --part %d --parts %d", part, count)
}

// Hooked is what Claude Code records when an event's hooks print added
// contexts, as it does (measured on 2.1.340): a hook_success record for each,
// in the order they finished, as given, with its event, its name (the event
// and the matcher's value), its command and what it printed; then the hooks'
// added context, their texts in that order. A text from an empty print goes
// in no list.
func Hooked(event, value string, commands, texts []string) []map[string]any {
	var records []map[string]any
	var items []any
	for i, text := range texts {
		stdout, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": event, "additionalContext": text}})
		records = append(records, map[string]any{"type": "attachment", "timestamp": time.Now().UTC().Format(time.RFC3339Nano),
			"attachment": map[string]any{"type": "hook_success", "hookName": event + ":" + value, "toolUseID": "toolu-hooks",
				"hookEvent": event, "content": "", "stdout": string(stdout), "stderr": "", "exitCode": 0,
				"command": commands[i], "durationMs": 100 + i}})
		if text != "" {
			items = append(items, text)
		}
	}
	return append(records, map[string]any{"type": "attachment", "timestamp": time.Now().UTC().Format(time.RFC3339Nano),
		"attachment": map[string]any{"type": "hook_additional_context", "content": items, "hookName": event,
			"toolUseID": event, "hookEvent": event}})
}

// Labelled is records as some interactive sessions write them: each
// hook_success's command reads "command hook N", N counting those records
// in order, and every record names the session it is of, and the agent when
// agent is given (its bare id, as Claude Code writes it).
func Labelled(records []map[string]any, agent, session string) []map[string]any {
	n := 0
	for _, r := range records {
		if agent != "" {
			r["agentId"] = agent
		}
		r["sessionId"] = session
		if a, ok := r["attachment"].(map[string]any); ok && a["type"] == "hook_success" {
			n++
			a["command"] = fmt.Sprintf("command hook %d", n)
		}
	}
	return records
}

// Handed is a handover's parts as Claude Code records them, from parts given
// in the order they went in, numbered from 1, of count entries.
func Handed(agentType string, count int, texts ...string) []map[string]any {
	var commands []string
	for i := range texts {
		commands = append(commands, HandoverCommand(i+1, count))
	}
	return Hooked("SubagentStart", agentType, commands, texts)
}

// Restored is a restore's parts as Claude Code records them, from parts given
// in the order they went in, numbered from 1, of count entries.
func Restored(count int, texts ...string) []map[string]any {
	var commands []string
	for i := range texts {
		commands = append(commands, RestoreCommand(i+1, count))
	}
	return Hooked("SessionStart", "compact", commands, texts)
}

// Renders is what the stand-in transcript tool was run on, in order.
func (p *Project) Renders() []string {
	found, _ := filepath.Glob(filepath.Join(p.Data, "*", "runs.txt"))
	if len(found) == 0 {
		return nil
	}
	data, err := os.ReadFile(found[0])
	must(p.t, err)
	return text.SplitLines(string(data), false)
}

// Rendering is the one rendering the hook made, read as the hook reads it:
// exactly as written.
func (p *Project) Rendering() string {
	found, _ := filepath.Glob(filepath.Join(p.Data, "*", "*-parts*.md"))
	if len(found) == 0 {
		p.t.Fatal("no rendering")
	}
	data, err := os.ReadFile(found[0])
	must(p.t, err)
	return string(data)
}

// Line is the stand-in document's line n for a log, as PIPEFALL_TEST_LINE
// shapes it.
func Line(shape, logName string, n int) string {
	if shape == "" {
		return fmt.Sprintf("line %05d of the transcript of %s, said in words so the next agent knows it", n, logName)
	}
	return fmt.Sprintf("%s %05d", shape, n)
}

// Transcript renders as carry.Transcript does, the logs of a lineage with
// `--parts P -o <file>` (a handover's) or `--parts P -o <folder>/` (a
// restore's): the stand-in while PIPEFALL_TEST_STANDIN is 1, else pipefall's
// own renderer. The stand-in takes no other arguments, so a handover or a
// restore rendered any other way fails its tests.
func Transcript(lineage charge.Lineage, args ...string) (transcript.Written, error) {
	if os.Getenv("PIPEFALL_TEST_STANDIN") != "1" {
		return transcript.Render(lineage, args...)
	}
	if os.Getenv("PIPEFALL_TEST_FAIL") != "" {
		return transcript.Written{}, errors.New("the stand-in fails, as asked")
	}
	if len(lineage.Ended) == 0 || len(args) != 4 || args[0] != "--parts" || args[2] != "-o" {
		return transcript.Written{}, fmt.Errorf("the stand-in does not take %q of %d logs", args, len(lineage.Ended))
	}
	if out := args[3]; !strings.HasSuffix(out, string(filepath.Separator)) {
		return standInFile(lineage, args[1], out)
	}
	if len(lineage.Ended) != 1 {
		return transcript.Written{}, fmt.Errorf("a restore of %d logs", len(lineage.Ended))
	}
	return standInFolder(lineage.Ended[0].Upto, args[1], args[3])
}

// standInFile is a handover's render: it writes a document that names the
// lineage's sessions, then PIPEFALL_TEST_LINES lines named for the newest log,
// the newest of them that the renderer's cap leaves (a cap leaves out what is
// older, never the newest), with Windows line ends, kept within its parts
// (within), and counts its runs in runs.txt beside it.
func standInFile(lineage charge.Lineage, room, out string) (transcript.Written, error) {
	var names, sessions []string
	for _, a := range lineage.Ended {
		names = append(names, filepath.Base(a.Path))
		sessions = append(sessions, "- session: `"+a.ID()+"`")
	}
	newest := names[len(names)-1]
	if err := count(filepath.Join(filepath.Dir(out), "runs.txt"), strings.Join(names, " ")+" parts="+room); err != nil {
		return transcript.Written{}, err
	}
	lines, _ := strconv.Atoi(os.Getenv("PIPEFALL_TEST_LINES"))
	shape := os.Getenv("PIPEFALL_TEST_LINE")
	all := append([]string{fmt.Sprintf("# Context for continuing this work (%s)", newest)}, sessions...)
	for n := max(0, lines-targs.DefaultAround); n < lines; n++ {
		all = append(all, Line(shape, newest, n))
	}
	if err := os.WriteFile(out, []byte(within(all, "\r\n", room)), 0o644); err != nil {
		return transcript.Written{}, err
	}
	return transcript.Written{Document: out}, nil
}

// within is lines joined by end, each ended by it, kept within room parts as
// the renderer keeps a document within its --parts: the oldest lines after
// the first left out, as few as it can, and a line in their place saying so.
func within(lines []string, end, room string) string {
	n, _ := strconv.Atoi(room)
	join := func(lines []string) string { return strings.Join(lines, end) + end }
	if n <= 0 || len(parts.Cut(join(lines))) <= n {
		return join(lines)
	}
	without := func(k int) []string {
		kept := []string{lines[0], fmt.Sprintf("**Left out for length.** The %d lines before this one.", k)}
		return append(kept, lines[1+k:]...)
	}
	k := 1 + sort.Search(len(lines)-2, func(k int) bool { return len(parts.Cut(join(without(k+1)))) <= n })
	return join(without(min(k, len(lines)-2)))
}

// count adds a line to a file of runs.
func count(path, line string) error {
	runs, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer runs.Close()
	_, err = fmt.Fprintln(runs, line)
	return err
}

// standInFolder is a restore's render, as a person renders a session. As
// the renderer does, it needs CLAUDE_CONFIG_DIR's projects folder, and writes
// two files into the folder, a document and the whole record, each naming the
// log. Each has a line for every record of the log as far as it is read,
// marking an earlier restore, then PIPEFALL_TEST_LINES lines, and nothing
// after them, as the renderer adds nothing after the last thing a log records.
// PIPEFALL_TEST_SLEEP makes it slow. It counts its runs in runs.txt
// beside the folder.
func standInFolder(session logs.Upto, room, folder string) (transcript.Written, error) {
	log := session.Path
	if session.Size > 0 {
		undo, err := logs.Limit(log, session.Size)
		if err != nil {
			return transcript.Written{}, err
		}
		defer undo()
	}
	projects := filepath.Join(Home(), "projects")
	if info, err := os.Stat(projects); err != nil || !info.IsDir() {
		return transcript.Written{}, fmt.Errorf("transcript: no Claude projects directory at %s", projects)
	}
	if pause, err := time.ParseDuration(os.Getenv("PIPEFALL_TEST_SLEEP")); err == nil {
		time.Sleep(pause)
	}
	if err := count(filepath.Join(filepath.Dir(filepath.Clean(folder)), "runs.txt"), filepath.Base(log)+" restore"); err != nil {
		return transcript.Written{}, err
	}
	body := []string{fmt.Sprintf("It is the session log `%s` rendered.", log)}
	var hooks logs.Hooks
	err := logs.EachRaw(log, func(r logs.Record) error {
		mark := ""
		if in, ok := hooks.Read(r.Value); ok && in.Kind == logs.RestoreKind {
			mark = " (an earlier restore)"
		}
		body = append(body, fmt.Sprintf("record %d of the log%s", r.Line, mark))
		return nil
	})
	if err != nil {
		return transcript.Written{}, err
	}
	lines, _ := strconv.Atoi(os.Getenv("PIPEFALL_TEST_LINES"))
	for n := range lines {
		body = append(body, Line(os.Getenv("PIPEFALL_TEST_LINE"), filepath.Base(log), n))
	}
	stem := strings.TrimSuffix(filepath.Base(log), ".jsonl")
	id8 := stem[:min(8, len(stem))]
	w := transcript.Written{
		Document: filepath.Join(folder, "a-test-session_"+id8+"_transcript.md"),
		Whole:    filepath.Join(folder, "a-test-session_"+id8+"_transcript_all.md"),
	}
	for path, head := range map[string]string{w.Document: "# Context for continuing this work", w.Whole: "# The whole record"} {
		text := strings.Join(append([]string{head}, body...), "\n") + "\n"
		if path == w.Document {
			text = within(append([]string{head}, body...), "\n", room)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			return transcript.Written{}, err
		}
	}
	return w, nil
}

// Home is Claude Code's folder as the stand-in finds it.
func Home() string {
	if configured := os.Getenv("CLAUDE_CONFIG_DIR"); configured != "" {
		return filepath.Clean(configured)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude")
}

// WriteLog writes records as a log, one JSON object a line.
func WriteLog(t *testing.T, path string, records ...map[string]any) {
	t.Helper()
	var b strings.Builder
	for _, r := range records {
		line, err := json.Marshal(r)
		must(t, err)
		b.Write(line)
		b.WriteByte('\n')
	}
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte(b.String()), 0o644))
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
