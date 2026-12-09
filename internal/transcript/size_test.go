package transcript

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/parts"
)

// longSession writes a made-up main session: compactions first, each with its
// summary, then turns exchanges word for word, each reply width characters,
// and, when long > 0, a prompt of one line that long near the end. It gives
// the log.
func longSession(w *world, compactions, turns, width, long int) string {
	_, dir := w.sessions("repo")
	src := filepath.Join(dir, "2e2e2e2e-0000-4000-8000-000000000000.jsonl")
	var records []string
	n, parent := 0, ""
	add := func(fields string, root bool) {
		n++
		p := `"parentUuid":null`
		if parent != "" && !root {
			p = `"parentUuid":"` + parent + `"`
		}
		uuid := fmt.Sprintf("s%05d", n)
		at := base.Add(time.Duration(n) * time.Second).Format("2006-01-02T15:04:05Z")
		records = append(records, `{"uuid":"`+uuid+`",`+p+`,"timestamp":"`+at+`","cwd":"/repo",`+fields+`}`)
		parent = uuid
	}
	reply := strings.Repeat("and so on, ", width/11+1)[:width]
	turn := func(k int) {
		add(`"type":"user","message":{"role":"user","content":`+quote(fmt.Sprintf("Step %d, please.", k))+`}`, false)
		add(`"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":`+quote(fmt.Sprintf("Step %d is done, %s", k, reply))+`}]}`, false)
	}
	for k := range compactions {
		turn(-k - 1)
		add(`"type":"system","subtype":"compact_boundary","content":"Conversation compacted","logicalParentUuid":"`+parent+`","compactMetadata":{"trigger":"manual","preTokens":1000}`, true)
		add(`"type":"user","isCompactSummary":true,"message":{"role":"user","content":`+
			quote(fmt.Sprintf("This session is being continued from a previous conversation that ran out of context. Summary:\n1. Made-up point of compaction %d.", k+1))+`}`, false)
	}
	for k := range turns {
		if long > 0 && k == turns-3 {
			line := strings.Repeat("a long line \U0001F600 ", long/15+1)[:long]
			add(`"type":"user","message":{"role":"user","content":`+quote(line)+`}`, false)
			add(`"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Read it."}]}`, false)
		}
		turn(k)
	}
	w.log(src, 0, 0, records...)
	return src
}

// rendered renders src with args into a folder of its own and gives the
// document, the whole record and the notes, the folder named OUT in them.
func rendered(t *testing.T, w *world, src string, args ...string) (string, string, string) {
	t.Helper()
	// The pointer names when the document was rendered: one minute for all.
	t.Setenv("PIPEFALL_NOW", "2026-01-01T12:00:00+00:00")
	out := filepath.Join(w.root, "out-"+strconv.Itoa(len(args))+"-"+strings.Join(args, "_"), "doc.md")
	code, _, notes := run(append(append([]string{src}, args...), "-o", out)...)
	if code != 0 {
		t.Fatalf("%v: exit %d: %s", args, code, notes)
	}
	doc, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	found, _ := filepath.Glob(filepath.Join(filepath.Dir(out), "*_all.md"))
	if len(found) != 1 {
		t.Fatalf("%v: %d whole records", args, len(found))
	}
	whole, err := os.ReadFile(found[0])
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Dir(out)
	return strings.ReplaceAll(string(doc), folder, "OUT"), strings.ReplaceAll(string(whole), folder, "OUT"), notes
}

// TestPartsKeepsAWordForWordStretchWithinThem: a session that never
// compacted, which the cap can't shorten, is brought within its parts by
// leaving out its oldest turns, marked once, as few as it can; its header and
// its newest turns stay, and the whole record keeps everything.
func TestPartsKeepsAWordForWordStretchWithinThem(t *testing.T) {
	w := newWorld(t)
	src := longSession(w, 0, 3000, 300, 0)
	plain, wholePlain, _ := rendered(t, w, src)
	if n := len(parts.Cut(plain)); n <= 20 {
		t.Fatalf("the made-up session needs only %d parts", n)
	}
	doc, whole, notes := rendered(t, w, src, "--parts", "20")
	pieces := parts.Cut(doc)
	switch {
	case len(pieces) > 20:
		t.Errorf("%d parts", len(pieces))
	case len(pieces) < 19:
		t.Errorf("only %d parts: more was left out than needed", len(pieces))
	case parts.Join(pieces) != doc:
		t.Error("the parts joined are not the document")
	}
	if strings.Count(doc, "**Left out for length.**") != 1 || !strings.Contains(notes, "left out the oldest") {
		t.Errorf("the run left out is not marked once: %d marks, notes %s", strings.Count(doc, "**Left out for length.**"), notes)
	}
	if !strings.Contains(doc, "# Session: ") || strings.Contains(doc, "\U0000276F Step 0, please.") || strings.Contains(doc, "Step 0 is") {
		t.Error("the header went, or the oldest turn stayed")
	}
	body := strings.TrimSuffix(doc, "\n")
	if last := body[strings.LastIndex(body, "\n")+1:]; !strings.Contains(last, "Step 2999 is done") {
		t.Errorf("the transcript does not end on the newest turn: %q", last)
	}
	// The oldest turn kept comes right after the note, a turn whole.
	_, after, _ := strings.Cut(doc, "**Left out for length.**")
	_, after, _ = strings.Cut(after, "\n\n")
	if !strings.HasPrefix(after, "\U0000276F Step ") {
		t.Errorf("after the note: %.60q", after)
	}
	if whole != wholePlain || !strings.Contains(whole, "Step 0 is done") {
		t.Error("the whole record is not the whole record")
	}
	// More room, less left out.
	roomier, _, _ := rendered(t, w, src, "--parts", "30")
	if len(roomier) <= len(doc) || len(parts.Cut(roomier)) > 30 {
		t.Errorf("30 parts hold %d bytes, 20 hold %d", len(roomier), len(doc))
	}
	// Enough room, nothing left out: the same document as with no limit.
	if all, _, _ := rendered(t, w, src, "--parts", "1000"); all != plain {
		t.Error("a limit with room for all of it changed the document")
	}
}

