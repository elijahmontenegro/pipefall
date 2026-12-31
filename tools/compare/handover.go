package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/proc"
)

// The handover mode replays every past start of a charge: what each build
// hands the agent that started then. It lays a copy of the charge's logs out in
// the scratch folder and grows it from start to start, each log as far as it
// had been written then and stamped with that time, and runs each build's
// `pipefall next` on it, which renders as the hook does. The sessions' own logs
// are not copied: a stub of each holds only the notes of its agents' ends. A
// session is listed as running while one of its agents was in the middle of a
// run.
//
// What had ended by a start is read here from the logs on their own, not by
// pipefall's code: an agent was still running when it went on after the start
// with no new message to it. So is whether an agent's work was in what was
// handed on, or only its name, the rest left out to fit the parts: by whether
// its last words are there. Of an agent still running, what it had reported on is
// finished work, and what it had said since is not.

// replay is a charge replayed.
type replay struct {
	number   int
	project  string // the project's folder of sessions
	kind     string // the agents' type
	agents   []*worker
	sessions map[string][]note
	starts   []*worker // the agents by when they started
}

// worker is an agent of the charge.
type worker struct {
	session, id string
	path        string
	// begun is when the agent started: the time of its first user's record, its
	// first step. Claude Code can put copies of what the person told the session
	// before that one, with the times they were said.
	begun   time.Time
	records []record
	grown   int64 // how much of the log its copy holds
}

// record is a record of a log: when it was made, where it ends, what it is of
// the conversation, whether it is the agent's own words or call, and a line of
// those words to know them by.
type record struct {
	at    time.Time
	end   int64
	kind  string // "asked", "worked", "ended", or "" for no part of it
	own   bool
	words string
}

// note is what a session's log records of an agent's end.
type note struct {
	at   time.Time
	line string // a record of the same shape, with nothing else in it
}

// short is an id as the report gives it.
func (w *worker) short() string {
	if len(w.id) > 8 {
		return w.id[:8]
	}
	return w.id
}

// last is when the agent's log was last written.
func (w *worker) last() time.Time { return w.records[len(w.records)-1].at }

// upto is how much of the agent's log had been written by a time, when it was
// last written then, and a line of the agent's last words in it.
func (w *worker) upto(at time.Time) (end int64, last time.Time, words string) {
	if at.Before(w.begun) {
		return 0, last, ""
	}
	for _, r := range w.records {
		if r.at.After(at) {
			break
		}
		end, last = r.end, r.at
		if r.words != "" {
			words = r.words
		}
	}
	return end, last, words
}

// stood is what the agent was doing at a time: "running", "ended", or "" when
// it had not started, or had ended with no reply of its own.
func (w *worker) stood(at time.Time) string {
	before, after, replied := "", "", false
	for _, r := range w.records {
		switch {
		case r.kind == "":
		case !r.at.After(at):
			before = r.kind
			replied = replied || r.own
		case after == "":
			after = r.kind
		}
	}
	switch {
	case before == "":
		return ""
	case before != "ended" && after != "" && after != "asked":
		return "running"
	case !replied:
		return ""
	}
	return "ended"
}

// tasks is what the agent had said by a time, a line of each: at the end of the last
// task it had reported on, and of the one it was on since.
func (w *worker) tasks(at time.Time) (reported, since string) {
	for _, r := range w.records {
		if r.at.After(at) {
			break
		}
		if r.own && r.words != "" {
			since = r.words
		}
		if r.own && r.kind == "ended" {
			reported, since = since, ""
		}
	}
	return reported, since
}

// handed is what one build handed an agent that started: the agents it holds,
// whether some of their work was left out to fit the parts, and those of them
// whose last words, and so all of their work, were; and of the agents still running,
// those whose unfinished task is in it, and those whose finished ones aren't.
type handed struct {
	ids   []string
	over  bool
	cut   []string
	early []string
	kept  []string
	lines int
	parts int
	took  time.Duration
	err   error
	// sum is the document's fingerprint, the folder it was written into, which it
	// names its whole record in, aside.
	sum [sha256.Size]byte
}

