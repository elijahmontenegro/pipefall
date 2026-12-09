// Package handover is the SubagentStart hook: it puts the previous agent of a
// charge into the next one's context.
//
// Claude Code runs the hook once per part, each hook entry with its own
// --part, when an agent of a charge starts: the entries' matcher names the
// charges (internal/hooks). It acts only for an agent whose definition takes
// a charge here, and only when the agent is new rather than resumed. Then the latest earlier agent of that charge in the project is
// rendered as a transcript, in this process, once however many entries ask,
// and each entry returns its part as additionalContext, labelled, finishing
// only after the part before it, so that Claude Code inserts the parts in
// order before the agent's first word.
//
// What goes in is sized to what the previous agent held when it stopped, as
// its last reply's usage records it, or to 200,000 tokens (parts.Floor) if it
// held less, or its log records no usage: the first piece, which says how to
// read the rest and where the whole record is, then as many of the newest as
// fit in a share of it, a quarter unless the definition's pipefall-share says
// otherwise, and one piece an entry at most. The rendering has the renderer's
// own cap of about 3,000 lines (charge.Lines), as a restore's has.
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
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/health"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/standing"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// The steps a test replaces: the wait for the parts before, the rendering,
// and the search for the previous agent.
var (
	follow      = parts.Follow
	render      = charge.Render
	previousLog = charge.PreviousLog
)

// hook is one part's run.
type hook struct {
	stdout        io.Writer
	part          int
	agentID       string
	isCharge      bool
	projectFolder string
	folder        string
	key           string // the order's key, once this registration does the work
	fits          int    // how many parts go in: the first and the newest that fit the budget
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
	h.part = part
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
	log := previousLog(h.projectFolder, agentType, h.agentID)
	if log == "" {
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
	if h.folder, err = charge.Renderings(h.projectFolder, charge.DataRoot("")); err != nil {
		h.fail(err)
		return
	}
	// One look at the log names the rendering and reads the budget, so every
	// part with the same key fits the same pieces to the same budget.
	info, err := os.Stat(log)
	if err != nil {
		h.fail(err)
		return
	}
	stem := charge.StemOf(log, info, c.Sessions)
	budget := c.Budget(log, info.Size())
	if part == 1 && c.ShareError != "" {
		h.log(fmt.Errorf("%s: %s, so the handover takes the default, %v", c.Definition, c.ShareError, charge.Share))
	}
	// From here a part that fails still keeps the order (fail).
	h.key = stem + "-" + h.agentID
	text, err := render(log, c.Sessions, h.folder)
	if err != nil {
		h.fail(err)
		return
	}
	pieces := parts.Cut(text)
	total := len(pieces)
	whole := filepath.Join(h.folder, stem+".md")
	h.fits = budget.Count(pieces, count, whole)
	number := parts.Piece(part, total, h.fits)
	if number == 0 {
		return
	}
	context := parts.Label(number, total)
	if part == 1 && h.fits < total {
		context += parts.Note(total, h.fits, whole)
		note := fmt.Sprintf("%s: %d parts, %d fit\n", filepath.Base(log), total, h.fits)
		if err := os.WriteFile(filepath.Join(h.folder, "did-not-fit.txt"), []byte(note), 0o644); err != nil {
			h.log(err)
		}
	}
	if err := parts.Enter(h.folder, h.key, part); err != nil {
		if errors.Is(err, parts.ErrShutOut) {
			h.log(err) // the part after this one says this one is missing
			return
		}
		h.fail(err)
		return
	}
	h.entered = true
	if missing := follow(h.folder, h.key, part); len(missing) > 0 {
		context += missingNote(missing, total, h.fits, whole)
		h.log(fmt.Errorf("parts before this one are missing: %v", missing))
	}
	context += "\n" + pieces[number-1]
	if part == h.fits {
		parts.FinishLast(h.folder, h.key, part)
	}
	parts.Said(h.folder, h.key, part)
	h.say(context)
}

// missingNote is what a part's label adds when parts before it are missing
// (entries, as hook entries count them).
func missingNote(entries []int, total, count int, whole string) string {
	var names []string
	for _, entry := range slices.Sorted(slices.Values(entries)) {
		names = append(names, strconv.Itoa(parts.Piece(entry, total, count)))
	}
	what := "Part " + names[0] + ", before this one, is missing: pipefall could not put it in."
	if len(names) > 1 {
		what = "Parts " + strings.Join(names, ", ") + ", before this one, are missing: pipefall could not put them in."
	}
	return " [" + what + " The whole handover is in " + whole + ". Tell the session that started you.]"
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
// outside printable ASCII escaped (QuoteJSON).
func (h *hook) say(context string) {
	fmt.Fprintf(h.stdout, `{"hookSpecificOutput": {"hookEventName": "SubagentStart", "additionalContext": %s}}`,
		text.QuoteJSON(context))
	h.said = true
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
		folder, _ = charge.Renderings(h.projectFolder, charge.DataRoot(""))
	}
	if folder == "" {
		folder = charge.DataRoot("")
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
