// Command compare compares two builds of pipefall on this machine's session
// logs: the documents their renderers make of each log, what their restores
// put back after a compaction, and what their handovers would have handed each
// agent that started. It is how a change to what a transcript holds is checked
// against the last build, on a maintainer's own sessions, whose content it
// never prints: differences are reported by kind and position only.
//
//	go run ./tools/compare render -a OLD [-b NEW] [options] [LOG...] [-- FLAGS...]
//	go run ./tools/compare restore -a OLD [-b NEW] [options] [LOG...]
//	go run ./tools/compare handover -a OLD [-b NEW] [options] [PROJECT...]
//
// OLD and NEW each name a pipefall binary, or a revision of this repository
// (a commit, a tag, a branch), which is exported and built into the scratch
// folder. With no -b, NEW is built from the working tree. Run it from inside
// the module.
//
// render runs each build's `pipefall transcript LOG FLAGS -o DIR/` on each
// log, with one clock for both, and again while a live log moves under
// them. Each document is read whole, with the folder it was written into
// named OUT/, as a list of blocks (headers, summaries, prompts, what the
// assistant said, calls and results, events, gaps), and the two lists are
// aligned and compared exactly. What does not align is reported by kind: a
// block missing or extra, one moved, an elision made on one side only, words
// or spacing that differ, a difference in structure; each with the line it
// is first at and, where two blocks differ, the place in the block and the
// code points there. The whole record beside the document is compared the
// same way, and so are the files' names and the notes each build wrote to
// stderr.
//
// restore runs each build's PreCompact hook on a log, as Claude Code does when a
// session compacts, and compares the documents and the whole records they made
// the same way, wherever each keeps them. Then it starts NEW's parts as Claude
// Code starts a hook's entries, all at once, and checks that what they insert is
// NEW's document's pieces, in order.
//
// handover replays every past start of every charge in the projects named by
// their folders, or in all of them: the charge's logs as they stood when each
// agent started, handed on by each build. For each it says how many agents and
// lines the starts were handed, which finished agents were left out of every
// later start, and which starts were handed the unfinished task of an agent still
// running, or not what it had finished, by the first eight characters of the agents'
// ids; and at how many starts the two handed on the same document.
//
// With no LOG named, -pick, -agents and -exports choose logs of every size
// from this machine's sessions and claude.ai exports, and -all takes every
// one. Everything is written into the scratch folder, which is deleted
// after unless -keep.
package main

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/parts"
)

func main() {
	idle()
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: compare render|restore|handover -a OLD [-b NEW] [options] [LOG...|PROJECT...] [-- FLAGS...]")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "render":
		err = renderMode(os.Args[2:])
	case "restore":
		err = restoreMode(os.Args[2:])
	case "handover":
		err = handoverMode(os.Args[2:])
	default:
		err = fmt.Errorf("unknown mode %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "compare:", err)
		os.Exit(1)
	}
}

// options are what both modes share.
type options struct {
	old, new    string
	scratch     string
	keep        bool
	now         string
	jobs        int
	pick        int
	agents      int
	exports     int
	maxMB       float64
	all         bool
	batch       string
	retries     int
	show        bool
	paths       bool
	uncompacted bool
	list        string
	parts       int
}

func (o *options) register(fs *flag.FlagSet) {
	fs.StringVar(&o.old, "a", "", "the build to compare against: a pipefall binary, or a revision of this repository")
	fs.StringVar(&o.new, "b", "", "the build to check: a pipefall binary, or a revision (default: the working tree)")
	fs.StringVar(&o.scratch, "scratch", "", "the folder builds and outputs go in (default: a new one in the system's temporary folder)")
	fs.BoolVar(&o.keep, "keep", false, "leave the scratch folder in place")
	fs.StringVar(&o.now, "now", "2026-01-01T12:00:00+00:00", "the present, for both builds")
	fs.IntVar(&o.jobs, "j", 1, "how many logs to compare at once")
	fs.IntVar(&o.pick, "pick", 0, "with no log named: this many main session logs, of every size")
	fs.IntVar(&o.agents, "agents", 0, "with no log named: this many agent logs, of every size")
	fs.IntVar(&o.exports, "exports", 0, "with no log named: this many claude.ai exports, of every size")
	fs.Float64Var(&o.maxMB, "max-mb", 0, "leave out logs larger than this many megabytes when picking (0: no limit)")
	fs.BoolVar(&o.all, "all", false, "with no log named: every main log, agent log and export")
	fs.StringVar(&o.batch, "batch", "", "K/N: only the K-th of N batches of the logs, by a hash of their paths")
	fs.IntVar(&o.retries, "retries", 3, "how often to run a log again that changed while it ran")
	fs.BoolVar(&o.show, "show", false, "print the blocks that differ; refused for this machine's logs and exports")
	fs.BoolVar(&o.paths, "paths", false, "print each log's path")
	fs.BoolVar(&o.uncompacted, "uncompacted", false, "only logs that never compacted")
	fs.StringVar(&o.list, "list", "", "a file naming logs, a path a line")
	fs.IntVar(&o.parts, "parts", parts.Count, "restore: how many parts to start, as the hook's entries")
}

