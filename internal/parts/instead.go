package parts

import "strings"

// Late and Failed open the one line an event's first part says when there is no
// transcript to put in: it was not ready in time, or it could not be made.
const (
	Late   = "[pipefall: the transcript of the work before this was not ready in time.]"
	Failed = "[pipefall: the transcript of the work before this could not be made.]"
)

// RestorePrefix opens what earlier versions said of a restore: up to 0.5, the
// line in place of the record, and up to 0.3 each part's label.
const RestorePrefix = "[Your own record up to this compaction, restored by pipefall"

// Instead reports whether a text is a line said in place of a transcript, and
// which: this version's, or one that an earlier version wrote.
func Instead(text string) (late, failed bool) {
	for _, line := range []string{Late, RestorePrefix + ": not ready in time.]"} {
		late = late || strings.HasPrefix(text, line)
	}
	for _, line := range []string{Failed, RestorePrefix + ": it could not be made.]",
		"[pipefall: your charge's handover could not be made"} {
		failed = failed || strings.HasPrefix(text, line)
	}
	return late, failed
}
