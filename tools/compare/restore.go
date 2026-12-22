package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/parts"
)

func restoreMode(args []string) error {
	var o options
	files, flags, err := o.parse(flag.NewFlagSet("restore", flag.ExitOnError), args)
	if err != nil {
		return err
	}
	defer o.done()
	if len(flags) > 0 {
		return fmt.Errorf("the restore renders as the hook does, with no flags, not %q", flags)
	}
	a, b, err := builds(&o)
	if err != nil {
		return err
	}
	fmt.Printf("compare: %d logs restored; A is %s, B is %s\n", len(files), a.what, b.what)
	failed := 0
	var mu sync.Mutex
	each(len(files), o.jobs, func(i int) {
		report, same := restoreOne(&o, a, b, files[i], filepath.Join(o.scratch, strconv.Itoa(i)))
		mu.Lock()
		defer mu.Unlock()
		if !same {
			failed++
		}
		fmt.Printf("%s: %s\n", label(&o, i, len(files), files[i]), report)
	})
	fmt.Printf("compare: %d of %d restores differ; A's prepare took %s, B's %s\n", failed, len(files),
		a.time.Round(time.Millisecond), b.time.Round(time.Millisecond))
	if failed > 0 {
		return fmt.Errorf("%d restores differ", failed)
	}
	return nil
}

// prepared is what a build's PreCompact hook made of a log: the transcript it
// would put back, and its whole record.
type prepared struct {
	document, whole string
	took            time.Duration
}

// hook runs one of a build's hooks, `restore ARGS...`, as Claude Code does, with
// its event on stdin and its state in data. It runs for no project, so that no
// project's settings turn pipefall off.
func (s *side) hook(o *options, data string, event map[string]string, args ...string) *exec.Cmd {
	input, _ := json.Marshal(event)
	cmd := exec.Command(s.bin, append([]string{"restore"}, args...)...)
	cmd.Env = append(os.Environ(), "PIPEFALL_STATE="+data, "PIPEFALL_NOW="+o.now, "CLAUDE_PROJECT_DIR="+data)
	cmd.Stdin = bytes.NewReader(input)
	return cmd
}

// prepare runs a build's PreCompact hook on log, with its state in data, an empty
// folder: what it makes is all there is there, wherever the build keeps it.
func (s *side) prepare(o *options, data, log, session string) (prepared, error) {
	var p prepared
	if err := os.MkdirAll(data, 0o755); err != nil {
		return p, err
	}
	began := time.Now()
	out, err := s.hook(o, data, map[string]string{"hook_event_name": "PreCompact", "session_id": session,
		"transcript_path": log, "trigger": "manual"}, "prepare").Output()
	p.took = time.Since(began)
	s.took(p.took)
	if err != nil || len(out) > 0 {
		return p, fmt.Errorf("prepare: %v, printed %d bytes", err, len(out))
	}
	filepath.WalkDir(data, func(path string, d os.DirEntry, err error) error {
		switch {
		case err != nil || d.IsDir() || !strings.HasSuffix(path, ".md"):
		case strings.HasSuffix(path, "_transcript_all.md"):
			p.whole = path
		default:
			p.document = path
		}
		return nil
	})
	if p.document == "" || p.whole == "" {
		logs, _ := filepath.Glob(filepath.Join(data, "*", "errors.log"))
		return p, fmt.Errorf("it rendered nothing (%d errors.log; -keep keeps them): a session of `claude -p` has no restore", len(logs))
	}
	return p, nil
}

