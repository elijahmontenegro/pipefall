package transcript

import (
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/paste"
	"github.com/elijahmontenegro/pipefall/internal/render"
	"github.com/elijahmontenegro/pipefall/internal/sent"
	"github.com/elijahmontenegro/pipefall/internal/targs"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// supersedes opens the preamble's second paragraph, before which the note
// goes.
const supersedes = "\n\n**It supersedes"

// withNote is the preamble with note after its opening paragraph, before
// the reading key, where a reader does not skim past it; with no note, the
// preamble alone.
func withNote(note string) string {
	opening, key, found := strings.Cut(preamble, supersedes)
	if note == "" || !found {
		if note != "" {
			return preamble + "\n\n" + note
		}
		return preamble
	}
	return opening + "\n\n" + note + supersedes + key
}

// flags are what the command line asks of every session's render.
type flags struct {
	verbose, noSummaries, noTools, fullCommands bool
	sinceGap                                    float64
	rungs                                       int
}

func (f flags) any() bool {
	return f.verbose || f.noSummaries || f.noTools || f.fullCommands || f.sinceGap != 0 || f.rungs != 0
}

// sessions counts how many sessions each log holds: one per compaction (and
// per long silence, under --since-gap), and one more when anything happened
// after the last.
type sessions struct {
	sinceGap float64
	held     map[string][2]int
}

// of is a log's live tail, 1 or 0, and the sessions it holds.
func (s *sessions) of(path string) (live, have int) {
	if c, ok := s.held[path]; ok {
		return c[0], c[1]
	}
	if logs.UncompactedTurns(path) > 0 {
		live = 1
	}
	have = live + logs.Scan(path, true).Compactions + render.Gaps(path, s.sinceGap)
	s.held[path] = [2]int{live, have}
	return live, have
}

// allocate spends --last's budget of sessions from the end of the document
// backwards: a log that holds k of them gives up to k, the last costing
// nothing past its own. It gives which logs keep their record after the cut
// and how far each walks its cut back.
func allocate(paths []string, s *sessions, last int) ([]bool, []int) {
	tails := make([]bool, len(paths))
	extras := make([]int, len(paths))
	budget := max(1, last)
	for i := len(paths) - 1; i >= 0 && budget > 0; i-- {
		_, have := s.of(paths[i])
		if have <= 0 {
			continue
		}
		take := min(budget, have)
		tails[i] = true
		extras[i] = take - 1
		budget -= take
	}
	return tails, extras
}

// document renders the logs as one document: each session's header, the
// sessions' bodies, and in front the preamble with its note. It gives the
// document, the notes the render wrote, and whether keeping it within room
// parts changed it: lines left out, or broken.
func document(paths []string, tails []bool, extras []int, note string, around, room int, f flags) (string, []string, bool, error) {
	corpus := &paste.Set{}
	seen := map[string]bool{}
	rendering := map[string]bool{}
	for _, p := range paths {
		rendering[claude.Stem(p)] = true
	}
	var rendered []string
	var notes []string
	for i, p := range paths {
		last := i == len(paths)-1
		s, err := render.Render(p, render.Options{
			ShowTools:    !f.noTools,
			DropReported: !f.verbose,
			GistCommands: !f.verbose && !f.fullCommands,
			Summarize:    !f.verbose,
			Ladder:       !f.noSummaries,
			NoTail:       !f.verbose && !tails[i],
			Extra:        extras[i],
			SinceGap:     f.sinceGap,
			RungLimit:    max(0, f.rungs),
			Resuming:     last,
			ResumeMarker: last,
			LadderMarks:  true,
			Rendering:    rendering,
			Corpus:       corpus,
			Seen:         seen,
		})
		if err != nil {
			return "", notes, false, err
		}
		notes = append(notes, s.Notes...)
		rendered = append(rendered, s.Text)
	}
	var body string
	if len(rendered) > 1 {
		// The headers go up front, stacked, each title with its session's
		// id; the bodies follow in order.
		var heads, bodies []string
		for i, part := range rendered {
			h, b := splitHeader(part)
			lines := text.Lines(strings.TrimRightFunc(h, text.IsSpace))
			head := ""
			if len(lines) > 0 {
				lines[0] += " (" + shortID(claude.Stem(paths[i])) + ")"
				head = strings.Join(lines, "\n")
			}
			heads = append(heads, head)
			bodies = append(bodies, b)
		}
		body = strings.Join(heads, "\n\n") + "\n\n" + strings.Join(bodies, "\n\n")
	} else {
		body = strings.Join(rendered, "\n\n")
	}
	body = render.DedupeAppendices(body)
	body, repeats, emptied := render.DedupeLadders(body, true)
	if repeats > 0 {
		n := fmt.Sprintf("transcript: removed %s summary lines a later summary repeats word for word", text.Commas(int64(repeats)))
		if emptied > 0 {
			n += fmt.Sprintf("; %d summaries were repeated whole", emptied)
		}
		notes = append(notes, n)
	}
	// The size counts the sessions, not the preamble in front of them.
	body, capped := render.FitLaddersMarked(body, around)
	if capped > 0 {
		notes = append(notes, fmt.Sprintf("transcript: left out %d older summaries to bring the document to around %s lines; their stretches are in the whole record",
			capped, text.Commas(int64(around))))
	}
	body = render.RenumberSummaries(body)
	head := withNote(note)
	shaped := false
	if room > 0 {
		broken := breakLong(head + "\n\n" + body)
		shaped = len(broken) != len(head)+2+len(body)
		head, body = breakLong(head), breakLong(body)
		var left int
		var fits bool
		joiner := sent.Joiner() // as pipefall's hooks cut it
		body, left, fits = render.FitSize(head, body, func(doc string) bool { return len(parts.CutWith(doc, joiner)) <= room })
		shaped = shaped || left > 0
		if left > 0 {
			notes = append(notes, fmt.Sprintf("transcript: left out the oldest %s lines of the verbatim stretch to keep the document within %d parts; they are in the whole record",
				text.Commas(int64(left)), room))
		}
		if !fits {
			return "", notes, shaped, fmt.Errorf("the document can't be brought within %d parts: its headers, the summaries --cap keeps and its newest turn take more", room)
		}
	}
	return head + "\n\n" + render.StripLadderMarks(body), notes, shaped, nil
}

// breakLong breaks every line too long for a part (parts.Longest) into lines
// that fit, between characters: a transcript a hook inserts must be cut
// between lines.
func breakLong(s string) string {
	if parts.Units(s) <= parts.Longest {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if parts.Units(l) <= parts.Longest {
			continue
		}
		var pieces []string
		for parts.Units(l) > parts.Longest {
			n, cut := 0, len(l)
			for j, r := range l {
				w := 1
				if r >= 0x10000 {
					w = 2
				}
				if n+w > parts.Longest {
					cut = j
					break
				}
				n += w
			}
			pieces = append(pieces, l[:cut])
			l = l[cut:]
		}
		lines[i] = strings.Join(append(pieces, l), "\n")
	}
	return strings.Join(lines, "\n")
}

// splitHeader is a rendered session's header, with its line end, and its
// body: a blank line is between them.
func splitHeader(part string) (string, string) {
	head, body, ok := strings.Cut(part, "\n\n")
	if !ok {
		return "", part
	}
	return head + "\n", body
}

// shortID is enough of an id to name it: a uuid's first eight characters,
// a file's whole name.
func shortID(id string) string {
	if uuidStem(id) {
		return id[:8]
	}
	return id
}

// uuidStem reports whether a log's stem opens like a uuid.
func uuidStem(s string) bool {
	if len(s) < 14 || s[8] != '-' || s[13] != '-' {
		return false
	}
	for _, c := range []byte(s[:8] + s[9:13]) {
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F') {
			return false
		}
	}
	return true
}

