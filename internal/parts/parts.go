// Package parts cuts a transcript into the parts its hook entries insert, and
// puts them in order (order.go), within one set of times (times.go).
//
// Claude Code puts the added contexts of one event's hooks into the model's
// input as one block: "<Event> hook additional context: ", then each hook's
// text, joined by one line end (Joiner), then a blank line and whatever comes
// next. It takes the texts in the order their hooks finish, so each part
// finishes only after the one before it. Measured on Claude Code 2.1.340 with
// ten entries made to finish in reverse, for SessionStart and SubagentStart:
// the texts went in last entry first, each exactly as printed (a lone line
// end, a lone space, white space at either end, CRLF and non-ASCII all kept),
// and an empty one not at all.
//
// So the parts are the transcript and nothing else: cut where it has a line
// end, that line end left for the join to put back, they make it again
// exactly, in the model's input and in Claude Code's record of it.
package parts

import "strings"

const (
	// Count is how many parts a handover and a restore have room for: one
	// hook entry each. The transcript tool keeps a transcript within them
	// (its --parts). A transcript of about 2,000 lines, the renderer's cap,
	// takes about 20 to 26 at the widths real ones have.
	Count = 40

	// Cap is how much of one hook's additionalContext Claude Code inserts
	// whole, in UTF-16 units, as JavaScript counts a string's length: 10,000
	// went in whole, 10,001 did not (Claude Code 2.1.340). Beyond it, Claude
	// Code saves the text to a file and inserts a preview.
	Cap = 10000

	// Longest is the longest line a transcript may hold for its parts to
	// make it again exactly: one shorter than Cap, so that even after an
	// empty line a part ends at a line end. The transcript tool breaks a
	// longer line in two.
	Longest = Cap - 1
)

// Joiner is what Claude Code puts between two hooks' added contexts.
const Joiner = "\n"

// Units is the length of s in UTF-16 units.
func Units(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// head is the longest start of s of at most limit UTF-16 units, never
// splitting a character.
func head(s string, limit int) string {
	n := 0
	for i, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if n+w > limit {
			return s[:i]
		}
		n += w
	}
	return s
}

// Cut is s in the parts that, joined as Claude Code joins them (Join), are s
// again exactly. Each is s between two of its line ends, the line end between
// them left out for the join to put back; each holds at most Cap UTF-16 units,
// as many as fit, and none is empty, since Claude Code inserts nothing for an
// empty one and its line end would be lost. While no line is longer than
// Longest there is always such a cut. A longer line is cut between characters,
// and there the join adds a line end: the transcript tool never writes one
// for a hook.
func Cut(s string) []string { return CutWith(s, Joiner) }

// CutWith is Cut for parts that Claude Code joins with joiner: each part ends
// where s holds the joiner, which is left out for the join to put back. With
// no joiner at all, a part ends at a line end where it can, else between
// characters, and the parts make s again whatever. Where s holds no joiner to
// cut at, a part is cut between characters, and the parts don't make s again.
func CutWith(s, joiner string) []string {
	var pieces []string
	for s != "" {
		if Units(s) <= Cap {
			return append(pieces, s)
		}
		at, skip := -1, len(joiner)
		if joiner == "" {
			// A cut after a line end, keeping it, else anywhere.
			window := head(s, Cap)
			if i := strings.LastIndexByte(window, '\n'); i > 0 {
				at = i + 1
			} else {
				at = len(window)
			}
		} else {
			// A cut at the window's end leaves Cap units before the joiner.
			window := head(s, Cap+Units(joiner))
			for end := len(window); ; {
				i := strings.LastIndex(window[:end], joiner)
				if i <= 0 {
					break
				}
				// Never at a joiner that ends s: the part after it would be
				// empty.
				if i+len(joiner) < len(s) {
					at = i
					break
				}
				end = i
			}
		}
		if at <= 0 {
			first := head(s, Cap)
			pieces = append(pieces, first)
			s = s[len(first):]
			continue
		}
		pieces = append(pieces, s[:at])
		s = s[at+skip:]
	}
	return pieces
}

// Join is the parts as Claude Code puts them into the model's input, joined
// by Joiner.
func Join(pieces []string) string { return JoinWith(pieces, Joiner) }

// JoinWith is Join with another joiner.
func JoinWith(pieces []string, joiner string) string { return strings.Join(pieces, joiner) }