// restoreOne prepares a restore of log with each build, compares what they
// rendered, and checks what B's parts insert. A log that grew between the two is
// taken again.
func restoreOne(o *options, a, b *side, log, dir string) (string, bool) {
	if !o.keep {
		defer os.RemoveAll(dir)
	}
	session := strings.TrimSuffix(filepath.Base(log), ".jsonl")
	var pa, pb prepared
	var dataB string
	for try := 1; ; try++ {
		before, err := os.Stat(log)
		if err != nil {
			return "could not read: " + err.Error(), false
		}
		dataA := filepath.Join(dir, strconv.Itoa(try), "a")
		dataB = filepath.Join(dir, strconv.Itoa(try), "b")
		if pa, err = a.prepare(o, dataA, log, session); err != nil {
			return "A: " + err.Error(), false
		}
		if pb, err = b.prepare(o, dataB, log, session); err != nil {
			return "B: " + err.Error(), false
		}
		if after, err := os.Stat(log); err == nil && after.Size() == before.Size() {
			break
		}
		if try > o.retries {
			return "the log grew each time it was taken", false
		}
	}
	var report []string
	same := true
	for _, f := range []struct{ role, a, b string }{
		{"document", pa.document, pb.document},
		{"whole record", pa.whole, pb.whole},
	} {
		r, ok := compareFiles(o, f.a, f.b)
		same = same && ok
		report = append(report, f.role+": "+r)
	}
	if filepath.Base(pa.whole) != filepath.Base(pb.whole) {
		report = append(report, "the whole records are named differently")
		same = false
	}
	r, ok := checkParts(o, b, dataB, log, session, pb.document)
	same = same && ok
	report = append(report, "B's parts: "+r)
	report = append(report, fmt.Sprintf("prepare A %.1fs, B %.1fs", pa.took.Seconds(), pb.took.Seconds()))
	return strings.Join(report, "; "), same
}

// checkParts starts a build's parts at once, as Claude Code starts a hook's
// entries, after a compaction of the session in log, and checks that what
// they insert, joined as Claude Code joins them, is the document exactly.
func checkParts(o *options, s *side, data, log, session, document string) (string, bool) {
	doc, err := os.ReadFile(document)
	if err != nil {
		return err.Error(), false
	}
	event := map[string]string{"hook_event_name": "SessionStart", "session_id": session, "transcript_path": log, "source": "compact"}
	began := time.Now()
	texts, inOrder, err := s.parts(o, data, event)
	took := time.Since(began)
	if err != nil {
		return err.Error(), false
	}
	pieces := parts.Cut(string(doc))
	var got []string
	for entry := 1; entry <= len(texts); entry++ {
		part, ok := texts[entry]
		if !ok {
			return fmt.Sprintf("parts %v went in, not 1 to %d", keysOf(texts), len(texts)), false
		}
		got = append(got, part)
	}
	joined := parts.Join(got)
	equal := joined == string(doc)
	return fmt.Sprintf("%d went in of %d parts, joined the document exactly %v, in order %v, in %.1fs",
		len(texts), len(pieces), equal, inOrder, took.Seconds()), equal && inOrder && len(texts) > 0
}

// parts starts every part at once and gives what each inserted, and
// whether they ended in order.
func (s *side) parts(o *options, data string, event map[string]string) (map[int]string, bool, error) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	texts := map[int]string{}
	ended := map[int]time.Time{}
	var failure error
	for part := 1; part <= o.parts; part++ {
		cmd := s.hook(o, data, event, "--part", strconv.Itoa(part), "--parts", strconv.Itoa(o.parts))
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Start(); err != nil {
			wg.Wait()
			return nil, false, err
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := cmd.Wait()
			mu.Lock()
			defer mu.Unlock()
			ended[part] = time.Now()
			if err != nil {
				failure = fmt.Errorf("part %d: %v", part, err)
			}
			if out.Len() == 0 {
				return
			}
			var said map[string]map[string]string
			if err := json.Unmarshal(out.Bytes(), &said); err != nil {
				failure = fmt.Errorf("part %d printed what is not JSON", part)
				return
			}
			texts[part] = said["hookSpecificOutput"]["additionalContext"]
		}()
	}
	wg.Wait()
	inOrder := true
	for part := 2; part <= len(texts); part++ {
		inOrder = inOrder && ended[part].After(ended[part-1])
	}
	return texts, inOrder, failure
}

func keysOf(m map[int]string) []int {
	var keys []int
	for k := range m {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	return keys
}