func handoverMode(args []string) error {
	var o options
	var lines bool
	var newest int
	fs := flag.NewFlagSet("handover", flag.ExitOnError)
	fs.StringVar(&o.old, "a", "", "the build to compare against: a pipefall binary, or a revision of this repository")
	fs.StringVar(&o.new, "b", "", "the build to check: a pipefall binary, or a revision (default: the working tree)")
	fs.StringVar(&o.scratch, "scratch", "", "the folder builds and copies go in (default: a new one in the system's temporary folder)")
	fs.StringVar(&o.now, "now", "2026-01-01T12:00:00+00:00", "the present, for both builds")
	fs.BoolVar(&o.keep, "keep", false, "leave the scratch folder in place")
	fs.IntVar(&o.jobs, "j", 1, "how many charges to replay at once")
	fs.BoolVar(&lines, "each", false, "print a line for each start")
	fs.IntVar(&newest, "starts", 0, "only the newest N starts of each charge (0: every one)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if o.old == "" {
		return errors.New("-a names the build to compare against")
	}
	charges, err := chargesOf(fs.Args())
	if err != nil {
		return err
	}
	if o.scratch == "" {
		o.scratch, err = os.MkdirTemp("", "pipefall-compare-")
	} else {
		err = os.MkdirAll(o.scratch, 0o755)
	}
	if err != nil {
		return err
	}
	defer o.done()
	a, b, err := builds(&o)
	if err != nil {
		return err
	}
	fmt.Printf("compare: %d charges replayed; A is %s, B is %s\n", len(charges), a.what, b.what)
	var mu sync.Mutex
	worse := 0
	each(len(charges), max(o.jobs, 1), func(i int) {
		report, ok := charges[i].run(&o, a, b, newest, lines)
		mu.Lock()
		defer mu.Unlock()
		if !ok {
			worse++
		}
		fmt.Print(report)
	})
	if worse > 0 {
		return fmt.Errorf("in %d charges B loses an agent's work, hands on one still running, or fails", worse)
	}
	return nil
}

// chargesOf finds the charges of the projects named by their folders, or of
// every project with sessions here: the agent types that carry one, by their
// definitions, with agents in the project.
func chargesOf(projects []string) ([]*replay, error) {
	var folders []string
	for _, p := range projects {
		folders = append(folders, claude.SessionsFolder(claude.RealPath(p)))
	}
	if len(projects) == 0 {
		folders, _ = filepath.Glob(filepath.Join(logs.ProjectsRoot(), "*"))
	}
	var list []*replay
	for _, folder := range folders {
		found := map[string]*replay{"": nil}
		for _, log := range claude.AgentLogs(folder) {
			kind := claude.AgentType(log)
			r, known := found[kind]
			if !known {
				if charge.Find(kind, claude.ProjectOf(folder, log)) != nil {
					r = &replay{project: folder, kind: kind, sessions: map[string][]note{}}
					list = append(list, r)
				}
				found[kind] = r
			}
			if r == nil {
				continue
			}
			session := claude.Stem(claude.SessionLog(log))
			w := &worker{session: session, id: strings.TrimPrefix(claude.Stem(log), "agent-"), path: log}
			if w.read(); len(w.records) > 0 {
				r.agents = append(r.agents, w)
				r.sessions[session] = nil
			}
		}
	}
	if len(list) == 0 {
		return nil, errors.New("no charge has agents here: name a project's folder, or none for every project's")
	}
	for i, r := range list {
		r.number = i + 1
		r.starts = slices.Clone(r.agents)
		slices.SortFunc(r.starts, func(a, b *worker) int { return a.begun.Compare(b.begun) })
	}
	return list, nil
}

