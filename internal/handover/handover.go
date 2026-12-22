// Package handover is the SubagentStart hook: it puts the work of a charge's
// agents before into the next one's context.
//
// Claude Code runs the hook once per part, each hook entry with its own
// --part, when an agent of a charge starts: the entries' matcher names the
// charges (internal/hooks). It acts only for an agent whose definition takes
// a charge here, and only when the agent is new rather than resumed. Then the
// charge's lineage, every agent of it in the project whose work has ended, in
// the order they ended (charge.LineageOf), is rendered as a transcript, in
// this process, once however many entries ask, and each entry returns its part
// of it as additionalContext, finishing only after the part before it, so that
// Claude Code inserts the parts in order before the agent's first word.
//
// The parts are the transcript and nothing else: no label, no note. Joined as
// Claude Code joins them, they are the transcript file byte for byte
// (parts.Cut). How much of the lineage it holds is the transcript's own to
// settle, as a restore's is: the newest work whole, whatever it comes to, then
// the work before it, up to around 2,000 lines, all within the parts there are
// entries for (the renderer's --parts).
//
// Each part notes the handover for the next session's upkeep, which reads
// Claude Code's record of what went in and tells the person of any part
// missing (package missing): nothing about a missing part goes to the agent.
//
// Anything else (another agent, a resumed one, a charge's first agent) returns
// at once with nothing. When the charge's handover cannot be made, the first
// part says so in one line, so neither the agent nor the person relies on a
// context that is not there. The hook never fails as a program: whatever goes
// wrong goes to errors.log, and it exits 0.
package handover

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/carry"
	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/health"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/missing"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/printed"
	"github.com/elijahmontenegro/pipefall/internal/sent"
	"github.com/elijahmontenegro/pipefall/internal/standing"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// The steps a test replaces: the wait for the parts before, the rendering,
// and the search for the agents before.
var (
	follow    = parts.Follow
	render    = carry.Render
	lineageOf = charge.LineageOf
)

// hook is one part's run.
type hook struct {
	stdout        io.Writer
	part          int
	parts         int // the hook's entries
	agentID       string
	isCharge      bool
	projectFolder string
	folder        string
	key           string // the order's key, once this registration does the work: the agent's own
	entered       bool   // in the order: the parts after it follow it
	said          bool
}

// Main runs one part of the hook, `pipefall handover --part K --parts N`,
// with the event on stdin, and returns its exit status: always 0.
func Main(args []string, stdin io.Reader, stdout io.Writer) int {
	h := &hook{stdout: stdout}
	defer func() {
		if r := recover(); r != nil {
			err := fmt.Errorf("panic: %v\n%s", r, debug.Stack())
			health.Fault(err)
			h.fail(err)
		}
	}()
	h.run(args, stdin)
	return 0
}

func (h *hook) run(args []string, stdin io.Reader) {
	part, count, err := flags(args)
	if err != nil {
		h.fail(err)
		return
	}
	h.part, h.parts = part, count
	data, err := io.ReadAll(stdin)
	if err != nil {
		h.fail(err)
		return
	}
	var event map[string]any
	if err := json.Unmarshal(data, &event); err != nil || event == nil {
		h.fail(fmt.Errorf("the event is not a JSON object: %v", err))
		return
	}
	if event["hook_event_name"] != "SubagentStart" {
		return
	}
	agentType, _ := event["agent_type"].(string)
	h.agentID, _ = event["agent_id"].(string)
	project := os.Getenv("CLAUDE_PROJECT_DIR")
	if project == "" {
		project, _ = event["cwd"].(string)
	}
	if project == "" {
		project, _ = os.Getwd()
	}
	c := charge.Find(agentType, project)
	if c == nil {
		return
	}
	h.isCharge = true
	transcriptPath, _ := event["transcript_path"].(string)
	if transcriptPath == "" {
		h.fail(errors.New("the event has no transcript_path"))
		return
	}
	h.projectFolder = claude.ProjectFolder(transcriptPath)
	resumed, err := claude.Resumed(h.projectFolder, h.agentID)
	if err != nil {
		h.fail(err)
		return
	}
	if resumed {
		return
	}
	// Every registration that fires runs this; the one that claims the start
	// does it.
	works, err := standing.Works(project, "agent-"+h.agentID, 24*time.Hour)
	if err != nil {
		h.fail(err)
		return
	}
	if !works {
		h.isCharge = false // the other registration speaks for this start
		return
	}
	if h.folder, err = carry.Renderings(h.projectFolder, carry.DataRoot("")); err != nil {
		h.fail(err)
		return
	}
	// From here a part that fails still keeps the order (fail).
	h.key = "start-" + h.agentID
	lineage, err := carry.Lineage(h.folder, h.agentID, func() charge.Lineage {
		return lineageOf(h.projectFolder, agentType, h.agentID, time.Time{})
	})
	if err != nil {
		h.fail(err)
		return
	}
	if len(lineage.Ended) == 0 {
		return
	}
	stem := carry.Stem(lineage, count)
	text, err := render(lineage, count, h.folder)
	if err != nil {
		h.fail(err)
		return
	}
	// Cut for the join Claude Code was last seen to use.
	joiner := sent.Joiner()
	pieces := parts.CutWith(text, joiner)
	if parts.JoinWith(pieces, joiner) != text || len(pieces) > count {
		h.fail(fmt.Errorf("%s.md can't go in exactly: its %d parts, for %d entries, make it again: %v",
			stem, len(pieces), count, parts.JoinWith(pieces, joiner) == text))
		return
	}
	// The next session's upkeep checks Claude Code's record of what went in.
	if err := missing.Note(missing.Noted{Kind: logs.HandoverKind, Name: h.agentID, Key: h.agentID,
		Folder: h.projectFolder, Transcript: filepath.Join(h.folder, stem+".md"), Joiner: &joiner}); err != nil {
		h.log(err)
	}
	if part > len(pieces) {
		return
	}
	if err := parts.Enter(h.folder, h.key, part); err != nil {
		if errors.Is(err, parts.ErrShutOut) {
			h.log(err) // the part after this one knows this one is missing
			return
		}
		h.fail(err)
		return
	}
	h.entered = true
	if gone := follow(h.folder, h.key, part); len(gone) > 0 {
		h.log(fmt.Errorf("parts before this one are missing: %v", gone))
	}
	if part == len(pieces) {
		parts.FinishLast(h.folder, h.key, part)
	}
	parts.Said(h.folder, h.key, part)
	h.say(pieces[part-1])
}

