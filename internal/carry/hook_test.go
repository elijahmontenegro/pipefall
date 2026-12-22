package carry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/transcript"
)

// TestMain lets the test binary stand in for the transcript tool, and run as
// pipefall's hook, `handover ...` or `restore ...`: a part, or the run that
// renders, which a part starts as pipefall does. Its environment says how:
//
//   - PIPEFALL_TEST_ROLE: hook, as it is; hook-as, a part of the registration
//     whose binary is PIPEFALL_TEST_SELF; hook-unordered, with the wait for the
//     part before taken out (the ordering's mutation check); hook-panic, with a
//     step that panics; hook-crash, whose render ends the process.
//   - PIPEFALL_TEST_DEADLINE, PIPEFALL_TEST_WAIT and PIPEFALL_TEST_TOGETHER
//     shorten the times, for every part, or, as "K=TIME", for part K alone.
//   - PIPEFALL_TEST_FAIL_PART: the part that fails as it reads its piece.
func TestMain(m *testing.M) {
	Transcript = fixture.Transcript
	role := os.Getenv("PIPEFALL_TEST_ROLE")
	if role == "" || len(os.Args) < 2 || os.Args[1] != "handover" && os.Args[1] != "restore" {
		os.Exit(m.Run())
	}
	part := ""
	if i := slices.Index(os.Args, "--part"); i > 0 {
		part = os.Args[i+1]
	}
	for name, limit := range map[string]*time.Duration{"PIPEFALL_TEST_DEADLINE": &parts.Deadline, "PIPEFALL_TEST_WAIT": &parts.Wait,
		"PIPEFALL_TEST_TOGETHER": &Together} {
		value := os.Getenv(name)
		if k, only, ok := strings.Cut(value, "="); ok {
			if value = ""; k == part {
				value = only
			}
		}
		if d, err := time.ParseDuration(value); err == nil {
			*limit = d
		}
	}
	if part != "" && part == os.Getenv("PIPEFALL_TEST_FAIL_PART") {
		readPiece = func(string) (string, error) { return "", errors.New("a part that fails, as asked") }
	}
	switch role {
	case "hook-as":
		own.Self = func() string { return os.Getenv("PIPEFALL_TEST_SELF") }
	case "hook-unordered":
		follow = func(string, string, int) []int { return nil }
	case "hook-panic":
		lineageOf = func(string, string, string, time.Time) charge.Lineage { panic("a step that panics, as asked") }
	case "hook-crash":
		Transcript = func(charge.Lineage, ...string) (transcript.Written, error) {
			os.Exit(3)
			panic("unreachable")
		}
	}
	os.Exit(Main(os.Args[2:], os.Stdin, os.Stdout))
}

// agentStart is the event of an agent starting, as Claude Code gives it: with its
// session's log, not its own.
func agentStart(p *fixture.Project, id, agentType string) []byte {
	event, _ := json.Marshal(map[string]string{"hook_event_name": "SubagentStart", "agent_type": agentType, "agent_id": id,
		"session_id": "session-1", "cwd": p.Real, "transcript_path": filepath.Join(p.Folder, "session-1.jsonl")})
	return event
}

// finished is one part's run: what it wrote, and when it ended.
type finished struct {
	out   string
	ended time.Time
}

// command is this binary run as one of pipefall's hooks, in the project's
// environment with env on top.
func command(t *testing.T, p *fixture.Project, event []byte, env []string, args ...string) *exec.Cmd {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, args...)
	cmd.Env = append(append(p.Environ(), "PIPEFALL_TEST_ROLE=hook"), env...)
	cmd.Stdin = bytes.NewReader(event)
	return cmd
}

// launch runs the parts listed of a hook's count entries at once, as Claude Code
// does, in a random order, and gives their runs once all have ended; each must
// exit 0 and write nothing to stderr.
func launch(t *testing.T, p *fixture.Project, hook string, event []byte, count int, list []int, env ...string) map[int]finished {
	t.Helper()
	list = slices.Clone(list)
	rand.Shuffle(len(list), func(i, j int) { list[i], list[j] = list[j], list[i] })
	return inTurn(t, p, hook, event, count, list, env...)
}

