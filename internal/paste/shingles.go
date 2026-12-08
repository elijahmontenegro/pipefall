// Package paste finds pasted text that restates what a session already
// holds: a transcript of the session pasted back into it, or terminal
// scrollback of it. It compares content, not shape. Text is cut into
// overlapping runs of twelve words, shingles, which survive re-wrapping and
// re-formatting; a block of a user's text that is big enough, comes at a
// seam (the start of a session or just after a compaction), and is mostly
// made of shingles the session has had before, is elided down to a note.
package paste

import (
	"hash/crc32"
	"slices"
	"unicode/utf8"
)

// The rules' numbers.
const (
	// ShingleWords is how many words make a shingle.
	ShingleWords = 12
	// MinPaste is how long, in characters, a user's text must be before
	// it is judged a paste; below it a paste is not worth the risk.
	MinPaste = 20_000
	// MinSpan is how long, in characters, the run of lines to elide must
	// be.
	MinSpan = 10_000
	// CoveredLine is the share of a line's shingles that makes it a line
	// the session already holds.
	CoveredLine = 0.5
	// Coverage is the share of a block's shingles the session must already
	// hold for the block to be a restatement.
	Coverage = 0.35
)

// words are a text's words: lower-cased runs of ASCII letters, digits and
// apostrophes, each after the first behind a 0 byte in buf. Word i ends at
// ends[i].
type words struct {
	buf  []byte
	ends []int
	in   bool
}

func (w *words) add(c byte) {
	if !w.in {
		if len(w.ends) > 0 {
			w.buf = append(w.buf, 0)
		}
		w.in = true
	}
	w.buf = append(w.buf, c)
}

func (w *words) end() {
	if w.in {
		w.ends = append(w.ends, len(w.buf))
		w.in = false
	}
}

// wordsOf reads s's words. Two characters outside ASCII lower into a
// word's letters: the Kelvin sign is a "k", and a capital I with a dot is an
// "i" with a combining dot after it, which ends the word.
func wordsOf(s string) words {
	var w words
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			switch {
			case 'a' <= c && c <= 'z', '0' <= c && c <= '9', c == '\'':
				w.add(c)
			case 'A' <= c && c <= 'Z':
				w.add(c + 'a' - 'A')
			default:
				w.end()
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		switch r {
		case 0x212a:
			w.add('k')
		case 0x130:
			w.add('i')
			w.end()
		default:
			w.end()
		}
		i += size
	}
	w.end()
	return w
}

// Shingles are the hashes of s's sampled shingles, sorted, each once. A
// shingle's hash is the CRC-32 of its words joined by 0 bytes, and the
// shingles kept are those whose hash is even: chosen by content, so a
// passage gives the same shingles wherever it stands.
func Shingles(s string) []uint32 {
	w := wordsOf(s)
	var out []uint32
	for i := 0; i+ShingleWords <= len(w.ends); i++ {
		start := 0
		if i > 0 {
			start = w.ends[i-1] + 1
		}
		if h := crc32.ChecksumIEEE(w.buf[start:w.ends[i+ShingleWords-1]]); h%2 == 0 {
			out = append(out, h)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Set is a set of shingle hashes: what a session has said so far.
type Set struct {
	slots []uint32 // 0 is an empty slot
	n     int
	zero  bool
	shift uint
}

// Len is how many hashes s holds.
func (s *Set) Len() int {
	if s.zero {
		return s.n + 1
	}
	return s.n
}

// Has reports whether s holds h.
func (s *Set) Has(h uint32) bool {
	if h == 0 {
		return s.zero
	}
	if len(s.slots) == 0 {
		return false
	}
	mask := uint32(len(s.slots) - 1)
	for i := (h * 0x9e3779b1) >> s.shift; ; i = (i + 1) & mask {
		switch s.slots[i] {
		case h:
			return true
		case 0:
			return false
		}
	}
}

// Add puts h in s.
func (s *Set) Add(h uint32) {
	if h == 0 {
		s.zero = true
		return
	}
	if 2*(s.n+1) > len(s.slots) {
		s.grow()
	}
	mask := uint32(len(s.slots) - 1)
	for i := (h * 0x9e3779b1) >> s.shift; ; i = (i + 1) & mask {
		switch s.slots[i] {
		case h:
			return
		case 0:
			s.slots[i] = h
			s.n++
			return
		}
	}
}

func (s *Set) grow() {
	old := s.slots
	size := 1 << 10
	if len(old) > 0 {
		size = 2 * len(old)
	}
	s.slots = make([]uint32, size)
	s.shift = 32
	for n := size; n > 1; n >>= 1 {
		s.shift--
	}
	s.n = 0
	for _, h := range old {
		if h != 0 {
			s.Add(h)
		}
	}
}

// hits is how many of g s holds.
func (s *Set) hits(g []uint32) int {
	n := 0
	for _, h := range g {
		if s.Has(h) {
			n++
		}
	}
	return n
}

func (s *Set) addAll(g []uint32) {
	for _, h := range g {
		s.Add(h)
	}
}

// share reports whether s holds at least the share at of g. g is not
// empty.
func (s *Set) share(g []uint32, at float64) bool {
	return float64(s.hits(g))/float64(len(g)) >= at
}
