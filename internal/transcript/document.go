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

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/paste"
	"github.com/elijahmontenegro/pipefall/internal/render"
	"github.com/elijahmontenegro/pipefall/internal/sent"
	"github.com/elijahmontenegro/pipefall/internal/targs"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// flags are what the command line asks of every session's render.
type flags struct {
	verbose, noSummaries, noTools, fullCommands bool
	sinceGap                                    float64
	rungs                                       int
}

// reads reports whether the flags change what of a log is read, and so not
// only how it is written.
func (f flags) reads() bool { return f.noTools || f.sinceGap != 0 }

// source is a log a document may render: one a person named, or one of the
// lineage that leads to it.
type source struct {
	logs.Upto
	named  bool
	newest bool // its newest epoch is of the newest work, which goes in whole
}

// sourcesOf are the logs of a lineage, in the order they ended, and who goes on
// from them: the conversation itself, which has compacted, or an agent of the charge
// that starts, with the other agents of the charge at work then. named is the one a
// person named, or "". Whether other agents' work is in the document at all,
// draft.reader says.
func sourcesOf(l charge.Lineage, named string) ([]source, reader, error) {
	var list []source
	older := len(l.Ended) - l.Newest()
	for i, a := range l.Ended {
		list = append(list, source{a.Upto, logs.SamePath(a.Path, named), i >= older})
	}
	to := reader{charge: true, own: l.Own}
	for _, a := range l.Running {
		told, err := told(a)
		if err != nil {
			return nil, to, err
		}
		to.others = append(to.others, atWork{a.ID(), told})
	}
	return list, to, nil
}

// told is what an agent was last given to do, by all that its log held then. Of the same
// log, the document takes no more than what the agent had reported on.
func told(a charge.Agent) (string, error) {
	undo, err := logs.Limit(a.Path, a.Size)
	if err != nil {
		return "", err
	}
	defer undo()
	l, err := render.Read(a.Path, render.Options{ShowTools: true})
	if err != nil {
		return "", err
	}
	return l.Told(), nil
}

// sources are the logs of a command line, oldest first, and who goes on from them:
// several in the order they started, of which the last holds the newest work, for
// whoever it is of; one of an agent of a charge, after the charge's agents before
// it, in the order they ended, as they stood when it ended itself: what the agent
// after it was given. Who was at work then is not said, as that is over.
func sources(paths []string) ([]source, reader, error) {
	if len(paths) == 1 {
		if l, ok := charge.Of(paths[0]); ok {
			l.Running = nil
			return sourcesOf(l, paths[0])
		}
	}
	var list []source
	for _, p := range paths {
		list = append(list, source{Upto: logs.Upto{Path: p}, named: true})
	}
	if len(list) > 1 {
		started := map[string]string{}
		for _, p := range paths {
			started[p] = logs.Scan(p, false).Started
		}
		sort.SliceStable(list, func(i, j int) bool { return started[list[i].Path] < started[list[j].Path] })
	}
	list[len(list)-1].newest = true
	return list, reader{own: true}, nil
}

// draft is a document in the making: the logs it may render, oldest first, and
// how much of each goes in.
type draft struct {
	flags   flags
	last    int // how many epochs --last asks for, or 0
	around  int // --cap's lines, or 0
	room    int // --parts, or 0
	sources []source
	to      reader // who it is for, were every log in it
	// head is what comes in front of a body made of the logs at paths, and tail what
	// comes after it, or "".
	head func(paths []string, body string) string
	tail string
	// keep is how many of each log's newest epochs go in word for word.
	keep []int
	// logs are the logs as read each on its own, to measure them, and texts
	// what each was last written as, with how many of its epochs.
	logs  []*render.Log
	texts []measured
	alone bool // there is one log, so on its own is how it is read
}

// reader is who the document is for with n of its logs in it. Where that is the
// reader's own work alone, it is their own record, and none of a charge: they carry
// none, or are the first of it, or left no room for the others' work.
func (d *draft) reader(n int) reader {
	to := d.to
	to.charge = to.charge && !(to.own && n == 1)
	return to
}

type measured struct {
	keep int
	text string
}

// options are how the i-th log is written with its newest keep epochs word for
// word.
func (d *draft) options(i, keep int, f flags) render.Options {
	stems := map[string]bool{}
	for _, s := range d.sources {
		stems[claude.Stem(s.Path)] = true
	}
	return render.Options{
		ShowTools:    !f.noTools,
		DropReported: !f.verbose,
		GistCommands: !f.verbose && !f.fullCommands,
		Keep:         keep,
		Ladder:       !f.noSummaries,
		SinceGap:     f.sinceGap,
		RungLimit:    max(0, f.rungs),
		Resuming:     i == len(d.sources)-1,
		Held:         i == len(d.sources)-1 && d.to.own,
		LadderMarks:  true,
		Rendering:    stems,
	}
}

