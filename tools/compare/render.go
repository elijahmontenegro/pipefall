package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// side is one build.
type side struct {
	name string // A or B
	bin  string
	what string // what the binary was made from
	mu   sync.Mutex
	time time.Duration
}

func (s *side) took(d time.Duration) {
	s.mu.Lock()
	s.time += d
	s.mu.Unlock()
}

// transcript runs the build's renderer on log with flags, into out, a
// folder, keeping what it wrote to stderr there, and gives its exit status.
func (s *side) transcript(o *options, log string, flags []string, out string) (int, error) {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return 0, err
	}
	args := append([]string{"transcript", log}, flags...)
	args = append(args, "-o", out+string(filepath.Separator))
	cmd := exec.Command(s.bin, args...)
	cmd.Dir = out
	cmd.Env = append(os.Environ(), "PIPEFALL_NOW="+o.now)
	var notes bytes.Buffer
	cmd.Stderr = &notes
	err := cmd.Run()
	if kerr := os.WriteFile(filepath.Join(out, notesFile), notes.Bytes(), 0o644); err == nil {
		err = kerr
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	return 0, err
}

func renderMode(args []string) error {
	var o options
	files, flags, err := o.parse(flag.NewFlagSet("render", flag.ExitOnError), args)
	if err != nil {
		return err
	}
	defer o.done()
	a, b, err := builds(&o)
	if err != nil {
		return err
	}
	fmt.Printf("compare: %d logs, flags %q; A is %s, B is %s\n", len(files), flags, a.what, b.what)
	var total int64
	for _, f := range files {
		total += stampOf(f).size
	}
	start := time.Now()
	failed := 0
	var mu sync.Mutex
	each(len(files), o.jobs, func(i int) {
		report, same := renderOne(&o, a, b, files[i], flags, filepath.Join(o.scratch, strconv.Itoa(i)))
		mu.Lock()
		defer mu.Unlock()
		if !same {
			failed++
		}
		fmt.Printf("%s: %s\n", label(&o, i, len(files), files[i]), report)
	})
	wall := time.Since(start)
	mb := float64(total) / 1e6
	fmt.Printf("compare: %d of %d logs differ; %.1f MB in %s\n", failed, len(files), mb, wall.Round(time.Millisecond))
	fmt.Printf("compare: A took %s (%.3f s/MB), B took %s (%.3f s/MB)\n",
		a.time.Round(time.Millisecond), a.time.Seconds()/mb, b.time.Round(time.Millisecond), b.time.Seconds()/mb)
	if failed > 0 {
		return fmt.Errorf("%d logs differ", failed)
	}
	return nil
}

// each calls f for 0 to n-1, jobs at a time.
func each(n, jobs int, f func(i int)) {
	work := make(chan int)
	var wg sync.WaitGroup
	for range min(jobs, max(n, 1)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range work {
				f(i)
			}
		}()
	}
	for i := range n {
		work <- i
	}
	close(work)
	wg.Wait()
}

// renderOne runs both builds on one log, in dir, again while the log moves
// under them, and compares what they wrote.
func renderOne(o *options, a, b *side, log string, flags []string, dir string) (string, bool) {
	dirA := filepath.Join(dir, "a")
	dirB := filepath.Join(dir, "b")
	defer os.RemoveAll(dir)
	note := ""
	for try := 0; ; try++ {
		os.RemoveAll(dirA)
		os.RemoveAll(dirB)
		before := stampOf(log)
		t0 := time.Now()
		codeA, errA := a.transcript(o, log, flags, dirA)
		t1 := time.Now()
		codeB, errB := b.transcript(o, log, flags, dirB)
		t2 := time.Now()
		after := stampOf(log)
		if before != after && try < o.retries {
			note = fmt.Sprintf(" (changed while running; run %d times)", try+2)
			continue
		}
		a.took(t1.Sub(t0))
		b.took(t2.Sub(t1))
		if before != after {
			note = fmt.Sprintf(" (changed during every one of %d runs)", try+1)
		}
		timing := fmt.Sprintf(" [%.1f s, %.1f s]", t1.Sub(t0).Seconds(), t2.Sub(t1).Seconds())
		switch {
		case errA != nil || errB != nil:
			return fmt.Sprintf("could not run: %v %v", errA, errB) + note, false
		case codeA != codeB:
			return fmt.Sprintf("A exits %d, B exits %d", codeA, codeB) + note + timing, false
		case codeA != 0:
			return fmt.Sprintf("both exit %d", codeA) + note + timing, true
		}
		report, same := compareDirs(o, dirA, dirB)
		return report + note + timing, same
	}
}

