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
	"github.com/elijahmontenegro/pipefall/internal/text"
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

func TestPartsCutBetweenLinesAndKeepEveryCharacter(t *testing.T) {
	var b strings.Builder
	for n := range 5000 {
		fmt.Fprintf(&b, "line %d\n", n)
	}
	text := b.String() + strings.Repeat("x", 20000) + "\nend\n"
	pieces := Cut(text)
	if strings.Join(pieces, "") != text {
		t.Fatal("the pieces joined are not the text")
	}
	for i, piece := range pieces {
		if Units(piece) > Size {
			t.Errorf("piece %d is %d units", i+1, Units(piece))
		}
		if Units(Label(40, 40))+1+Units(piece) >= Cap {
			t.Errorf("piece %d with its label reaches the cap", i+1)
		}
		if i < len(pieces)-1 && !strings.HasSuffix(piece, "\n") && Units(piece) < Size {
			t.Errorf("piece %d ends inside a line it had room for", i+1)
		}
	}
}

// TestCutCountsUTF16Units: a character beyond U+FFFF is two units, and a line
// longer than a piece is cut between characters, never inside one.
func TestCutCountsUTF16Units(t *testing.T) {
	line := strings.Repeat("\U0001F600", 7000) + "\n"
	text := line + "short\n" + line
	pieces := Cut(text)
	if strings.Join(pieces, "") != text {
		t.Fatal("the pieces joined are not the text")
	}
	for i, piece := range pieces {
		if !utf8.ValidString(piece) {
			t.Errorf("piece %d splits a character", i+1)
		}
		if Units(piece) > Size {
			t.Errorf("piece %d is %d units", i+1, Units(piece))
		}
	}
	if got := Units("a\U0001F600\U000000E9"); got != 4 {
		t.Errorf("Units: %d", got)
	}
	if got := head("ab\U0001F600", 3); got != "ab" {
		t.Errorf("head stops inside a character: %q", got)
	}
}

// TestCutCountsCharactersWhereEveryCharacterIsOneUnit: with no character
// beyond U+FFFF, units are characters, and the pieces are those a cut by
// characters makes.
func TestCutCountsCharactersWhereEveryCharacterIsOneUnit(t *testing.T) {
	words := []string{"word", "\U000000E9", "\U00006F22\U00005B57", " ", "\t", "\n", "\r\n", "\U00002028", "\U00000085", "\f", "\n\n"}
	random := rand.New(rand.NewPCG(1, 2))
	for range 30 {
		var b strings.Builder
		for range random.IntN(60000) {
			b.WriteString(words[random.IntN(len(words))])
		}
		if random.IntN(3) == 0 {
			b.WriteString(strings.Repeat("y", 9000+random.IntN(20000)))
		}
		text := b.String()
		got, want := Cut(text), characterCut(text, Size)
		if len(got) != len(want) {
			t.Fatalf("%d pieces, by characters %d", len(got), len(want))
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("piece %d differs from the cut by characters", i+1)
			}
		}
	}
}

// characterCut cuts text as Cut does, counting code points where Cut counts
// UTF-16 units.
func characterCut(s string, size int) []string {
	var pieces []string
	var piece []rune
	for _, line := range text.SplitLines(s, true) {
		runes := []rune(line)
		for len(runes) > size {
			if len(piece) > 0 {
				pieces = append(pieces, string(piece))
				piece = nil
			}
			pieces = append(pieces, string(runes[:size]))
			runes = runes[size:]
		}
		if len(piece)+len(runes) > size {
			pieces = append(pieces, string(piece))
			piece = nil
		}
		piece = append(piece, runes...)
	}
	if len(piece) > 0 {
		pieces = append(pieces, string(piece))
	}
	return pieces
}

