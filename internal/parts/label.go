package parts

import (
	"fmt"
	"strings"
)

// RestorePrefix starts everything a restore puts into a session after it
// compacts: each part's label, and the one line said instead when the record
// is late or cannot be made. The transcript tool knows a restore by it, so
// that it never renders one.
const RestorePrefix = "[Your own record up to this compaction, restored by pipefall"

// RestoreLate and RestoreFailed open the line a restore's first part says in
// place of the record: it was not ready in time, or it could not be made.
const (
	RestoreLate   = RestorePrefix + ": not ready in time.]"
	RestoreFailed = RestorePrefix + ": it could not be made.]"
)

// RestoreLabel is the line a restore's part starts with. Like a handover's,
// it says "part K of N".
func RestoreLabel(part, total int) string {
	return fmt.Sprintf("%s: part %d of %d]", RestorePrefix, part, total)
}

// Restored is what a text a restore inserted says of itself.
type Restored struct {
	Part, Total  int  // the part it is, of how many: 0 for the line said instead
	Late, Failed bool // the line said instead of the record
}

// ReadRestore reads a text a hook inserted as a restore's: a part under its
// label, or the line said instead. ok is false for any other text, a handover's
// part among them, and for one that merely quotes a restore further in.
func ReadRestore(s string) (Restored, bool) {
	switch {
	case !strings.HasPrefix(s, RestorePrefix+": "):
		return Restored{}, false
	case strings.HasPrefix(s, RestoreLate):
		return Restored{Late: true}, true
	case strings.HasPrefix(s, RestoreFailed):
		return Restored{Failed: true}, true
	}
	rest, ok := strings.CutPrefix(s[len(RestorePrefix)+2:], "part ")
	if !ok {
		return Restored{}, false
	}
	part, rest := digits(rest)
	rest, ok = strings.CutPrefix(rest, " of ")
	if !ok {
		return Restored{}, false
	}
	total, _ := digits(rest)
	// The label is read back by the function that writes it, so the two
	// cannot come apart.
	if part < 1 || part > total || !strings.HasPrefix(s, RestoreLabel(part, total)) {
		return Restored{}, false
	}
	return Restored{Part: part, Total: total}, true
}

// digits reads a number of at most six ASCII digits off the front of s, or 0.
func digits(s string) (int, string) {
	n, i := 0, 0
	for i < len(s) && i < 6 && '0' <= s[i] && s[i] <= '9' {
		n = n*10 + int(s[i]-'0')
		i++
	}
	return n, s[i:]
}