// compareDirs compares what two runs wrote: the document and the whole
// record beside it, their names, and the notes each build wrote to stderr.
func compareDirs(o *options, dirA, dirB string) (string, bool) {
	docsA, docsB := documents(dirA), documents(dirB)
	if len(docsA) == 0 {
		return "A wrote nothing", false
	}
	var parts []string
	same := true
	for _, role := range []string{"document", "whole record"} {
		pa, pb := docsA[role], docsB[role]
		switch {
		case pa == "" && pb == "":
			continue
		case pa == "" || pb == "":
			parts = append(parts, role+": written by one build only")
			same = false
			continue
		}
		if filepath.Base(pa) != filepath.Base(pb) {
			parts = append(parts, role+": named differently")
			same = false
		}
		r, ok := compareFiles(o, pa, pb)
		same = same && ok
		parts = append(parts, role+": "+r)
	}
	r, ok := compareNotes(dirA, dirB, docsA, docsB)
	same = same && ok
	parts = append(parts, "notes: "+r)
	return strings.Join(parts, "; "), same
}

// notesFile is where a run's folder keeps what the build wrote to stderr.
const notesFile = "stderr.txt"

// compareNotes compares the notes two runs wrote to stderr, line by line.
// The folder each wrote into is written OUT/ in them, and the sizes they
// give are counted as if each file did the same.
func compareNotes(dirA, dirB string, docsA, docsB map[string]string) (string, bool) {
	na, ea := notesOf(dirA, docsA)
	nb, eb := notesOf(dirB, docsB)
	switch {
	case ea != nil:
		return "A: " + ea.Error(), false
	case eb != nil:
		return "B: " + eb.Error(), false
	}
	for k := range max(len(na), len(nb)) {
		switch {
		case k >= len(na):
			return fmt.Sprintf("%d against %d lines; line %d on B only (%s)", len(na), len(nb), k+1, noteKind(nb[k])), false
		case k >= len(nb):
			return fmt.Sprintf("%d against %d lines; line %d on A only (%s)", len(na), len(nb), k+1, noteKind(na[k])), false
		case na[k] != nb[k]:
			return fmt.Sprintf("line %d of %d differs (%s; %s)", k+1, len(na), noteKind(na[k]), noteKind(nb[k])), false
		}
	}
	return fmt.Sprintf("same, %d lines", len(na)), true
}

