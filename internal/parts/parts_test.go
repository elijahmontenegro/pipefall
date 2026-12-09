package parts

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/elijahmontenegro/pipefall/internal/proc"
)

// TestAfterPreviousUnlessGivesUpWhenTold: a part waiting for the part before
// it to start, or to end, gives up as soon as it is told, and takes its own
// file away.
func TestAfterPreviousUnlessGivesUpWhenTold(t *testing.T) {
	folder := t.TempDir()
	// This process stands for a part 1 that started and runs on.
	os.WriteFile(filepath.Join(folder, "running.part1.pid"), []byte(proc.Self().String()), 0o644)
	for _, key := range []string{"never-started", "running"} {
		var told atomic.Bool
		time.AfterFunc(300*time.Millisecond, func() { told.Store(true) })
		began := time.Now()
		stopped, err := AfterPreviousUnless(folder, key, 2, told.Load)
		if !stopped || err != nil {
			t.Errorf("%s: stopped %v, %v", key, stopped, err)
		}
		if took := time.Since(began); took > 2*time.Second {
			t.Errorf("%s: gave up after %s", key, took)
		}
		if _, err := os.Stat(filepath.Join(folder, key+".part2.pid")); err == nil {
			t.Errorf("%s: the part's own file was left", key)
		}
	}
	if stopped, err := AfterPreviousUnless(folder, "first", 1, func() bool { return true }); stopped || err != nil {
		t.Errorf("the first part waits for no one, and is not stopped: %v %v", stopped, err)
	}
}

// TestThePartsJoinedAreTheTextExactly: joined as Claude Code joins them, the
// parts are the text byte for byte, whatever its lines hold: line ends kept or
// not at the end, CRLF, empty lines, white space, characters beyond U+FFFF,
// and lines as long as a transcript may hold. No part is empty, none is over
// Cap, and each is as full as it can be.
func TestThePartsJoinedAreTheTextExactly(t *testing.T) {
	longest := strings.Repeat("y", Longest)
	astral := strings.Repeat("\U0001F600", Longest/2) // Longest - 1 units
	cases := map[string]string{
		"one line":                         "just one line",
		"one line end":                     "\n",
		"two line ends":                    "\n\n",
		"exactly Cap":                      strings.Repeat("c", Cap),
		"Cap and a line end":               strings.Repeat("c", Cap-1) + "\n",
		"longest lines":                    longest + "\n" + longest + "\n" + longest,
		"longest after an empty line":      "a\n\n" + longest + "\n\n" + longest + "\n",
		"empty lines then the longest":     strings.Repeat("\n", 3) + longest,
		"astral lines":                     astral + "\n" + astral + "\nshort\n" + astral,
		"ends at the cap with a line end":  strings.Repeat("d", 5000) + "\n" + strings.Repeat("e", 4999) + "\n",
		"white space at the ends of parts": strings.Repeat(" spaced \n", 3000) + "  ",
	}
	words := []string{"word", " ", "\t", "\n", "\r\n", "\n\n", "\U000000E9", "\U00006F22\U00005B57", "\U0001F600", "\U00002028", "\f"}
	random := rand.New(rand.NewPCG(1, 2))
	for n := range 40 {
		var b strings.Builder
		for range random.IntN(80000) {
			b.WriteString(words[random.IntN(len(words))])
		}
		if random.IntN(3) == 0 {
			b.WriteString("\n" + strings.Repeat("z", Longest-random.IntN(50)) + "\n")
		}
		if random.IntN(2) == 0 {
			b.WriteString("\n")
		}
		cases[fmt.Sprintf("random %d", n)] = b.String()
	}
	for name, s := range cases {
		pieces := Cut(s)
		if Join(pieces) != s {
			t.Errorf("%s: the parts joined are not the text", name)
			continue
		}
		for i, piece := range pieces {
			switch {
			case piece == "":
				t.Errorf("%s: part %d is empty", name, i+1)
			case Units(piece) > Cap:
				t.Errorf("%s: part %d is %d units", name, i+1, Units(piece))
			case !utf8.ValidString(piece):
				t.Errorf("%s: part %d splits a character", name, i+1)
			}
			if i == len(pieces)-1 {
				continue
			}
			// As full as it can be: the next line, with the line end before
			// it, would not have fitted, unless taking it would have left
			// nothing after.
			next, _, _ := strings.Cut(pieces[i+1], "\n")
			rest := strings.Join(pieces[i+1:], Joiner)
			if Units(piece)+1+Units(next) <= Cap && len(rest) > len(next)+1 {
				t.Errorf("%s: part %d ends before a line it had room for", name, i+1)
			}
		}
	}
	if Cut("") != nil {
		t.Error("an empty text has parts")
	}
	if got := Units("a\U0001F600\U000000E9"); got != 4 {
		t.Errorf("Units: %d", got)
	}
	if got := head("ab\U0001F600", 3); got != "ab" {
		t.Errorf("head stops inside a character: %q", got)
	}
}