// parse reads a mode's options, then its logs, then, after --, the
// renderer's flags.
func (o *options) parse(fs *flag.FlagSet, args []string) (files, flags []string, err error) {
	o.register(fs)
	// The renderer's flags are split off first: the flag package takes a
	// "--" that comes straight after the options as its own.
	if i := slices.Index(args, "--"); i >= 0 {
		// Clipped, so that what is appended to the files never runs into
		// the flags.
		args, flags = args[:i:i], args[i+1:]
	}
	if err := fs.Parse(args); err != nil {
		return nil, nil, err
	}
	if o.old == "" {
		return nil, nil, errors.New("-a names the build to compare against")
	}
	o.jobs = max(o.jobs, 1)
	files = fs.Args()
	if o.list != "" {
		data, err := os.ReadFile(o.list)
		if err != nil {
			return nil, nil, err
		}
		for _, l := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
			if l = strings.TrimSpace(l); l != "" {
				files = append(files, l)
			}
		}
	}
	if len(files) == 0 {
		if files, err = pick(o); err != nil {
			return nil, nil, err
		}
	} else if files, err = batch(files, o.batch); err != nil {
		return nil, nil, err
	}
	for i, f := range files {
		if files[i], err = filepath.Abs(f); err != nil {
			return nil, nil, err
		}
	}
	if o.uncompacted {
		files = slices.DeleteFunc(files, func(p string) bool { return logs.Scan(p, true).Compactions > 0 })
	}
	if o.show {
		for _, f := range files {
			if private(f) {
				return nil, nil, errors.New("-show prints what a log holds, and this machine's own logs and exports are never printed")
			}
		}
	}
	if o.scratch == "" {
		o.scratch, err = os.MkdirTemp("", "pipefall-compare-")
	} else {
		err = os.MkdirAll(o.scratch, 0o755)
	}
	return files, flags, err
}

// done deletes the scratch folder, unless it is to be kept.
func (o *options) done() {
	if o.keep {
		fmt.Printf("compare: the scratch folder is kept: %s\n", o.scratch)
		return
	}
	os.RemoveAll(o.scratch)
}

// private reports whether a file is one of this machine's own logs or
// exports, whose content is never printed.
func private(path string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return true
	}
	home, _ := os.UserHomeDir()
	for _, root := range []string{claude.Home(), filepath.Join(home, ".claude"), filepath.Join(home, "Downloads"), logs.ExportsRoot()} {
		if rel, err := filepath.Rel(root, abs); err == nil && !strings.HasPrefix(rel, "..") {
			return true
		}
	}
	return false
}

// pick chooses logs and exports spread over the sizes there are, or every
// one of them with -all.
func pick(o *options) ([]string, error) {
	projects := logs.ProjectsRoot()
	mains, _ := filepath.Glob(filepath.Join(projects, "*", "*.jsonl"))
	var agents, exports []string
	folders, _ := filepath.Glob(filepath.Join(projects, "*"))
	for _, folder := range folders {
		agents = append(agents, claude.AgentLogs(folder)...)
	}
	for _, l := range logs.FindExports() {
		exports = append(exports, l.Path)
	}
	var out []string
	if o.all {
		out = append(append(append(out, mains...), agents...), exports...)
		return batch(out, o.batch)
	}
	out = append(out, spread(mains, o.pick, o.maxMB)...)
	out = append(out, spread(agents, o.agents, o.maxMB)...)
	out = append(out, spread(exports, o.exports, o.maxMB)...)
	if len(out) == 0 {
		return nil, errors.New("no logs: name some, or pick with -pick, -agents, -exports or -all")
	}
	return batch(out, o.batch)
}

// batch is the K-th of N batches of files, given as "K/N": each file goes to
// the batch a hash of its path names, so that a live log, which grows
// between one batch's run and the next, stays in one batch.
func batch(files []string, spec string) ([]string, error) {
	if spec == "" {
		return files, nil
	}
	var k, n int
	if _, err := fmt.Sscanf(spec, "%d/%d", &k, &n); err != nil || n < 1 || k < 1 || k > n {
		return nil, fmt.Errorf("-batch is K/N with 1 <= K <= N, not %q", spec)
	}
	var out []string
	for _, p := range files {
		h := fnv.New32a()
		h.Write([]byte(p))
		if int(h.Sum32()%uint32(n)) == k-1 {
			out = append(out, p)
		}
	}
	return out, nil
}