// notesOf are a run's notes, without its folder, each size of a file
// counted as if the file named its folder OUT/, as whole compares it.
func notesOf(dir string, docs map[string]string) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(dir, notesFile))
	if err != nil {
		return nil, err
	}
	notes := strings.ReplaceAll(string(data), "\r\n", "\n")
	notes = strings.ReplaceAll(notes, dir+string(filepath.Separator), "OUT/")
	lines := strings.Split(strings.TrimSuffix(notes, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	for k, l := range lines {
		role := ""
		switch {
		case strings.HasPrefix(l, "transcript: wrote the whole record to OUT/"):
			role = "whole record"
		case strings.HasPrefix(l, "transcript: wrote OUT/"):
			role = "document"
		default:
			continue
		}
		// The size is the first "(N chars)": the file's own name is a
		// slug, and the log's name after it may hold anything.
		cut := strings.Index(l, " chars)")
		open := strings.LastIndex(l[:max(cut, 0)], " (")
		if cut < 0 || open < 0 || docs[role] == "" {
			continue
		}
		end := cut - open
		n, err := strconv.Atoi(strings.ReplaceAll(l[open+2:open+end], ",", ""))
		if err != nil {
			continue
		}
		over, err := folderRunes(docs[role])
		if err != nil {
			return nil, err
		}
		lines[k] = l[:open+2] + strconv.Itoa(n-over) + l[open+end:]
	}
	return lines, nil
}

// folderRunes is how many more characters a file holds for naming its own
// folder than it would writing OUT/ there.
func folderRunes(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	folder := outFolder(path)
	return strings.Count(string(data), folder) * (utf8.RuneCountInString(folder) - len("OUT/")), nil
}

// noteKind is what a note says, by its first plain words: words of lower
// case letters only, so never an id, a number or a path of a log's.
func noteKind(l string) string {
	var kept []string
	for _, w := range strings.Fields(strings.TrimPrefix(l, "transcript: ")) {
		if len(kept) == 4 {
			break
		}
		if strings.IndexFunc(w, func(r rune) bool { return r < 'a' || r > 'z' }) < 0 {
			kept = append(kept, w)
		}
	}
	return strings.Join(kept, " ")
}

// documents finds a run's document and whole record by their names.
func documents(dir string) map[string]string {
	entries, _ := os.ReadDir(dir)
	out := map[string]string{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		role := "document"
		if strings.HasSuffix(e.Name(), "_all.md") {
			role = "whole record"
		}
		out[role] = filepath.Join(dir, e.Name())
	}
	return out
}

// whole is a document as lines, the whole of it, preamble and headers
// included, with the folder it was written into, which the pointer to the
// whole record names, written OUT/.
func whole(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	doc := strings.ReplaceAll(string(data), outFolder(path), "OUT/")
	lines := strings.Split(doc, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines, nil
}

// outFolder is the folder a run's file is in, as the file names it.
func outFolder(path string) string { return filepath.Dir(path) + string(filepath.Separator) }

// compareFiles compares two documents exactly, the whole of each.
func compareFiles(o *options, pathA, pathB string) (string, bool) {
	linesA, errA := whole(pathA)
	linesB, errB := whole(pathB)
	switch {
	case errA != nil:
		return "A: " + errA.Error(), false
	case errB != nil:
		return "B: " + errB.Error(), false
	}
	blocksA, blocksB := parse(linesA, 1), parse(linesB, 1)
	findings := compareBlocks(blocksA, blocksB, o.show)
	var diffs []string
	for _, f := range findings {
		s := f.what
		if f.count > 1 {
			s += fmt.Sprintf(" x%d", f.count)
		}
		switch {
		case f.lineA > 0 && f.lineB > 0:
			s += fmt.Sprintf(" (first at lines %d and %d)", f.lineA, f.lineB)
		case f.lineA > 0 && f.near > 0:
			s += fmt.Sprintf(" (first at line %d of A, before line %d of B)", f.lineA, f.near)
		case f.lineA > 0:
			s += fmt.Sprintf(" (first at line %d of A)", f.lineA)
		case f.lineB > 0 && f.near > 0:
			s += fmt.Sprintf(" (first at line %d of B, before line %d of A)", f.lineB, f.near)
		case f.lineB > 0:
			s += fmt.Sprintf(" (first at line %d of B)", f.lineB)
		}
		if f.why != "" {
			s += " [" + f.why + "]"
		}
		for _, sh := range f.shown {
			s += "\n" + sh
		}
		diffs = append(diffs, s)
	}
	if len(diffs) == 0 {
		return fmt.Sprintf("same, %d blocks in %d lines", len(blocksA), len(linesA)), true
	}
	return fmt.Sprintf("%d blocks against %d: %s", len(blocksA), len(blocksB), strings.Join(diffs, ", ")), false
}
