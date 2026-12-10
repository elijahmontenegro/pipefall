package logs

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/elijahmontenegro/pipefall/internal/ordered"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/printed"
)

// What pipefall's hooks put into a session is known by where it came from,
// never by a person's words: a person may paste a transcript. Before a
// hooks' added context (the hook_additional_context attachment, whose items
// Claude Code joins into the model's input), Claude Code writes a
// hook_success record for each hook that printed: the hook's event, its
// name, what it printed, and its command with the command's arguments, or,
// in some interactive sessions since 2.1.330, only "command hook N". So an
// item is pipefall's, in this order of evidence:
//
//   - when pipefall's own record (package printed) says one of its parts
//     printed that exact text into this agent or session, for this event;
//   - else when the hook that printed it ran pipefall's handover or restore;
//   - else, for a handover made before labels were dropped, by its label
//     (olderLabel), whatever printed it, so the chain of handovers still
//     runs through them;
//   - else, only where Claude Code did not record the command (a label, or
//     no record at all), by how pipefall's texts open: an older restore's
//     label, the restore's late and failed lines, or the transcript's
//     preamble, the items after which continue it. This is for insertions
//     older than pipefall's record, or whose record was pruned.
//
// A text whose hook Claude Code recorded as another program is never
// pipefall's, whatever it says, unless pipefall's record names it.

// The kinds of what pipefall puts into a session.
const (
	HandoverKind = "handover"
	RestoreKind  = "restore"
)