// TestALineTooLongForAPartIsBrokenInTwo: a prompt of one line longer than a
// part is broken into lines that fit, nothing lost, so the parts make the
// document again exactly.
func TestALineTooLongForAPartIsBrokenInTwo(t *testing.T) {
	w := newWorld(t)
	src := longSession(w, 0, 10, 50, 25000)
	doc, _, _ := rendered(t, w, src, "--parts", "40")
	for i, line := range strings.Split(doc, "\n") {
		if parts.Units(line) > parts.Longest {
			t.Errorf("line %d is %d units", i+1, parts.Units(line))
		}
	}
	if pieces := parts.Cut(doc); parts.Join(pieces) != doc {
		t.Error("the parts joined are not the document")
	}
	plain, _, _ := rendered(t, w, src)
	if strings.ReplaceAll(doc, "\n", "") != strings.ReplaceAll(plain, "\n", "") {
		t.Error("breaking the line lost or changed something")
	}
	if strings.Count(doc, "\n") <= strings.Count(plain, "\n") {
		t.Error("the long line was not broken")
	}
}

// TestTheSummariesStayWhenTheOldestTurnsGo: in a session that compacted, the
// summaries the cap keeps stay, with its note on the one it left out; what
// goes is the oldest of the verbatim stretch after them.
func TestTheSummariesStayWhenTheOldestTurnsGo(t *testing.T) {
	w := newWorld(t)
	src := longSession(w, 3, 2000, 300, 0)
	doc, _, _ := rendered(t, w, src, "--parts", "10")
	pieces := parts.Cut(doc)
	if len(pieces) > 10 || parts.Join(pieces) != doc {
		t.Fatalf("%d parts, exact %v", len(pieces), parts.Join(pieces) == doc)
	}
	for _, k := range []int{1, 3} {
		if !strings.Contains(doc, fmt.Sprintf("Made-up point of compaction %d.", k)) {
			t.Errorf("summary %d went", k)
		}
	}
	if !strings.Contains(doc, "**Summaries left out for length.**") || strings.Count(doc, "**Left out for length.**") != 1 {
		t.Error("the cap's note went, or the turns left out are not marked once")
	}
	mark := strings.Index(doc, "**Left out for length.**")
	last := strings.Index(doc, "## The record from here is verbatim")
	if mark < 0 || mark < last || strings.Contains(doc, "\U0000276F Step 0, please.") || !strings.Contains(doc, "Step 1999 is done") {
		t.Errorf("the mark is at %d, the last summary at %d", mark, last)
	}
}

// TestAStretchWithOnePromptIsCutAtAReply: an agent asked once and working on
// for hours has no prompt to cut at after its first; its oldest replies go
// instead, and what stays starts with one.
func TestAStretchWithOnePromptIsCutAtAReply(t *testing.T) {
	w := newWorld(t)
	_, dir := w.sessions("repo")
	src := filepath.Join(dir, "3e3e3e3e-0000-4000-8000-000000000000.jsonl")
	records := []string{`{"uuid":"r0","parentUuid":null,"timestamp":"2026-03-01T12:00:00Z","cwd":"/repo","type":"user","message":{"role":"user","content":"Build it all."}}`}
	parent := "r0"
	for k := range 2000 {
		uuid := fmt.Sprintf("r%d", k+1)
		at := base.Add(time.Duration(k+1) * time.Second).Format("2006-01-02T15:04:05Z")
		text := fmt.Sprintf("Piece %d is built, %s", k, strings.Repeat("and so on, ", 27))
		records = append(records, `{"uuid":"`+uuid+`","parentUuid":"`+parent+`","timestamp":"`+at+`","cwd":"/repo","type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":`+quote(text)+`}]}}`)
		parent = uuid
	}
	w.log(src, 0, 0, records...)
	doc, _, _ := rendered(t, w, src, "--parts", "10")
	pieces := parts.Cut(doc)
	if len(pieces) > 10 || len(pieces) < 9 || parts.Join(pieces) != doc {
		t.Fatalf("%d parts, exact %v: more was left out than needed, or too little", len(pieces), parts.Join(pieces) == doc)
	}
	_, after, found := strings.Cut(doc, "**Left out for length.**")
	_, after, _ = strings.Cut(after, "\n\n")
	if !found || !strings.HasPrefix(after, "\U000025CF Piece ") || strings.Contains(doc, "Piece 0 is built") || !strings.Contains(doc, "Piece 1999 is built") {
		t.Errorf("after the note: %.60q", after)
	}
}