// TestTheFirstAndTheNewestPiecesGoInWhenTheyDoNotAllFit: the first piece
// holds the preamble and the newest the line the agent resumes at; the oldest
// after the first are left out.
func TestTheFirstAndTheNewestPiecesGoInWhenTheyDoNotAllFit(t *testing.T) {
	for _, c := range []struct {
		total, count int
		pieces       []int
		from, to     int
	}{
		{3, 40, []int{1, 2, 3}, 0, 0},
		{3, 3, []int{1, 2, 3}, 0, 0},
		{4, 3, []int{1, 3, 4}, 2, 2},
		{45, 40, append([]int{1}, upFrom(7, 45)...), 2, 6},
		{5, 2, []int{1, 5}, 2, 4},
		{5, 1, []int{1}, 2, 5},
	} {
		var got []int
		for entry := 1; entry <= c.count+1; entry++ {
			if piece := Piece(entry, c.total, c.count); piece != 0 {
				got = append(got, piece)
			}
		}
		if fmt.Sprint(got) != fmt.Sprint(c.pieces) {
			t.Errorf("%d pieces with room for %d: entries carry %v, want %v", c.total, c.count, got, c.pieces)
		}
		if from, to := Left(c.total, c.count); from != c.from || to != c.to {
			t.Errorf("%d pieces with room for %d: left out %d to %d, want %d to %d", c.total, c.count, from, to, c.from, c.to)
		}
	}
	if Piece(0, 5, 40) != 0 || Piece(-1, 50, 40) != 0 {
		t.Error("an entry outside 1 to count carries a piece")
	}
}

// TestFitTakesTheFirstAndAsManyOfTheNewestAsFit: the parts that go in, as
// their texts measure, fit the budget, and one more would not; however small
// the budget, the first piece and the newest go in.
func TestFitTakesTheFirstAndAsManyOfTheNewestAsFit(t *testing.T) {
	var pieces []string
	for n := range 30 {
		pieces = append(pieces, fmt.Sprintf("piece %02d ", n+1)+strings.Repeat("words ", 165)+"\n")
	}
	where := filepath.Join("state", "a-rendering.md")
	// units is what k parts insert, measured from their texts.
	units := func(k int) int {
		n := 0
		for entry := 1; entry <= k; entry++ {
			number := Piece(entry, len(pieces), k)
			text := Label(number, len(pieces))
			if entry == 1 {
				text += Note(len(pieces), k, where)
			}
			n += Units(text + "\n" + pieces[number-1])
		}
		return n
	}
	for _, budget := range []int{0, 500, units(2), units(2) + 1, units(3) - 1, units(3), 12345, 20000, units(29), units(30), 1 << 30} {
		k := Fit(pieces, 40, budget, Label, where)
		switch {
		case k < 2:
			t.Errorf("budget %d: %d parts, fewer than the first and the newest", budget, k)
		case k > 2 && units(k) > budget:
			t.Errorf("budget %d: %d parts take %d", budget, k, units(k))
		case k < 30 && units(k+1) <= budget:
			t.Errorf("budget %d: %d parts, though %d fit in %d", budget, k, k+1, units(k+1))
		}
	}
	if k := Fit(pieces, 40, 1<<30, Label, where); k != 30 {
		t.Errorf("all should fit: %d", k)
	}
	if k := Fit(pieces, 12, 1<<30, Label, where); k != 12 {
		t.Errorf("no more parts than entries: %d", k)
	}
	if k := Fit(pieces[:1], 40, 0, Label, where); k != 1 {
		t.Errorf("one piece: %d", k)
	}
	if k := Fit(pieces, 1, 0, Label, where); k != 1 {
		t.Errorf("one entry: %d", k)
	}
	if got := Note(30, 12, where); got != " [Parts 2 to 19, the oldest after this one, did not fit: 18 of 30 left out. They are in "+where+".]" {
		t.Errorf("Note: %q", got)
	}
	if Note(30, 30, where) != "" || Note(30, 40, where) != "" {
		t.Error("a note where nothing is left out")
	}
}

func upFrom(first, last int) []int {
	var list []int
	for n := first; n <= last; n++ {
		list = append(list, n)
	}
	return list
}

func TestLabel(t *testing.T) {
	if got := Label(3, 12); got != "[The transcript of the agent of your charge before you, part 3 of 12]" {
		t.Errorf("Label: %q", got)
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