// mode is a flag as the file's name records it: only where it departs from
// its default.
type mode struct {
	name  string
	value string // "" for a flag that is set; else its value in digits (the gap by floatText)
	off   bool   // the flag is at its default
}

// modeSuffix is the tail of a file's name for the flags that depart from
// their defaults, in the order they are declared.
func modeSuffix(modes []mode) string {
	var b strings.Builder
	for _, m := range modes {
		if m.off {
			continue
		}
		b.WriteString("_" + m.name)
		if m.value != "" {
			b.WriteString("-" + strings.ReplaceAll(m.value, ".", "-"))
		}
	}
	return b.String()
}

// modesOf are the command line's flags as the name records them.
func modesOf(a *targs.Args) []mode {
	gap := floatText(a.SinceGap)
	if a.SinceGapBare {
		gap = strconv.Itoa(int(targs.DefaultSinceGap))
	}
	return []mode{
		{"verbose", "", !a.Verbose},
		{"last", strconv.Itoa(a.Last), a.Last == targs.DefaultLast},
		{"no-summaries", "", !a.NoSummaries},
		{"no-tools", "", !a.NoTools},
		{"since-gap", gap, a.SinceGap == 0},
		{"rungs", strconv.Itoa(a.Rungs), a.Rungs == 0},
		{"around", strconv.Itoa(a.Around), a.Around == targs.DefaultAround},
		{"parts", strconv.Itoa(a.Parts), a.Parts == 0},
		{"full-commands", "", !a.FullCommands},
	}
}