// inTurn is launch with the parts started in the order given.
func inTurn(t *testing.T, p *fixture.Project, hook string, event []byte, count int, list []int, env ...string) map[int]finished {
	t.Helper()
	var mu sync.Mutex
	var wg sync.WaitGroup
	done := map[int]finished{}
	for _, part := range list {
		cmd := command(t, p, event, env, hook, "--part", strconv.Itoa(part), "--parts", strconv.Itoa(count))
		var out, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := cmd.Wait()
			ended := time.Now()
			mu.Lock()
			done[part] = finished{out.String(), ended}
			mu.Unlock()
			if err != nil || stderr.Len() > 0 {
				t.Errorf("part %d: %v %s", part, err, stderr.String())
			}
		}()
	}
	wg.Wait()
	return done
}

// said is each part's additionalContext, for the parts that gave one, for the
// hook event named.
func said(t *testing.T, done map[int]finished, event string) map[int]string {
	t.Helper()
	texts := map[int]string{}
	for part, f := range done {
		if f.out == "" {
			continue
		}
		for i := 0; i < len(f.out); i++ {
			if f.out[i] > 0x7e || f.out[i] < 0x20 {
				t.Fatalf("part %d wrote a byte outside printable ASCII at %d", part, i)
			}
		}
		var out map[string]map[string]string
		if err := json.Unmarshal([]byte(f.out), &out); err != nil || len(out) != 1 {
			t.Fatalf("part %d wrote %q: %v", part, f.out, err)
		}
		specific := out["hookSpecificOutput"]
		if specific["hookEventName"] != event || len(specific) != 2 {
			t.Fatalf("part %d: %v", part, specific)
		}
		texts[part] = specific["additionalContext"]
	}
	return texts
}

func keys(m map[int]string) []int {
	var list []int
	for k := range m {
		list = append(list, k)
	}
	slices.Sort(list)
	return list
}

func upTo(n int) []int {
	list := make([]int, n)
	for i := range list {
		list[i] = i + 1
	}
	return list
}

// without is list with some numbers taken out.
func without(list []int, out ...int) []int {
	return slices.DeleteFunc(slices.Clone(list), func(v int) bool { return slices.Contains(out, v) })
}

// of picks the order notes of a conversation's events, by their key.
func of(name string) func(key string) bool {
	return func(key string) bool { return strings.HasPrefix(key, name+"-") }
}

// inOrder reports whether the parts listed went in one after another, as their own
// order notes show (fixture.FollowedInOrder), and logs why not.
func inOrder(t *testing.T, p *fixture.Project, name string, list []int) bool {
	t.Helper()
	err := p.FollowedInOrder(of(name), list)
	if err != nil {
		t.Log(err)
	}
	return err == nil
}

// waited reports whether a part waited its turn, by its own order notes.
func waited(p *fixture.Project, name string, part int) bool {
	return p.Noted(of(name), part, "followed") || p.Noted(of(name), part, "missing")
}

// observe reports, without failing, where this test, an outside process as Claude
// Code is, learned of the parts listed ending out of order, and how late
// (fixture.Observe): the parts' own notes are what show the order.
func observe(t *testing.T, p *fixture.Project, name string, done map[int]finished, list []int) {
	t.Helper()
	ended := map[int]time.Time{}
	for part, f := range done {
		ended[part] = f.ended
	}
	p.Observe(of(name), ended, list)
}