// TestALineLongerThanAPartIsCutBetweenCharacters: such a line has no line end
// to cut at, so it is cut between characters, and there the join adds a line
// end. This is why the transcript tool breaks such lines before a hook gets
// them.
func TestALineLongerThanAPartIsCutBetweenCharacters(t *testing.T) {
	s := "before\n" + strings.Repeat("\U0001F600", Cap) + "\nafter"
	pieces := Cut(s)
	if Join(pieces) == s {
		t.Fatal("a line longer than a part was joined back exactly")
	}
	for i, piece := range pieces {
		if Units(piece) > Cap || !utf8.ValidString(piece) || piece == "" {
			t.Errorf("part %d: %d units, valid %v", i+1, Units(piece), utf8.ValidString(piece))
		}
	}
}

// TestTheTwoPartsAroundAnEmptyLine: a text that needs a cut right after an
// empty line cuts there or before, never leaving an empty part, and a final
// line end is never the cut, since the part after it would be empty.
func TestTheTwoPartsAroundAnEmptyLine(t *testing.T) {
	for _, s := range []string{
		strings.Repeat("a", Cap) + "\n",
		strings.Repeat("a", Cap-1) + "\n\n",
		"x\n\n" + strings.Repeat("b", Longest),
		strings.Repeat("a", 100) + "\n\n" + strings.Repeat("b", Longest) + "\n",
	} {
		pieces := Cut(s)
		if Join(pieces) != s && !strings.HasPrefix(s, strings.Repeat("a", Cap)) {
			t.Errorf("%d units: the parts joined are not the text", Units(s))
		}
		for i, piece := range pieces {
			if piece == "" || Units(piece) > Cap {
				t.Errorf("%d units: part %d is %d units", Units(s), i+1, Units(piece))
			}
		}
	}
}

// TestAMarkerIsTakenOnlyWhole: a part never follows a marker it reads half
// written. "54" of "54321 0" names another process, one long gone, and the
// part after it went in at once, out of order, with nothing logged.
func TestAMarkerIsTakenOnlyWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "k.part1.pid")
	got := make(chan proc.Process, 1)
	go func() {
		p, _ := entered(path, time.Now().Add(time.Hour))
		got <- p
	}()
	for _, partial := range []string{"", "54", "shut", "54321 0"} {
		if err := os.WriteFile(path, []byte(partial), 0o644); err != nil {
			t.Fatal(err)
		}
		time.Sleep(150 * time.Millisecond)
		select {
		case p := <-got:
			t.Fatalf("a marker holding %q was taken, as %+v", partial, p)
		default:
		}
	}
	self := proc.Self()
	os.WriteFile(path, []byte(self.String()+"\n"), 0o644)
	select {
	case p := <-got:
		if p != self {
			t.Errorf("the whole marker was taken as %+v, want %+v", p, self)
		}
	case <-time.After(5 * time.Second):
		t.Error("the whole marker was never taken")
	}
}

// TestOnlyTheFirstMarkerCounts: a part's place is taken once; a second mark
// there, its own or a shut-out, finds it taken.
func TestOnlyTheFirstMarkerCounts(t *testing.T) {
	folder := t.TempDir()
	if err := Enter(folder, "k", 2); err != nil {
		t.Fatal(err)
	}
	if err := Enter(folder, "k", 2); err != ErrShutOut {
		t.Errorf("entering twice: %v, want ErrShutOut", err)
	}
	if err := ShutOut(folder, "k", 2); err != nil {
		t.Errorf("shutting out a part that entered: %v", err)
	}
	if p, out := entered(marker(folder, "k", 2), time.Now()); out || p != proc.Self() {
		t.Errorf("the part that entered first reads as %+v, shut out %v", p, out)
	}
	if left, _ := filepath.Glob(filepath.Join(folder, "*.tmp")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

// TestPartsCutForAnotherJoinMakeTheTextAgain: cut for a join Claude Code was
// seen to use, the parts joined with it are the text again: with no join at
// all, a part ends at a line end where it can; with two line ends, at a blank
// line. None is empty or over Cap.
func TestPartsCutForAnotherJoinMakeTheTextAgain(t *testing.T) {
	var b strings.Builder
	for n := range 3000 {
		fmt.Fprintf(&b, "paragraph %d, a line of it\nand another \U0001F600\n\n", n)
	}
	text := b.String() + "the end"
	for _, joiner := range []string{"", "\n\n", "\n"} {
		pieces := CutWith(text, joiner)
		if len(pieces) < 3 || JoinWith(pieces, joiner) != text {
			t.Errorf("%q: %d parts, joined the text %v", joiner, len(pieces), JoinWith(pieces, joiner) == text)
		}
		for i, piece := range pieces {
			if piece == "" || Units(piece) > Cap || !utf8.ValidString(piece) {
				t.Errorf("%q: part %d is %d units", joiner, i+1, Units(piece))
			}
			if joiner == "" && i < len(pieces)-1 && !strings.HasSuffix(piece, "\n") {
				t.Errorf("part %d ends inside a line, with no join", i+1)
			}
		}
	}
	if fmt.Sprint(CutWith(text, "\n")) != fmt.Sprint(Cut(text)) {
		t.Error("Cut is not CutWith one line end")
	}
	// A text with nowhere to cut for the join is cut between characters.
	long := strings.Repeat("x", Cap*2)
	if pieces := CutWith(long, "\n\n"); len(pieces) != 2 || JoinWith(pieces, "\n\n") == long {
		t.Errorf("%d parts", len(pieces))
	}
}