// read reads what the replay needs of the agent's log. A record with no time of
// its own goes with the one before it.
func (w *worker) read() {
	f, err := os.Open(w.path)
	if err != nil {
		return
	}
	defer f.Close()
	var list []record
	defer func() {
		if w.records = list; w.begun.IsZero() && len(list) > 0 {
			w.begun = list[0].at
		}
	}()
	end := int64(0)
	reader := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := reader.ReadBytes('\n')
		end += int64(len(line))
		if err != nil && len(line) == 0 {
			return
		}
		var r struct {
			Type      string `json:"type"`
			Timestamp string `json:"timestamp"`
			APIError  bool   `json:"isApiErrorMessage"`
			Companion bool   `json:"turnCompanion"`
			Own       bool   `json:"ownNote"`
			Summary   bool   `json:"isCompactSummary"`
			Message   struct {
				Model   string          `json:"model"`
				Stop    string          `json:"stop_reason"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		json.Unmarshal(line, &r)
		at, timed := logs.Time(r.Timestamp)
		if !timed {
			if len(list) > 0 {
				list[len(list)-1].end = end
			}
			continue
		}
		rec := record{at: at, end: end}
		if r.Type == "user" && w.begun.IsZero() {
			w.begun = at
		}
		text := string(r.Message.Content)
		switch {
		case r.Type == "user" && r.Summary: // a compaction: no part of what was said
		case r.Type == "user" && (r.Companion || r.Own):
			rec.kind = "worked"
		case r.Type == "user" && strings.Contains(text, `"[Request interrupted`):
			rec.kind = "ended"
		case r.Type == "user" && (strings.HasPrefix(text, `"`) || strings.Contains(text, `"type":"text"`) && !strings.Contains(text, `"type":"tool_result"`)):
			rec.kind = "asked"
		case r.Type == "user":
			rec.kind = "worked"
			// What a report's hand-back returned is after the end.
			for i := len(list) - 1; i >= 0; i-- {
				if list[i].kind != "" {
					if list[i].kind == "ended" {
						rec.kind = "ended"
					}
					break
				}
			}
		case r.Type != "assistant", r.Message.Model == "<synthetic>" && !r.APIError:
		case r.APIError:
			rec.kind = "ended"
		case r.Message.Stop == "end_turn", handsBack(r.Message.Content):
			rec.kind, rec.own = "ended", true
		default:
			rec.kind, rec.own = "worked", true
		}
		if rec.own {
			rec.words = lineOf(r.Message.Content)
		}
		// Times can step back a little between two records written together.
		if n := len(list); n > 0 && rec.at.Before(list[n-1].at) {
			rec.at = list[n-1].at
		}
		list = append(list, rec)
	}
}

// handsBack reports whether a message holds the call that hands an agent's work back.
func handsBack(content json.RawMessage) bool {
	var blocks []struct {
		Type string `json:"type"`
		Name string `json:"name"`
	}
	json.Unmarshal(content, &blocks)
	for _, b := range blocks {
		if b.Type == "tool_use" && logs.HandsBack(b.Name) {
			return true
		}
	}
	return false
}

// lineOf is a line of a message's words, or of the report it hands back, as a
// transcript prints it: its longest, as far as 200 characters, among those with no
// tag, which a transcript may leave out. "" when it has none.
func lineOf(content json.RawMessage) string {
	var blocks []struct {
		Text  string `json:"text"`
		Name  string `json:"name"`
		Input struct {
			Message string `json:"message"`
		} `json:"input"`
	}
	json.Unmarshal(content, &blocks)
	longest := ""
	for _, b := range blocks {
		words := b.Text
		if b.Name == "SubagentHandback" {
			words = b.Input.Message
		}
		for l := range strings.Lines(words) {
			if l = strings.TrimSpace(l); len(l) > len(longest) && !strings.Contains(l, "<") {
				longest = l
			}
		}
	}
	if r := []rune(longest); len(r) > 200 {
		return string(r[:200])
	}
	return longest
}

