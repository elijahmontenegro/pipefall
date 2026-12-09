package logs

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/elijahmontenegro/pipefall/internal/ordered"
	"github.com/elijahmontenegro/pipefall/internal/parts"
)

// What pipefall's hooks put into a session is known by the hook that put it
// there, as Claude Code records it, never by what it says: a transcript says
// nothing about itself, and a person may paste one. Handovers made before
// labels were dropped are known by their labels too (olderLabel), so the
// chain of handovers still runs through them. Before a hooks' added
// context (the hook_additional_context attachment, whose items Claude Code
// joins into the model's input), it writes a hook_success record for each
// hook that printed: the hook's event, its name, its command with the
// command's arguments, and what it printed. An item is pipefall's when the
// hook that printed it ran pipefall's handover or its restore.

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
		return h.added(a)
	}
	return Insertion{}, false
}

// added reads a hooks' added context: its items, each matched to the hook
// that printed it, among those of its event since the last.
func (h *Hooks) added(a ordered.Value) (Insertion, bool) {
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
	used := make([]bool, len(mine))
	waiting := 0 // other hooks' texts since one of pipefall's
	for _, item := range contextTexts(a.Get("content")) {
		in.All = append(in.All, item)
		kind, part := "", 0
		for i, r := range mine {
			if !used[i] && r.context == item {
				used[i] = true
				kind, part = HookKind(r.command), HookPart(r.command)
				break
			}
		}
		// A handover made before pipefall dropped labels is known by its
		// label, whatever hook printed it, and whether or not the log
		// records the hook at all.
		if kind == "" {
			first, _, _ := strings.Cut(item, "\n")
			if k, ok := olderLabel(first); ok {
				kind, part = HandoverKind, k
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