// flags reads --part K --parts N.
func flags(args []string) (part, count int, err error) {
	set := flag.NewFlagSet("handover", flag.ContinueOnError)
	set.SetOutput(io.Discard)
	set.IntVar(&part, "part", 0, "")
	set.IntVar(&count, "parts", 0, "")
	if err := set.Parse(args); err != nil {
		return 0, 0, fmt.Errorf("handover %q: %w", args, err)
	}
	if set.NArg() > 0 || count < 1 || part < 1 || part > count {
		return 0, 0, fmt.Errorf("handover %q: needs --part K --parts N, with K from 1 to N", args)
	}
	return part, count, nil
}

// say returns the part's context to Claude Code as JSON, every character
// outside printable ASCII escaped (QuoteJSON), and notes it in pipefall's
// record of what it printed into the agent (package printed).
func (h *hook) say(context string) {
	fmt.Fprintf(h.stdout, `{"hookSpecificOutput": {"hookEventName": "SubagentStart", "additionalContext": %s}}`,
		text.QuoteJSON(context))
	h.said = true
	if err := printed.Note(h.agentID, printed.Print{Kind: logs.HandoverKind, Event: "SubagentStart", Part: h.part, Parts: h.parts}, context); err != nil {
		h.log(err)
	}
}

// fail records what went wrong, and, for a charge's first part, says in one
// line that the handover could not be made. A part of the registration doing
// the work keeps the order for the parts after it: the first part enters it
// before it says so, and any other gives up its place, so the part after it
// goes on at once and says this one is missing.
func (h *hook) fail(err error) {
	h.log(err)
	if h.key != "" && !h.entered {
		if h.part > 1 {
			if err := parts.ShutOut(h.folder, h.key, h.part); err != nil {
				h.log(err)
			}
			return
		}
		if err := parts.Enter(h.folder, h.key, 1); err != nil {
			h.log(err)
			if errors.Is(err, parts.ErrShutOut) {
				return // part 2 has said that this one is missing
			}
		}
		h.entered = true
	}
	if h.isCharge && h.part == 1 && !h.said {
		h.say("[pipefall: your charge's handover could not be made; the reason is in pipefall's errors.log. " +
			"Tell the session that started you.]")
	}
}

// log appends an entry to errors.log: in the project's folder of renderings
// once it is known, else in pipefall's data folder.
func (h *hook) log(err error) {
	folder := h.folder
	if folder == "" && h.projectFolder != "" {
		folder, _ = carry.Renderings(h.projectFolder, carry.DataRoot(""))
	}
	if folder == "" {
		folder = carry.DataRoot("")
		os.MkdirAll(folder, 0o755)
	}
	entry := fmt.Sprintf("%s part %d, %s\n%v\n\n", h.agentID, h.part, time.Now().UTC().Format(time.RFC3339), err)
	f, openErr := os.OpenFile(filepath.Join(folder, "errors.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if openErr != nil {
		return
	}
	defer f.Close()
	f.WriteString(entry)
}