// notes reads, once, what the sessions' logs record of the charge's agents'
// ends.
func (r *replay) notes() {
	ids := map[string]bool{}
	for _, w := range r.agents {
		ids[w.id] = true
	}
	task := regexp.MustCompile(`<task-id>([0-9A-Za-z_-]+)</task-id>`)
	for session := range r.sessions {
		f, err := os.Open(filepath.Join(r.project, session+".jsonl"))
		if err != nil {
			continue
		}
		reader := bufio.NewReaderSize(f, 1<<20)
		for {
			line, err := reader.ReadBytes('\n')
			if bytes.Contains(line, []byte(`"queue-operation"`)) && bytes.Contains(line, []byte("<task-id>")) || bytes.Contains(line, []byte(`"toolUseResult"`)) && bytes.Contains(line, []byte(`"agentId"`)) {
				var d struct {
					Type      string `json:"type"`
					Timestamp string `json:"timestamp"`
					Content   string `json:"content"`
					Result    struct {
						Agent  string `json:"agentId"`
						Status string `json:"status"`
					} `json:"toolUseResult"`
				}
				json.Unmarshal(line, &d)
				if at, ok := logs.Time(d.Timestamp); ok {
					for _, m := range task.FindAllStringSubmatch(d.Content, -1) {
						if ids[m[1]] && strings.Contains(d.Content, "<status>") {
							r.sessions[session] = append(r.sessions[session], note{at, fmt.Sprintf(
								`{"type":"queue-operation","timestamp":%q,"content":"<task-notification><task-id>%s</task-id><status>ended</status></task-notification>"}`, d.Timestamp, m[1])})
						}
					}
					if ids[d.Result.Agent] && d.Result.Status != "" {
						r.sessions[session] = append(r.sessions[session], note{at, fmt.Sprintf(
							`{"type":"user","timestamp":%q,"toolUseResult":{"agentId":%q,"status":%q}}`, d.Timestamp, d.Result.Agent, d.Result.Status)})
					}
				}
			}
			if err != nil {
				break
			}
		}
		f.Close()
	}
}

// run replays the charge's starts with both builds, and says what each handed
// on. ok is false when B lost an agent's work, handed on one still running, or
// failed.
func (r *replay) run(o *options, a, b *side, newest int, lines bool) (report string, ok bool) {
	r.notes()
	dir := filepath.Join(o.scratch, "charge-"+strconv.Itoa(r.number))
	if !o.keep {
		defer os.RemoveAll(dir)
	}
	stage, err := newStage(r, dir)
	if err != nil {
		return fmt.Sprintf("charge %d: %v\n", r.number, err), false
	}
	defer stage.close()
	starts := r.starts
	if newest > 0 && newest < len(starts) {
		starts = starts[len(starts)-newest:]
	}
	var out strings.Builder
	got := map[*side][]handed{}
	for i, w := range starts {
		if err := stage.grow(w); err != nil {
			return fmt.Sprintf("charge %d: %v\n", r.number, err), false
		}
		line := fmt.Sprintf("  start %d of %d, %s:", len(r.starts)-len(starts)+i+1, len(r.starts), w.short())
		for _, s := range []*side{a, b} {
			h := stage.next(o, s, w)
			got[s] = append(got[s], h)
			line += fmt.Sprintf(" %s %d agents, %d lines, %d parts;", s.name, len(h.ids), h.lines, h.parts)
		}
		if running := r.running(w); len(running) > 0 {
			line += fmt.Sprintf(" %d still running", len(running))
		}
		if lines {
			out.WriteString(line + "\n")
		}
	}
	head := fmt.Sprintf("charge %d of project %s: %d agents, %d starts replayed\n", r.number, fileID(r.project), len(r.agents), len(starts))
	text, ok := head+out.String(), true
	for _, s := range []*side{a, b} {
		t, fine := r.sum(s, starts, got[s])
		text += t
		if s == b {
			ok = fine
		}
	}
	same := 0
	for i := range starts {
		if got[a][i].sum == got[b][i].sum && got[a][i].err == nil && got[b][i].err == nil {
			same++
		}
	}
	return text + fmt.Sprintf("  the same document from both at %d of %d starts\n", same, len(starts)), ok
}