// spread is n of the files, from the smallest to the largest, evenly by
// rank.
func spread(files []string, n int, maxMB float64) []string {
	type sized struct {
		path string
		size int64
	}
	var all []sized
	for _, p := range files {
		st, err := os.Stat(p)
		if err != nil || st.Size() == 0 || maxMB > 0 && float64(st.Size()) > maxMB*1e6 {
			continue
		}
		all = append(all, sized{p, st.Size()})
	}
	slices.SortFunc(all, func(a, b sized) int { return int(a.size - b.size) })
	if n <= 0 || len(all) == 0 {
		return nil
	}
	var out []string
	for i := range n {
		k := 0
		if n > 1 {
			k = (i*(len(all)-1) + (n-1)/2) / (n - 1)
		}
		if p := all[k].path; !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// kind says what a file is, for the report.
func kind(path string) string {
	switch {
	case logs.IsExport(path):
		return "export"
	case claude.IsAgent(path):
		return "agent log"
	}
	return "main log"
}

// fileID names a file without saying what it is called: the start of a
// hash of its path.
func fileID(path string) string {
	h := sha256.Sum256([]byte(path))
	return hex.EncodeToString(h[:4])
}

func label(o *options, i, n int, path string) string {
	s := fmt.Sprintf("[%d/%d] %s %s, %.2f MB", i+1, n, kind(path), fileID(path), float64(stampOf(path).size)/1e6)
	if o.paths {
		s += " " + path
	}
	return s
}

// stamp is what tells a live log has moved: its size and time.
type stamp struct {
	size int64
	mod  time.Time
}

func stampOf(path string) stamp {
	st, err := os.Stat(path)
	if err != nil {
		return stamp{}
	}
	return stamp{st.Size(), st.ModTime()}
}

func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

// builds gives the two binaries, A the one compared against and B the one
// checked, each with what it is.
func builds(o *options) (a, b *side, err error) {
	root, err := moduleRoot()
	if err != nil {
		return nil, nil, err
	}
	a = &side{name: "A"}
	if a.bin, a.what, err = build(root, o.old, filepath.Join(o.scratch, "build-a")); err != nil {
		return nil, nil, fmt.Errorf("A: %v", err)
	}
	b = &side{name: "B"}
	if b.bin, b.what, err = build(root, o.new, filepath.Join(o.scratch, "build-b")); err != nil {
		return nil, nil, fmt.Errorf("B: %v", err)
	}
	return a, b, nil
}

// moduleRoot is the folder of this module's go.mod.
func moduleRoot() (string, error) {
	out, err := exec.Command("go", "env", "GOMOD").Output()
	mod := strings.TrimSpace(string(out))
	if err != nil || mod == "" || mod == os.DevNull {
		return "", errors.New("run it from inside the module")
	}
	return filepath.Dir(mod), nil
}

// build gives the binary spec names: a file as it is; else a revision of
// the repository at root, exported into dir and built there; "" is the
// working tree, built into dir.
func build(root, spec, dir string) (bin, what string, err error) {
	if spec != "" {
		if st, err := os.Stat(spec); err == nil && !st.IsDir() {
			abs, err := filepath.Abs(spec)
			return abs, "the binary " + abs, err
		}
	}
	src, what := root, "the working tree"
	if spec != "" {
		src, what = filepath.Join(dir, "src"), "revision "+spec
		if err := export(root, spec, src); err != nil {
			return "", "", err
		}
	}
	bin = filepath.Join(dir, "pipefall"+exeSuffix())
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/pipefall")
	cmd.Dir = src
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	if err := cmd.Run(); err != nil {
		return "", "", fmt.Errorf("building %s: %v\n%s", what, err, errOut.String())
	}
	return bin, what, nil
}

// export writes the files of a revision of the repository at root into dir.
func export(root, rev, dir string) error {
	cmd := exec.Command("git", "archive", "--format=tar", rev)
	cmd.Dir = root
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("%q is neither a file nor a revision: %v %s", rev, err, strings.TrimSpace(errOut.String()))
	}
	r := tar.NewReader(bytes.NewReader(out))
	for {
		h, err := r.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		path := filepath.Join(dir, filepath.FromSlash(h.Name))
		if rel, err := filepath.Rel(dir, path); err != nil || strings.HasPrefix(rel, "..") {
			return fmt.Errorf("the archive names %q, outside its folder", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = os.MkdirAll(path, 0o755)
		case tar.TypeReg:
			if err = os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
				var data []byte
				if data, err = io.ReadAll(r); err == nil {
					err = os.WriteFile(path, data, 0o644)
				}
			}
		}
		if err != nil {
			return err
		}
	}
}