// settle decides how much of each log goes in, and leaves out the logs that
// give nothing. The newest work goes in whole, whatever it comes to: a session's
// newest epoch, or a charge's, the newest epoch of each agent that ended since
// one last went on from them (charge.Lineage.Newest). So does work that has no report
// yet, back to where it began, however many compactions and agents it went through.
// Then come the epochs before that, whole, newest first, through one log and then the log before it, as many
// as bring the document to around --cap's lines and fit within --parts. With
// --last, that many epochs go in instead, counted back the same way. What is
// older in a log that gave an epoch comes as its summaries; a log that gave none
// gives nothing, unless a person named it.
func (d *draft) settle() error {
	n := len(d.sources)
	d.keep, d.logs, d.texts, d.alone = make([]int, n), make([]*render.Log, n), make([]measured, n), n == 1
	if d.flags.verbose && d.last == 0 {
		// Every session a person named, whole, with no size to come near.
		for i, s := range d.sources {
			if s.named {
				d.keep[i] = render.All
			}
		}
	} else if err := d.walk(); err != nil {
		return err
	}
	var given draft
	for i, s := range d.sources {
		k := d.keep[i]
		if k == 0 && !s.named && i < n-1 {
			continue
		}
		if d.flags.verbose && k > 0 {
			k = render.All
		}
		given.sources, given.keep, given.logs = append(given.sources, s), append(given.keep, k), append(given.logs, d.logs[i])
	}
	d.sources, d.keep, d.logs = given.sources, given.keep, given.logs
	return nil
}

// walk takes epochs into the document: the newest work, then one epoch more at a
// time, from the newest back, until it holds as many as it should.
func (d *draft) walk() error {
	taken, size := 0, 0
	for i, s := range d.sources {
		if !s.newest || d.last > 0 {
			continue
		}
		n, err := d.epochs(i)
		if err != nil {
			return err
		}
		d.keep[i] = min(1, n)
		taken += d.keep[i]
	}
	// An agent of a charge that was cut off leaves its step to the next, which may be
	// cut off too: its instructions are then in a log before the newest.
	for i := len(d.sources) - 1; i >= 0 && d.last == 0; i-- {
		if err := d.read(i); err != nil {
			return err
		}
		n, reported := d.logs[i].Open(d.options(i, 0, d.flags))
		taken += max(0, n-d.keep[i])
		d.keep[i] = max(d.keep[i], n)
		if reported || !d.to.charge {
			break
		}
	}
	if taken > 0 && d.around > 0 {
		var err error
		if size, _, err = d.lines(0, d.keep[0]); err != nil {
			return err
		}
	}
	for i := len(d.sources) - 1; i >= 0; i-- {
		n, err := d.epochs(i)
		if err != nil {
			return err
		}
		for k := d.keep[i] + 1; k <= n; k++ {
			with := 0
			switch {
			case d.last > 0:
				if taken == d.last {
					return nil
				}
			case d.around == 0:
				if taken > 0 {
					return nil
				}
			default:
				// One more goes in while the document stays within the size,
				// or, past it, lands nearer to it than without; and never one
				// that could not go in whole.
				var fits bool
				var err error
				if with, fits, err = d.lines(i, k); err != nil {
					return err
				}
				if taken > 0 && (!fits || with > d.around && with-d.around >= abs(size-d.around)) {
					return nil
				}
			}
			d.keep[i], size = k, with
			taken++
		}
	}
	return nil
}

// epochs is how many epochs the i-th log holds.
func (d *draft) epochs(i int) (int, error) {
	if err := d.read(i); err != nil {
		return 0, err
	}
	return d.logs[i].Epochs(d.options(i, 0, d.flags)), nil
}

// read reads the i-th log on its own, once.
func (d *draft) read(i int) (err error) {
	if d.logs[i] == nil {
		d.logs[i], err = render.Read(d.sources[i].Path, d.options(i, 0, d.flags))
	}
	return err
}