// running are the charge's agents in the middle of a run when w started.
func (r *replay) running(w *worker) map[string]bool {
	list := map[string]bool{}
	for _, other := range r.agents {
		if other != w && other.stood(w.begun) == "running" {
			list[other.id] = true
		}
	}
	return list
}

// sum says what a build handed on over the starts.
func (r *replay) sum(s *side, starts []*worker, got []handed) (string, bool) {
	var counts, lines, room []int
	var took, longest time.Duration
	var early, kept, over, failed []string
	for i, w := range starts {
		h := got[i]
		took, longest = took+h.took, max(longest, h.took)
		if h.err != nil {
			failed = append(failed, fmt.Sprintf("%d (%v)", i+1, h.err))
			continue
		}
		if len(h.ids) > 0 {
			counts, lines, room = append(counts, len(h.ids)), append(lines, h.lines), append(room, h.parts)
		}
		if h.over {
			over = append(over, w.short())
		}
		if len(h.early) > 0 {
			early = append(early, w.short())
		}
		if len(h.kept) > 0 {
			kept = append(kept, w.short())
		}
	}
	// An agent's work is lost when it had ended, agents started after, and none
	// of them was handed it. Where one was handed its name but none of its work,
	// the work before it filling the parts, that is said apart. One that ended
	// before a start that isn't replayed may have been handed on then.
	var lost, cut []string
	for _, w := range r.agents {
		if !starts[0].begun.Equal(r.starts[0].begun) && !w.last().After(r.starts[len(r.starts)-len(starts)-1].begun) {
			continue
		}
		after, given, short := 0, false, false
		for i, next := range starts {
			if next == w || !next.begun.After(w.last()) || w.stood(next.begun) != "ended" || got[i].err != nil {
				continue
			}
			after++
			switch id := "agent-" + w.id; {
			case slices.Contains(got[i].cut, id):
				short = true
			case slices.Contains(got[i].ids, id):
				given = true
			}
		}
		switch {
		case after == 0 || given:
		case short:
			cut = append(cut, w.short())
		default:
			lost = append(lost, w.short())
		}
	}
	slices.Sort(lost)
	slices.Sort(cut)
	t := fmt.Sprintf("  %s: %d starts handed on work: %s agents, %s lines, %s parts; %.1f s a start, %.1f at most\n", s.name, len(counts),
		spreadOf(counts), spreadOf(lines), spreadOf(room), took.Seconds()/float64(max(len(starts), 1)), longest.Seconds())
	t += fmt.Sprintf("     finished agents left out of every later start: %d%s\n", len(lost), named(lost))
	t += fmt.Sprintf("     starts handed more work than fits the parts, its oldest left out: %d%s\n", len(over), named(over))
	t += fmt.Sprintf("     finished agents handed on by name only, all of their work left out so: %d%s\n", len(cut), named(cut))
	t += fmt.Sprintf("     starts handed the unfinished task of an agent still running: %d%s\n", len(early), named(early))
	t += fmt.Sprintf("     starts not handed what an agent still running had finished: %d%s\n", len(kept), named(kept))
	if len(failed) > 0 {
		t += fmt.Sprintf("     starts that failed: %d%s\n", len(failed), named(failed))
	}
	return t, len(lost) == 0 && len(early) == 0 && len(kept) == 0 && len(failed) == 0
}

func named(list []string) string {
	if len(list) == 0 {
		return ""
	}
	return ": " + strings.Join(list, ", ")
}

// spreadOf is a list's median and its ends.
func spreadOf(list []int) string {
	if len(list) == 0 {
		return "0"
	}
	list = slices.Clone(list)
	slices.Sort(list)
	return fmt.Sprintf("%d (%d to %d)", list[len(list)/2], list[0], list[len(list)-1])
}

