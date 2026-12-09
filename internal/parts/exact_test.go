package parts

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"unicode/utf8"
)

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
		pieces := CutExact(s)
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
	if CutExact("") != nil {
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
	pieces := CutExact(s)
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
		pieces := CutExact(s)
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
