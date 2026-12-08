package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/restore"
	"github.com/elijahmontenegro/pipefall/internal/text"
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

// prepared is what a build's `restore prepare` made of a log.
type prepared struct {
	rendered restore.Rendered
	took     time.Duration
}

// prepare runs a build's `restore prepare` on log at size, with its state
// in data.
func (s *side) prepare(o *options, data, log, session string, size int64) (prepared, error) {
	var p prepared
	id := "20260101T000000Z-" + fmt.Sprintf("%08x", time.Now().UnixNano()&0xffffffff)
	began := time.Now()
	cmd := exec.Command(s.bin, "restore", "prepare", "--session", session, "--log", log, "--size", strconv.FormatInt(size, 10),
		"--trigger", "manual", "--id", id)
	cmd.Env = stateEnv(o, data)
	out, err := cmd.Output()
	p.took = time.Since(began)
	s.took(p.took)
	if err != nil || len(out) > 0 {
		return p, fmt.Errorf("prepare: %v, printed %d bytes", err, len(out))
	}
	folder := filepath.Join(data, filepath.Base(filepath.Dir(log)), "restore")
	if err := readJSON(filepath.Join(folder, session+"-"+id+".rendered.json"), &p.rendered); err != nil {
		found, _ := filepath.Glob(filepath.Join(data, "*", "errors.log"))
		return p, fmt.Errorf("not rendered (%d errors.log; -keep keeps them)", len(found))
	}
	return p, nil
}

// stateEnv is the environment a build runs in: its state in data, never the
// real one, and one clock for both builds.
func stateEnv(o *options, data string) []string {
	return append(os.Environ(), "PIPEFALL_STATE="+data, "PIPEFALL_NOW="+o.now)
}

// restoreOne prepares a restore of log with each build, at one size so that
// a live log is read the same by both, compares what they rendered, and
// checks what B's parts insert.
func restoreOne(o *options, a, b *side, log, dir string) (string, bool) {
	if !o.keep {
		defer os.RemoveAll(dir)
	}
	info, err := os.Stat(log)
	if err != nil {
		return "could not read: " + err.Error(), false
	}
	size := info.Size()
	session := strings.TrimSuffix(filepath.Base(log), ".jsonl")
	dataA, dataB := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	pa, err := a.prepare(o, dataA, log, session, size)
	if err != nil {
		return "A: " + err.Error(), false
	}
	pb, err := b.prepare(o, dataB, log, session, size)
	if err != nil {
		return "B: " + err.Error(), false
	}
	var report []string
	same := true
	for _, f := range []struct{ role, a, b string }{
		{"document", pa.rendered.Document, pb.rendered.Document},
		{"whole record", pa.rendered.Whole, pb.rendered.Whole},
	} {
		if filepath.Base(f.a) != filepath.Base(f.b) {
			report = append(report, f.role+": named differently")
			same = false
		}
		r, ok := compareFiles(o, f.a, f.b)
		same = same && ok
		report = append(report, f.role+": "+r)
	}
	r, ok := checkParts(o, b, dataB, log, session, pb.rendered.Document)
	same = same && ok
	report = append(report, "B's parts: "+r)
	report = append(report, fmt.Sprintf("prepare A %.1fs, B %.1fs (render %.1fs); held %d tokens; %d earlier restores",
		pa.took.Seconds(), pb.took.Seconds(), pb.rendered.Seconds, pb.rendered.Tokens, pb.rendered.Restores))
	return strings.Join(report, "; "), same
}

// checkParts starts a build's parts at once, as Claude Code starts a hook's
// entries, after a compaction of the session in log, and checks that what
// they insert is the document's pieces, in order, ending at the resume line.
func checkParts(o *options, s *side, data, log, session, document string) (string, bool) {
	doc, err := os.ReadFile(document)
	if err != nil {
		return err.Error(), false
	}
	event, _ := json.Marshal(map[string]string{"hook_event_name": "SessionStart", "session_id": session,
		"transcript_path": log, "source": "compact"})
	began := time.Now()
	texts, inOrder, err := s.parts(o, data, event)
	took := time.Since(began)
	if err != nil {
		return err.Error(), false
	}
	pieces := parts.Cut(text.Newlines(string(doc)))
	var joined, chosen strings.Builder
	label := regexp.MustCompile(`: part (\d+) of (\d+)\]`)
	for entry := 1; entry <= len(texts); entry++ {
		part, ok := texts[entry]
		if !ok {
			return fmt.Sprintf("parts %v went in, not 1 to %d", keysOf(texts), len(texts)), false
		}
		head, body, _ := strings.Cut(part, "\n")
		m := label.FindStringSubmatch(head)
		if m == nil {
			return fmt.Sprintf("part %d has no label", entry), false
		}
		n, _ := strconv.Atoi(m[1])
		joined.WriteString(body)
		if n >= 1 && n <= len(pieces) {
			chosen.WriteString(pieces[n-1])
		}
	}
	equal := joined.String() == chosen.String()
	resumes := strings.HasSuffix(strings.TrimRightFunc(joined.String(), text.IsSpace), parts.ResumeLine)
	return fmt.Sprintf("%d went in of %d pieces, its pieces %v, in order %v, ending at the resume line %v, in %.1fs",
		len(texts), len(pieces), equal, inOrder, resumes, took.Seconds()), equal && inOrder && resumes && len(texts) > 0
}

// parts starts every part at once and gives what each inserted, and
// whether they ended in order.
func (s *side) parts(o *options, data string, event []byte) (map[int]string, bool, error) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	texts := map[int]string{}
	ended := map[int]time.Time{}
	var failure error
	for part := 1; part <= o.parts; part++ {
		cmd := exec.Command(s.bin, "restore", "--part", strconv.Itoa(part), "--parts", strconv.Itoa(o.parts))
		cmd.Env, cmd.Stdin = stateEnv(o, data), bytes.NewReader(event)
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

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}
