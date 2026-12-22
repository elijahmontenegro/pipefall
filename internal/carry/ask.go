package carry

import (
	"fmt"
	"io"
)

// Request is what pipefall asks of the summary Claude Code writes at a compaction. That
// summary lists the person's messages, and a short yes among them says nothing by
// itself: what it was a yes to stood in the words before it, which are gone. So what
// had been settled was lost, a compaction or two later. It asks for a note and for no
// more: nothing else of the summary is pipefall's to change.
const Request = `In the list of the user's messages, beside each one that accepts, refuses or picks something you had put to them, however briefly ("yes", "I like it", "not that one"), write what that was, in the words you used. Keep what an earlier summary wrote beside the messages it lists. Write everything else as you would without this request.`

// ask is the PreCompact hook that Claude Code waits for: it adds what the hook prints
// to its instructions for the summary, as it does what a person types after /compact.
// It asks wherever the restore will go in, and nowhere else (read).
func (r *run) ask(stdin io.Reader) {
	if r.read(stdin) {
		fmt.Fprintln(r.stdout, Request)
	}
}
