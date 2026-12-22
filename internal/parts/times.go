package parts

import "time"

// The times of an event's parts are one set, the same when an agent starts and
// when a session or an agent has compacted. Claude Code starts the parts all at once, and the
// agent or the session waits until the last has ended. A part
//
//  1. waits for the transcript, until Deadline at most;
//  2. then waits for a part before it that never came, for Wait at most;
//  3. and goes in AfterExit after the part before it.
//
// So the last of Count parts goes in within Deadline + Wait + (Count-1) x
// AfterExit, 150 s, of its start, and Timeout, at which Claude Code stops a
// hook, leaves half a minute more for a machine slow to start it. A test in
// internal/hooks holds the sum.
const (
	// AfterExit is the pause after the part before has ended, so that Claude
	// Code has taken in that part's end before this part's comes. Claude Code
	// learns of its hooks' ends in its event loop; when the loop is busy for
	// longer than the gap, two ends reach it at once, and it takes them in an
	// order that need not be theirs: libuv, for one, calls the exit callbacks
	// of children that ended together in the order it started them. On a busy
	// runner, an observer learning of ends after the processes (the tests'
	// own, Go) took parts 20 ms apart out of order, again and again; the
	// earlier hook's 250 ms ran for weeks with no part out of order. So the
	// parts go in in (parts - 1) x AfterExit at the least: 3 s for 13 parts,
	// about 10 s for 40.
	AfterExit = 250 * time.Millisecond

	// Timeout is a part's hook entry's timeout.
	Timeout = 180 * time.Second
)

var (
	// Deadline is how long the parts wait for the transcript. A person waits
	// with them, so it is no longer than a slow render should need: on the
	// machine pipefall was built on, the transcript of a 1.5 GB session took 52
	// s, begun with the compaction, a minute or two before its parts, and that
	// of the busiest charge 6 s. Past it, the first part says in one line where
	// the transcript will be, and the render goes on. Tests shorten it.
	Deadline = 120 * time.Second

	// Wait is how long a part waits, once the parts know what goes in, for one
	// before it that has not taken its place. A part takes its place as soon as
	// it starts, so only one that has not started keeps another waiting: on a
	// loaded machine the parts of one event have started up to 8 s apart. Two
	// and a half times that shuts out no part that is only slow, and a part that
	// never starts holds the agent or the session up for no longer, however many
	// they are: the parts after them all wait at once. Tests shorten it.
	Wait = 20 * time.Second
)