// exactly checks the parts that went in, listed: each is the document's piece of
// the same number, with nothing added, and, when none is missing, joined as Claude
// Code joins them they are the document byte for byte. It gives the pieces.
func exactly(t *testing.T, document string, texts map[int]string, list []int) []string {
	t.Helper()
	pieces := parts.Cut(document)
	var in []string
	for _, part := range list {
		if part > len(pieces) || texts[part] != pieces[part-1] {
			t.Errorf("part %d is not the document's piece %d, with nothing added", part, part)
		}
		if strings.Contains(texts[part], "[The transcript of the agent") || strings.Contains(texts[part], "before this one, is missing") {
			t.Errorf("part %d holds a label or a note", part)
		}
		in = append(in, texts[part])
	}
	if len(list) == len(pieces) && parts.Join(in) != document {
		t.Error("joined as Claude Code joins them, the parts are not the document byte for byte")
	}
	return pieces
}

// leftBehind is the files in the project's place that match.
func leftBehind(t *testing.T, p *fixture.Project, patterns ...string) []string {
	t.Helper()
	var found []string
	for _, pattern := range patterns {
		matches, err := filepath.Glob(filepath.Join(p.Place(), pattern))
		if err != nil {
			t.Fatal(err)
		}
		found = append(found, matches...)
	}
	return found
}

// errorsLogged is what the runs wrote to pipefall's errors.log files.
func errorsLogged(p *fixture.Project) string {
	found, _ := filepath.Glob(filepath.Join(p.Data, "*", "errors.log"))
	var all []byte
	for _, f := range append(found, filepath.Join(p.Data, "errors.log")) {
		data, _ := os.ReadFile(f)
		all = append(all, data...)
	}
	return string(all)
}

// missingLogged reports whether errors.log says, for the conversation, that part is
// missing before the part after it.
func missingLogged(p *fixture.Project, name string, part int) bool {
	return strings.Contains(errorsLogged(p), fmt.Sprintf("%s part %d, ", name, part+1)) &&
		strings.Contains(errorsLogged(p), fmt.Sprintf("parts before this one are missing: [%d]", part))
}

// placed is a run in the project's place, as one that acts on the conversation's
// events: for reading what they left.
func placed(p *fixture.Project, name string) *run {
	return &run{place: p.Place(), Conversation: Conversation{Name: name}, started: time.Now()}
}

// recordOf is the conversation's newest event, as recorded.
func recordOf(t *testing.T, p *fixture.Project, name string) Event {
	t.Helper()
	var ev Event
	if err := readJSON(placed(p, name).recorded(), &ev); err != nil {
		t.Fatal(err)
	}
	return ev
}

// renderedOf is how the render of the conversation's newest event ended.
func renderedOf(t *testing.T, p *fixture.Project, name string) (done Rendered) {
	t.Helper()
	if err := readJSON(placed(p, name).rendered(recordOf(t, p, name)), &done); err != nil {
		t.Fatalf("%v; errors.log:\n%s", err, errorsLogged(p))
	}
	return done
}

// verdictOf is the verdict of the conversation's newest event.
func verdictOf(t *testing.T, p *fixture.Project, name string) Verdict {
	t.Helper()
	v, ok := placed(p, name).verdictOf(recordOf(t, p, name))
	if !ok {
		t.Fatalf("the event has no verdict; errors.log:\n%s", errorsLogged(p))
	}
	return v
}

// await waits until ready says so.
func await(t *testing.T, what string, ready func() bool) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Minute); !ready(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not after two minutes", what)
		}
	}
}

// aside runs f beside the test, and gives what waits for its result.
func aside[T any](f func() T) (result func() T) {
	var v T
	over := make(chan struct{})
	go func() {
		defer close(over)
		v = f()
	}()
	return func() T {
		<-over
		return v
	}
}

// begun runs what begins an event of the conversation, and gives the event once
// the run that renders it has taken it over: a part started after that finds it at
// its first look, however slow the machine.
func begun(t *testing.T, p *fixture.Project, name string, begin func()) (ev Event) {
	t.Helper()
	path, before := placed(p, name).recorded(), ""
	if fileExists(path) {
		before = recordOf(t, p, name).ID
	}
	begin()
	await(t, "the render of an event of "+name+" begins", func() bool {
		ev = Event{}
		return readJSON(path, &ev) == nil && ev.ID != before && ev.Lineage != nil
	})
	return ev
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