// lines is how many lines the document's sessions take with the epochs taken so
// far and the i-th log's newest keep ones, counting, of the summaries that
// stand for what is older, only those that must stay; and whether the document
// then fits within its parts.
func (d *draft) lines(i, keep int) (n int, fits bool, err error) {
	var paths, texts []string
	for j, s := range d.sources {
		k := d.keep[j]
		if j == i {
			k = keep
		}
		if k == 0 && !s.named {
			continue
		}
		if err := d.read(j); err != nil {
			return 0, false, err
		}
		if m := d.texts[j]; m.text == "" || m.keep != k {
			d.texts[j] = measured{k, d.logs[j].Write(d.options(j, k, d.flags)).Text}
		}
		paths, texts = append(paths, s.Path), append(texts, d.texts[j].text)
	}
	body, _, _, _ := compose(paths, texts, render.Fewest)
	for l := range strings.SplitSeq(body, "\n") {
		if !render.IsMark(l) {
			n++
		}
	}
	return n, d.room == 0 || within(breakLong(d.head(paths, body)), breakLong(body), d.tail, d.room), nil
}

// within reports whether a document of head, body and tail fits in room parts, as
// pipefall's hooks cut it.
func within(head, body, tail string, room int) bool {
	return len(parts.CutWith(closed(head+"\n\n"+render.StripMarks(body), tail), sent.Joiner())) <= room
}

// closed is a document with tail after a blank line, or as it is without one.
func closed(doc, tail string) string {
	if tail == "" {
		return doc
	}
	return strings.TrimRight(doc, "\n") + "\n\n" + tail + "\n"
}

func abs(n int) int { return max(n, -n) }

// compose makes one body of the sessions' texts, each as rendered from the log
// at the same place in paths: the headers in front, stacked, when there are
// several, then the sessions in order; what a later summary or a hook's
// appendix repeats said once; and the summaries fitted to around lines. The
// marks (render.IsMark) are left in. It gives how many lines were repeats, how
// many summaries were repeats whole, and how many were left out for length.
func compose(paths, texts []string, around int) (body string, repeats, emptied, capped int) {
	if len(texts) > 1 {
		// The headers go up front, stacked, each title with its session's
		// id; the bodies follow in order.
		var heads, bodies []string
		for i, part := range texts {
			h, b := splitHeader(part)
			lines := text.Lines(strings.TrimRightFunc(h, text.IsSpace))
			head, id := "", shortID(claude.Stem(paths[i]))
			if len(lines) > 0 {
				lines[0] += " (" + id + ")"
				head = strings.Join(lines, "\n")
			}
			heads = append(heads, head)
			bodies = append(bodies, render.SessionMark+id+"\n"+b)
		}
		body = strings.Join(heads, "\n\n") + "\n\n" + strings.Join(bodies, "\n\n")
	} else {
		body = strings.Join(texts, "\n\n")
	}
	body, repeats, emptied = render.DedupeLadders(render.DedupeAppendices(body), true)
	// The size counts the sessions, not the preamble in front of them.
	body, capped = render.FitLaddersMarked(body, around)
	return render.RenumberSummaries(body), repeats, emptied, capped
}

// write renders the logs, oldest first, so that a paste can only restate what
// is already rendered: each as the document has it, and as the whole record
// does. It gives what the document's renders noted too. A log is read once for
// both, unless the flags change what is read, or the log shares records with an
// earlier one that the whole record holds and the document left out.
func (d *draft) write() (doc, whole, notes []string, err error) {
	corpus, seen, held := &paste.Set{}, map[string]bool{}, map[string]bool{}
	both := !d.flags.reads()
	for i, s := range d.sources {
		o := d.options(i, d.keep[i], d.flags)
		o.Corpus, o.Seen = corpus, seen
		l := d.logs[i]
		if !d.alone || l == nil {
			if l, err = render.Read(s.Path, o); err != nil {
				return nil, nil, nil, err
			}
		}
		written := l.Write(o)
		doc, notes = append(doc, written.Text), append(notes, written.Notes...)
		if both = both && !l.Claimed(held); both {
			o := d.options(i, render.All, flags{})
			o.Seen = held
			whole = append(whole, l.Write(o).Text)
		}
	}
	if both {
		return doc, whole, notes, nil
	}
	whole, corpus, held = nil, &paste.Set{}, map[string]bool{}
	for i, s := range d.sources {
		o := d.options(i, render.All, flags{})
		o.Corpus, o.Seen = corpus, held
		written, err := render.Render(s.Path, o)
		if err != nil {
			return nil, nil, nil, err
		}
		whole = append(whole, written.Text)
	}
	return doc, whole, notes, nil
}