// stage is where a charge is replayed: a Claude Code folder of its own, a
// project in it, and a process for each session, for Claude Code's list of
// the sessions running.
type stage struct {
	r       *replay
	dir     string
	home    string
	project string
	folder  string // the project's folder of sessions
	idle    map[string]*idler
}

func newStage(r *replay, dir string) (*stage, error) {
	s := &stage{r: r, dir: dir, home: filepath.Join(dir, "home"), project: filepath.Join(dir, "project"), idle: map[string]*idler{}}
	for _, d := range []string{filepath.Join(s.home, "agents"), filepath.Join(s.home, "sessions"), s.project} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	s.project = claude.RealPath(s.project)
	s.folder = filepath.Join(s.home, "projects", claude.ProjectKey(s.project))
	definition := "---\nname: " + r.kind + "\ndescription: replayed\npipefall: true\n---\nReplayed.\n"
	if err := os.WriteFile(filepath.Join(s.home, "agents", "replayed.md"), []byte(definition), 0o644); err != nil {
		return nil, err
	}
	for _, w := range r.agents {
		w.grown = 0
	}
	if err := os.MkdirAll(s.folder, 0o755); err != nil {
		return nil, err
	}
	for session := range r.sessions {
		i, err := startIdler()
		if err != nil {
			return nil, err
		}
		s.idle[session] = i
	}
	return s, nil
}

func (s *stage) close() {
	for _, i := range s.idle {
		i.stop()
	}
}

// grow brings the stage to where it stood when an agent started: every other
// agent's log as far as it had been written, the sessions' notes, and the
// sessions running.
func (s *stage) grow(starting *worker) error {
	at := starting.begun
	live := map[string]bool{}
	for _, w := range s.r.agents {
		if w == starting {
			continue
		}
		end, last, _ := w.upto(at)
		if end == 0 {
			continue
		}
		// Where it is in the project it is in the stage, whatever started it.
		place, err := filepath.Rel(s.r.project, w.path)
		if err != nil {
			return err
		}
		log := filepath.Join(s.folder, place)
		if w.grown == 0 {
			meta, _ := json.Marshal(map[string]string{"agentType": s.r.kind})
			if err := errors.Join(os.MkdirAll(filepath.Dir(log), 0o755), os.WriteFile(claude.MetaFile(log), meta, 0o644)); err != nil {
				return err
			}
		}
		if end > w.grown {
			if err := appendStretch(log, w.path, w.grown, end); err != nil {
				return err
			}
			w.grown = end
		}
		if err := os.Chtimes(log, last, last); err != nil {
			return err
		}
		if w.stood(at) == "running" {
			live[w.session] = true
		}
	}
	for session, notes := range s.r.sessions {
		var b strings.Builder
		for _, n := range notes {
			if !n.at.After(at) {
				b.WriteString(n.line + "\n")
			}
		}
		if err := os.WriteFile(filepath.Join(s.folder, session+".jsonl"), []byte(b.String()), 0o644); err != nil {
			return err
		}
		if err := s.idle[session].list(s.home, session, live[session]); err != nil {
			return err
		}
	}
	return nil
}

// appendStretch appends the bytes of from between two places to a file.
func appendStretch(to, from string, start, end int64) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, io.NewSectionReader(in, start, end-start))
	return errors.Join(err, out.Close())
}