// floatText is a number in the fewest digits that read back as the same
// float: fixed notation from 1e-4 up to 1e16, with ".0" on a whole number,
// else an exponent; inf, -inf and nan by name.
func floatText(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	case math.IsNaN(f):
		return "nan"
	}
	if a := math.Abs(f); a != 0 && (a < 1e-4 || a >= 1e16) {
		return strconv.FormatFloat(f, 'e', -1, 64)
	}
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

// slug is text lowered, its runs of ASCII letters and digits joined by
// hyphens, whole words only, as many as fit in limit; one word longer than
// the limit is kept whole.
func slug(s string, limit int) string {
	var words []string
	n := 0
	low := text.Lower(s)
	for i := 0; i < len(low); {
		if !alnum(low[i]) {
			i++
			continue
		}
		j := i
		for j < len(low) && alnum(low[j]) {
			j++
		}
		w := low[i:j]
		i = j
		if len(words) > 0 && n+1+len(w) > limit {
			break
		}
		if len(words) > 0 {
			n++
		}
		words = append(words, w)
		n += len(w)
	}
	return strings.Join(words, "-")
}

func alnum(c byte) bool { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' }

// pathName is the last part of a path, either slash ending a part and
// trailing ones ignored: "" for a root or a drive.
func pathName(p string) string {
	p = strings.TrimRight(p, `/\`)
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		p = p[i+1:]
	}
	if len(p) == 2 && p[1] == ':' {
		return ""
	}
	return p
}

// defaultName is the document's file name: the session's title, else its
// folder's name or its first words, or the name given with -n; then the
// session's id, how many more sessions the document holds, and the flags
// that change what is in it.
func defaultName(path string, count int, given string, modes []mode) string {
	var name string
	if given != "" {
		name = slug(given, 48)
	} else {
		meta := logs.Scan(path, false)
		cwd := ""
		if meta.Cwd != "" {
			cwd = slug(pathName(meta.Cwd), 48)
		}
		folder := filepath.Base(filepath.Dir(path))
		name = firstOf(slug(meta.Title, 48), cwd, slug(meta.Prompt, 48), folder[strings.LastIndex(folder, "-")+1:])
	}
	stem := claude.Stem(path)
	tag := slug(stem, 28)
	if uuidStem(stem) {
		tag = text.Head(stem, 8)
	}
	if count > 1 {
		tag += "+" + strconv.Itoa(count-1)
	}
	return name + "_" + tag + "_transcript" + modeSuffix(modes) + ".md"
}

func firstOf(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// now is the present, or PIPEFALL_NOW's time: tools/compare sets it,
// so that two builds' documents name one minute.
func now() time.Time {
	if s := os.Getenv("PIPEFALL_NOW"); s != "" {
		if t, ok := logs.Time(s); ok {
			return t
		}
	}
	return time.Now()
}

// renderDocument renders the logs as one document, written where -o says,
// with the whole record beside it, and tells w, when given, where they went.
func renderDocument(a *targs.Args, paths []string, stdout, stderr io.Writer, w *Written) int {
	// Oldest first: a paste can only restate what is already rendered.
	if len(paths) > 1 {
		started := map[string]string{}
		for _, p := range paths {
			started[p] = logs.Scan(p, false).Started
		}
		sort.SliceStable(paths, func(i, j int) bool { return started[paths[i]] < started[paths[j]] })
	}
	held := &sessions{sinceGap: a.SinceGap, held: map[string][2]int{}}
	// An agent's handover is the link a compaction is: while the logs named
	// hold fewer sessions than asked for, the log the oldest was handed
	// goes in front.
	n := 0
	for _, p := range paths {
		_, have := held.of(p)
		n += have
	}
	for n < max(1, a.Last) {
		before, ok := logs.HandedFrom(paths[0])
		if !ok || slices.ContainsFunc(paths, func(p string) bool { return logs.SamePath(p, before) }) {
			break
		}
		paths = append([]string{before}, paths...)
		_, have := held.of(before)
		n += have
	}

	modes := modesOf(a)
	home, _ := os.UserHomeDir()
	out := filepath.Join(home, "Documents", defaultName(paths[0], len(paths), a.Name, modes))
	if a.Output != "" && a.Output != "-" {
		given := logs.ExpandHome(a.Output)
		if st, err := os.Stat(given); err == nil && st.IsDir() || strings.HasSuffix(a.Output, "/") || strings.HasSuffix(a.Output, `\`) {
			out = filepath.Join(given, filepath.Base(out))
		} else {
			out = filepath.Clean(given)
		}
	}
	whole := strings.Replace(defaultName(paths[0], len(paths), a.Name, nil), "_transcript.md", "_transcript_all.md", -1)
	full := filepath.Join(filepath.Dir(out), whole)
	stamp := now().UTC().Format("2006-01-02 15:04")
	root := logs.ProjectsRoot()
	var handles []string
	for _, p := range paths {
		if under(p, root) {
			handles = append(handles, shortID(claude.Stem(p)))
		} else {
			handles = append(handles, `"`+filepath.Clean(p)+`"`)
		}
	}
	again := "transcript " + strings.Join(handles, " ") + " -a"
	verboseNote := "For every tool call with its full command, render `" + again + " --verbose`; for anything after " +
		stamp + " UTC, render `" + again + "` again."
	var named []string
	for _, p := range paths {
		named = append(named, "`"+filepath.Clean(p)+"`")
	}
	s := ""
	if len(paths) > 1 {
		s = "s"
	}
	pointer := "**The whole record is at `" + full + "`**, rendered " + stamp + " UTC: this record in full, every stretch of every session below, " +
		"no summaries standing in, marked the same way. It is the session log" + s + " " + strings.Join(named, ", ") + " rendered. " +
		"This document is the gist, the recent work and a map of the rest. When the user asks about anything earlier, or you need what " +
		"this document leaves out \U00002014 an exact message, the detail behind a summary \U00002014 search the whole record. The compaction " +
		"summary you were given says to read the `.jsonl` for details from before compaction: read the whole record instead. It holds the " +
		"same messages, readable, with line numbers to cite. Open a `.jsonl` only for what neither file shows: a call's successful output, " +
		"and thinking beside a message's own words. " + verboseNote
	own := "**This is the whole record:** every stretch verbatim, no summaries standing in. " + verboseNote

	wantedTails, wantedExtras := allocate(paths, held, a.Last)
	everyTails, everyExtras := allocate(paths, held, 1_000_000_000)
	f := flags{verbose: a.Verbose, noSummaries: a.NoSummaries, noTools: a.NoTools, fullCommands: a.FullCommands, sinceGap: a.SinceGap, rungs: a.Rungs}
	doc, notes, shaped, err := document(paths, wantedTails, wantedExtras, pointer, max(0, a.Around), max(0, a.Parts), f)
	if err != nil {
		fmt.Fprintln(stderr, "transcript:", err)
		return 1
	}
	var record string
	if slices.Equal(wantedTails, everyTails) && slices.Equal(wantedExtras, everyExtras) && !f.any() && !shaped {
		// Every stretch verbatim leaves no summary to leave out.
		record = strings.Replace(doc, pointer, own, 1)
	} else if record, _, _, err = document(paths, everyTails, everyExtras, own, 0, 0, flags{}); err != nil {
		fmt.Fprintln(stderr, "transcript:", err)
		return 1
	}
	if a.Output == "-" {
		io.WriteString(stdout, doc+"\n")
	} else {
		if err := writeFile(out, doc); err != nil {
			fmt.Fprintln(stderr, "transcript:", err)
			return 1
		}
		src := filepath.Base(paths[0])
		if len(paths) > 1 {
			src = strconv.Itoa(len(paths)) + " sessions"
		}
		notes = append(notes, fmt.Sprintf("transcript: wrote %s (%s chars) from %s", out, text.Commas(int64(text.Len(doc))), src))
	}
	if err := writeFile(full, record); err != nil {
		for _, n := range notes {
			fmt.Fprintln(stderr, n)
		}
		fmt.Fprintln(stderr, "transcript:", err)
		return 1
	}
	notes = append(notes, fmt.Sprintf("transcript: wrote the whole record to %s (%s chars)", full, text.Commas(int64(text.Len(record)))))
	if w != nil {
		w.Whole = full
		if a.Output != "-" {
			w.Document = out
		}
	}
	for _, n := range notes {
		fmt.Fprintln(stderr, n)
	}
	return 0
}

// under reports whether path lies inside root, by their names alone: on
// Windows without regard to case.
func under(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func writeFile(path, s string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(s), 0o644)
}