// document makes a document of the logs' texts: what head says of the sessions,
// then the sessions, their summaries fitted to around lines, then tail, the whole kept
// within room parts: by leaving out more of the older summaries, and only then the oldest
// of what is kept word for word. It gives the document and what it did.
func document(paths, texts []string, head func(body string) string, tail string, around, room int) (string, []string, error) {
	var notes []string
	body, repeats, emptied, capped := compose(paths, texts, around)
	size := "around " + text.Commas(int64(around)) + " lines"
	if room > 0 && !within(breakLong(head(body)), breakLong(body), tail, room) {
		size = fmt.Sprintf("within %d parts", room)
		body, repeats, emptied, capped = compose(paths, texts, render.Fewest)
	}
	if repeats > 0 {
		n := fmt.Sprintf("transcript: removed %s summary lines a later summary repeats word for word", text.Commas(int64(repeats)))
		if emptied > 0 {
			n += fmt.Sprintf("; %d summaries were repeated whole", emptied)
		}
		notes = append(notes, n)
	}
	if capped > 0 {
		notes = append(notes, fmt.Sprintf("transcript: left out %d older summaries to bring the document to %s; their stretches are in the whole record",
			capped, size))
	}
	opening := head(body)
	if room > 0 {
		opening, body = breakLong(opening), breakLong(body)
		joiner := sent.Joiner() // as pipefall's hooks cut it
		fitted, left, fits := render.FitSize(opening, body, func(doc string) bool { return len(parts.CutWith(closed(doc, tail), joiner)) <= room })
		if left > 0 {
			notes = append(notes, fmt.Sprintf("transcript: left out the oldest %s verbatim lines to keep the document within %d parts; they are in the whole record",
				text.Commas(int64(left)), room))
		}
		if !fits {
			return "", notes, fmt.Errorf("the document can't be brought within %d parts: its headers, the summaries --cap keeps and its newest turn take more", room)
		}
		// It explains what is left, which can only make it shorter.
		opening, body = breakLong(head(fitted)), fitted
	}
	return closed(opening+"\n\n"+render.StripMarks(body), tail), notes, nil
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
		{"last", strconv.Itoa(a.Last), a.Last <= 0},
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

// named is what a document of the log at path is called: the name given with
// -n, else the session's title, else its folder's name or its first words.
func named(path, given string) string {
	if given != "" {
		return slug(given, 48)
	}
	meta := logs.Scan(path, false)
	cwd := ""
	if meta.Cwd != "" {
		cwd = slug(pathName(meta.Cwd), 48)
	}
	folder := filepath.Base(filepath.Dir(path))
	return firstOf(slug(meta.Title, 48), cwd, slug(meta.Prompt, 48), folder[strings.LastIndex(folder, "-")+1:])
}

// fileName is a document's file name: what it is called; then the id of the
// session at path, how many more sessions the document holds, and the flags
// that change what is in it.
func fileName(name, path string, count int, modes []mode) string {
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

// renderDocument renders the logs as one document for its reader, written where -o
// says, with the whole record beside it, and tells w, when given, where they went.
func renderDocument(a *targs.Args, list []source, to reader, stdout, stderr io.Writer, w *Written) int {
	fail := func(err error) int {
		fmt.Fprintln(stderr, "transcript:", err)
		return 1
	}
	for _, s := range list {
		if s.Size > 0 {
			undo, err := logs.Limit(s.Path, s.Size)
			if err != nil {
				return fail(err)
			}
			defer undo()
		}
	}
	d := &draft{sources: list, to: to, tail: breakLong(to.ending()), last: max(0, a.Last), around: max(0, a.Around), room: max(0, a.Parts),
		flags: flags{verbose: a.Verbose, noSummaries: a.NoSummaries, noTools: a.NoTools, fullCommands: a.FullCommands, sinceGap: a.SinceGap, rungs: a.Rungs}}
	at := placed(a, list)
	d.head = func(paths []string, body string) string {
		to := d.reader(len(paths))
		return opening(to, at.pointer(paths, to), body)
	}
	if err := d.settle(); err != nil {
		return fail(err)
	}
	var paths []string
	for _, s := range d.sources {
		paths = append(paths, s.Path)
	}
	out, full := at.files(paths)
	texts, wholes, notes, err := d.write()
	if err != nil {
		return fail(err)
	}
	doc, said, err := document(paths, texts, func(body string) string { return d.head(paths, body) }, d.tail, d.around, d.room)
	if err != nil {
		return fail(err)
	}
	notes = append(notes, said...)
	record, _, err := document(paths, wholes, func(body string) string { return opening(d.reader(len(paths)), at.whole(paths), body) }, "", 0, 0)
	if err != nil {
		return fail(err)
	}
	if a.Output == "-" {
		io.WriteString(stdout, doc+"\n")
	} else {
		if err := writeFile(out, doc); err != nil {
			return fail(err)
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
		return fail(err)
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

// onlyAtWork writes what an agent is given whose charge has finished nothing yet, while
// others are on its first tasks: who they are, and on what.
func onlyAtWork(a *targs.Args, to reader, stderr io.Writer, w *Written) int {
	if err := writeFile(a.Output, closed(logs.PreambleHeads[0], breakLong(to.ending()))); err != nil {
		fmt.Fprintln(stderr, "transcript:", err)
		return 1
	}
	if w != nil {
		w.Document = a.Output
	}
	return 0
}

// place is where a document goes, what it is called, and what it says of
// itself and of the whole record beside it.
type place struct {
	args  *targs.Args
	main  string // the log it is named for
	name  string // what it is called
	stamp string
}

// placed is the place of a document of the logs in list: named for the first
// session a person named, or, where none is, as the hooks name none, for the
// newest.
func placed(a *targs.Args, list []source) place {
	main := list[len(list)-1].Path
	if i := slices.IndexFunc(list, func(s source) bool { return s.named }); i >= 0 {
		main = list[i].Path
	}
	return place{a, main, named(main, a.Name), now().UTC().Format("2006-01-02 15:04")}
}

// files are where the document of the logs at paths is written, as -o says,
// and the whole record beside it.
func (p place) files(paths []string) (out, full string) {
	home, _ := os.UserHomeDir()
	out = filepath.Join(home, "Documents", fileName(p.name, p.main, len(paths), modesOf(p.args)))
	switch o := p.args.Output; o {
	case "":
	case "-":
		out = filepath.Join(kept(p.main), filepath.Base(out))
	default:
		given := logs.ExpandHome(o)
		if st, err := os.Stat(given); err == nil && st.IsDir() || strings.HasSuffix(o, "/") || strings.HasSuffix(o, `\`) {
			out = filepath.Join(given, filepath.Base(out))
		} else {
			out = filepath.Clean(given)
		}
	}
	whole := strings.Replace(fileName(p.name, p.main, len(paths), nil), "_transcript.md", "_transcript_all.md", -1)
	return out, filepath.Join(filepath.Dir(out), whole)
}

// kept is where pipefall keeps what it makes for the project a log is of, and
// deletes it after a month (own.Place): where the whole record goes when the
// document is printed. A log that is in no project's folder, as an export, gives
// the folder it is in.
func kept(log string) string {
	sessions := claude.ProjectFolder(log)
	if !under(sessions, logs.ProjectsRoot()) {
		sessions = claude.ProjectKey(filepath.Dir(log))
	}
	return own.Place("", sessions)
}

// more says how to render the logs at paths for what neither file shows.
func (p place) more(paths []string) string {
	root := logs.ProjectsRoot()
	var handles []string
	for _, path := range paths {
		if under(path, root) {
			handles = append(handles, shortID(claude.Stem(path)))
		} else {
			handles = append(handles, `"`+filepath.Clean(path)+`"`)
		}
	}
	again := "transcript " + strings.Join(handles, " ") + " -a"
	return "For every tool call with its full command, render `" + again + " --verbose`; for anything after " +
		p.stamp + " UTC, render `" + again + "` again."
}

// pointer is what the document says to its reader of the whole record.
func (p place) pointer(paths []string, to reader) string {
	_, full := p.files(paths)
	var named []string
	for _, path := range paths {
		named = append(named, "`"+filepath.Clean(path)+"`")
	}
	s := ""
	if len(paths) > 1 {
		s = "s"
	}
	summary := ""
	if to.own {
		summary = "The compaction summary you were given says to read the `.jsonl` for details from before compaction: read the whole record instead. "
	}
	return "**The whole record is at `" + full + "`**, rendered " + p.stamp + " UTC: this record in full, every stretch of every session below, " +
		"no summaries standing in, marked the same way. It is the session log" + s + " " + strings.Join(named, ", ") + " rendered. " +
		"This document is the gist, the recent work and a map of the rest. When the user asks about anything earlier, or you need what " +
		"this document leaves out \U00002014 an exact message, the detail behind a summary \U00002014 search the whole record. " + summary +
		"It holds the same messages, readable, with line numbers to cite. Open a `.jsonl` only for what neither file shows: a call's " +
		"successful output, and thinking beside a message's own words. " + p.more(paths)
}

// whole is what the whole record says of itself.
func (p place) whole(paths []string) string {
	return "**This is the whole record:** every stretch verbatim, no summaries standing in. " + p.more(paths)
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