// next is what a build hands the agent starting: `pipefall next` renders it as
// the hook does, into a folder that is read and taken away.
func (s *stage) next(o *options, b *side, starting *worker) handed {
	data := filepath.Join(s.dir, "state-"+b.name)
	defer os.RemoveAll(data)
	cmd := exec.Command(b.bin, "next", s.r.kind, "--project", s.project, "--data", data)
	cmd.Env = append(os.Environ(), "CLAUDE_CONFIG_DIR="+s.home, "PIPEFALL_STATE="+data, "PIPEFALL_NOW="+o.now, "CLAUDE_PROJECT_DIR=")
	began := time.Now()
	out, err := cmd.Output()
	h := handed{took: time.Since(began)}
	if err != nil {
		h.err = err
		return h
	}
	found, _ := filepath.Glob(filepath.Join(data, filepath.Base(s.folder), "*.md"))
	found = slices.DeleteFunc(found, func(p string) bool { return strings.HasSuffix(p, "_all.md") })
	if len(found) == 0 {
		if !bytes.Contains(out, []byte("starts with no handover")) {
			h.err = errors.New("it rendered nothing")
		}
		return h
	}
	doc, err := os.ReadFile(found[0])
	if err != nil {
		h.err = err
		return h
	}
	h.atWork(s.r, starting, doc)
	h.ids, h.lines, h.parts = logs.SessionIDs(string(doc)), strings.Count(string(doc), "\n")+1, len(parts.Cut(string(doc)))
	h.sum = sha256.Sum256([]byte(strings.ReplaceAll(string(doc), outFolder(found[0]), "OUT/")))
	if h.over = bytes.Contains(doc, []byte("\n"+leftOut)); !h.over {
		return h
	}
	for _, w := range s.r.agents {
		_, _, words := w.upto(starting.begun)
		if id := "agent-" + w.id; words != "" && slices.Contains(h.ids, id) && !bytes.Contains(doc, []byte(words)) {
			h.cut = append(h.cut, id)
		}
	}
	return h
}

// atWork notes, of the agents still running at a start, those whose unfinished task the
// document holds, and those that had finished others which it doesn't.
func (h *handed) atWork(r *replay, starting *worker, doc []byte) {
	for id := range r.running(starting) {
		i := slices.IndexFunc(r.agents, func(w *worker) bool { return w.id == id })
		reported, since := r.agents[i].tasks(starting.begun)
		if since != "" && bytes.Contains(doc, []byte(since)) {
			h.early = append(h.early, id)
		}
		if reported != "" && !bytes.Contains(doc, []byte(reported)) {
			h.kept = append(h.kept, id)
		}
	}
}

// leftOut opens the line a transcript has where work was left out to fit it
// within its parts.
const leftOut = "**Left out for length.**"

// idler is a process that does nothing, for a session of the replay to be
// listed as running with.
type idler struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	self  proc.Process
}

// idleRole is set for a process that is to be an idler.
const idleRole = "PIPEFALL_COMPARE_IDLE"

// idle makes this process an idler when it was started as one: it says who it
// is and waits for its input to end.
func idle() {
	if os.Getenv(idleRole) == "" {
		return
	}
	fmt.Println(proc.Self())
	io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

func startIdler() (*idler, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	i := &idler{cmd: exec.Command(exe)}
	i.cmd.Env = append(os.Environ(), idleRole+"=1")
	if i.stdin, err = i.cmd.StdinPipe(); err != nil {
		return nil, err
	}
	stdout, err := i.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := i.cmd.Start(); err != nil {
		return nil, err
	}
	line, _ := bufio.NewReader(stdout).ReadString('\n')
	var ok bool
	if i.self, ok = proc.Parse(strings.TrimSpace(line)); !ok {
		i.stop()
		return nil, fmt.Errorf("the process standing for a session said %q", line)
	}
	return i, nil
}

func (i *idler) stop() {
	i.stdin.Close()
	i.cmd.Wait()
}

// list puts the session in a home's list of those running, or takes it off.
func (i *idler) list(home, session string, running bool) error {
	path := filepath.Join(home, "sessions", strconv.Itoa(i.self.PID)+".json")
	if !running {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	data, _ := json.Marshal(map[string]any{"pid": i.self.PID, "sessionId": session, "kind": claude.Interactive, "procStart": strconv.FormatUint(max(i.self.Start, 1), 10)})
	return os.WriteFile(path, data, 0o644)
}