// HookKind is what a hook's command, as Claude Code records it, runs of
// pipefall's: HandoverKind, RestoreKind, or "" for anything else. The program is
// pipefall (pipefall.exe, the plugin's launcher, a release's
// pipefall-<system>-<machine>) and its first argument names the hook; an
// earlier pipefall ran hooks/handover.py.
func HookKind(command string) string {
	fields := strings.Fields(command)
	for i, field := range fields {
		base := strings.Trim(field, `"'`)
		if k := strings.LastIndexAny(base, `/\`); k >= 0 {
			base = base[k+1:]
		}
		if base == "handover.py" && strings.Contains(strings.ReplaceAll(field, `\`, "/"), "hooks/handover.py") {
			return HandoverKind
		}
		name := strings.TrimSuffix(base, ".exe")
		if (name == "pipefall" || strings.HasPrefix(name, "pipefall-")) && i+1 < len(fields) {
			switch fields[i+1] {
			case HandoverKind:
				return HandoverKind
			case RestoreKind:
				return RestoreKind
			}
		}
	}
	return ""
}

// HookPart is the part a hook's command names (--part K), or 0.
func HookPart(command string) int {
	fields := strings.Fields(command)
	for i, field := range fields {
		value, ok := "", false
		switch {
		case field == "--part" && i+1 < len(fields):
			value, ok = fields[i+1], true
		case strings.HasPrefix(field, "--part="):
			value, ok = strings.TrimPrefix(field, "--part="), true
		}
		if ok {
			if n, err := strconv.Atoi(value); err == nil && n > 0 {
				return n
			}
		}
	}
	return 0
}

// Insertion is what pipefall put into a session with one hooks' added
// context.
type Insertion struct {
	// Hook is the event whose hooks put it in.
	Hook string
	// Kind is HandoverKind or RestoreKind.
	Kind string
	// Items are pipefall's texts, in the order Claude Code put them in, and
	// Parts the part each came from, as its hook's command names it. All
	// are every hook's texts in that block, in order.
	Items []string
	Parts []int
	All   []string
	// Others is how many texts of other hooks went in with them, and
	// Between how many of those went in between two of them, breaking the
	// transcript in the model's input.
	Others, Between int
	// Late and Failed mark a restore's one line said in place of the record:
	// it was not ready in time, or could not be made.
	Late, Failed bool
}

// Text is what the items make together, as Claude Code joins them: the
// transcript. Older handovers and restores labelled each part on its first
// line, so their parts make the transcript with the labels taken out; where
// each piece but the last ended its own line, as pipefall 0.3's did, nothing
// goes between them.
func (in Insertion) Text() string {
	labelled := len(in.Items) > 0
	for _, item := range in.Items {
		first, _, _ := strings.Cut(item, "\n")
		if _, ok := olderLabel(first); !ok && !strings.HasPrefix(first, parts.RestorePrefix+": part ") {
			labelled = false
			break
		}
	}
	if !labelled {
		return parts.Join(in.Items)
	}
	pieces := make([]string, len(in.Items))
	ended := true
	for i, item := range in.Items {
		_, pieces[i], _ = strings.Cut(item, "\n")
		if i < len(in.Items)-1 && !strings.HasSuffix(pieces[i], "\n") {
			ended = false
		}
	}
	if ended {
		return strings.Join(pieces, "")
	}
	return parts.Join(pieces)
}

// olderLabel reads the label an older handover put on each part, before
// pipefall dropped labels: a line that opens "[The transcript of ... before
// you, part K of N]", whatever it named between, as pipefall 0.3's and the
// hooks before pipefall had it. It gives K.
func olderLabel(line string) (int, bool) {
	m := olderLabelPattern.FindStringSubmatch(line)
	if m == nil {
		return 0, false
	}
	part, _ := strconv.Atoi(m[1])
	total, _ := strconv.Atoi(m[2])
	return part, part >= 1 && part <= total
}

var olderLabelPattern = regexp.MustCompile(`^\[The transcript of [^\]\n]{1,200} before you, part (\d{1,6}) of (\d{1,6})\]`)

// Lines is how many lines the transcript the items make holds.
func (in Insertion) Lines() int {
	s := in.Text()
	if s == "" {
		return 0
	}
	n := strings.Count(s, "\n")
	if !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}

// run is a hook that printed, as its hook_success record says.
type run struct {
	event, command, context string
}

// Hooks reads a log's records in order for what pipefall put into it. A
// reader of a log gives it every record (Read), or at least every record
// whose line holds "hook_success" or "hook_additional_context".
type Hooks struct {
	runs []run
	book printed.Book
}

// Read reads the next record. For a hook's record of success it notes what
// the hook printed; for a hooks' added context it gives what pipefall put
// in with it, and ok, when anything.
func (h *Hooks) Read(d ordered.Value) (Insertion, bool) {
	if d.Kind != ordered.Object || d.Get("type").Str() != "attachment" {
		return Insertion{}, false
	}
	a := d.Get("attachment")
	switch a.Get("type").Str() {
	case "hook_success":
		if context, ok := addedContext(a.Get("stdout").Str()); ok {
			h.runs = append(h.runs, run{a.Get("hookEvent").Str(), a.Get("command").Str(), context})
		}
	case "hook_additional_context":
		return h.added(d, a)
	}
	return Insertion{}, false
}

// commandLabel is what some sessions record in place of a hook's command.
var commandLabel = regexp.MustCompile(`^command hook \d+$`)

// opens reports whether a text opens as a transcript pipefall renders: with
// its preamble's first line.
func opens(item string) bool {
	first, _, _ := strings.Cut(item, "\n")
	first = strings.TrimRight(first, "\r")
	for _, head := range PreambleHeads {
		if first == head {
			return true
		}
	}
	return false
}

// olderRestoreLabel reads the label a restore put on each part before labels
// were dropped, "[<RestorePrefix>: part K of N]", and gives K.
func olderRestoreLabel(line string) (int, bool) {
	rest, ok := strings.CutPrefix(line, parts.RestorePrefix+": part ")
	if !ok {
		return 0, false
	}
	k, rest, ok := strings.Cut(rest, " of ")
	if !ok {
		return 0, false
	}
	n, _, ok := strings.Cut(rest, "]")
	part, err1 := strconv.Atoi(k)
	total, err2 := strconv.Atoi(n)
	return part, ok && err1 == nil && err2 == nil && part >= 1 && part <= total
}

// added reads a hooks' added context: its items, each matched to the hook
// that printed it, among those of its event since the last, and to
// pipefall's record of what it printed into the agent or session the
// record d is of.
func (h *Hooks) added(d, a ordered.Value) (Insertion, bool) {
	event := a.Get("hookEvent").Str()
	var mine, rest []run
	for _, r := range h.runs {
		if event == "" || r.event == event {
			mine = append(mine, r)
		} else {
			rest = append(rest, r)
		}
	}
	h.runs = rest
	in := Insertion{Hook: event}
	if in.Hook == "" {
		in.Hook = "SessionStart"
	}
	// The agent or session the record is of, as pipefall's record names it,
	// and the kind pipefall puts in at this event.
	names := []string{d.Get("agentId").Str(), d.Get("sessionId").Str(), d.Get("session_id").Str()}
	ours := map[string]string{"SubagentStart": HandoverKind, "SessionStart": RestoreKind}[in.Hook]
	used := make([]bool, len(mine))
	waiting := 0    // other hooks' texts since one of pipefall's
	opened := false // the insertion was known by its opening: the items after continue it
	last := 0       // the part taken last
	for _, item := range contextTexts(a.Get("content")) {
		in.All = append(in.All, item)
		kind, part := "", 0
		recorded := false // Claude Code recorded the command of the hook that printed it
		for i, r := range mine {
			if !used[i] && r.context == item {
				used[i] = true
				if command := strings.TrimSpace(r.command); command != "" && !commandLabel.MatchString(command) {
					recorded = true
					kind, part = HookKind(command), HookPart(command)
				}
				break
			}
		}
		if p, ok := h.book.Find(names, in.Hook, item); ok && (p.Kind == HandoverKind || p.Kind == RestoreKind) {
			kind, part = p.Kind, p.Part
		}
		// A handover made before pipefall dropped labels is known by its
		// label, whatever hook printed it, and whether or not the log
		// records the hook at all.
		first, _, _ := strings.Cut(item, "\n")
		if kind == "" {
			if k, ok := olderLabel(first); ok {
				kind, part = HandoverKind, k
			}
		}
		byOpening := false
		if kind == "" && !recorded && ours != "" {
			k, labelled := olderRestoreLabel(first)
			switch {
			case ours == RestoreKind && labelled:
				kind, part = RestoreKind, k
			case ours == RestoreKind && (strings.HasPrefix(item, parts.RestoreLate) || strings.HasPrefix(item, parts.RestoreFailed)):
				kind, part = RestoreKind, 1
			case opens(item):
				kind, part, byOpening = ours, 1, true
			case opened && in.Kind == ours:
				kind, part = ours, last+1
			}
		}
		if kind == "" || (in.Kind != "" && kind != in.Kind) {
			in.Others++
			if in.Kind != "" {
				waiting++
			}
			continue
		}
		in.Kind = kind
		in.Between += waiting
		waiting = 0
		last = part
		opened = opened || byOpening
		switch {
		case kind == RestoreKind && strings.HasPrefix(item, parts.RestoreLate):
			in.Late = true
		case kind == RestoreKind && strings.HasPrefix(item, parts.RestoreFailed):
			in.Failed = true
		default:
			in.Items = append(in.Items, item)
			in.Parts = append(in.Parts, part)
		}
	}
	return in, in.Kind != ""
}

// addedContext is the additionalContext a hook printed as JSON, and whether
// it printed one.
func addedContext(stdout string) (string, bool) {
	stdout = strings.TrimSpace(stdout)
	if !strings.HasPrefix(stdout, "{") {
		return "", false
	}
	var out struct {
		Specific struct {
			Context *string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if json.Unmarshal([]byte(stdout), &out) != nil || out.Specific.Context == nil {
		return "", false
	}
	return *out.Specific.Context, true
}
