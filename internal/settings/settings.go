// Package settings writes pipefall's hook entries into a Claude Code
// settings file, and takes them out, changing nothing else: every other key,
// entry, space and line ending stays as it was. Its own entries are the ones
// whose command runs one of its binaries.
package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/hooks"
	"github.com/elijahmontenegro/pipefall/internal/jsonedit"
)

// Keep is how many backups are kept.
const Keep = 10

// beforeRename runs between writing the new file and putting it in place.
// Tests change it.
var beforeRename = func(path string) {}

// Made is what pipefall created in a settings file: the file itself, its
// "hooks" object, and event lists in that object. Taking pipefall's entries
// out removes these too, each only when nothing else is left in it, and
// nothing a person made, even when it is empty.
type Made struct {
	File   bool     `json:"file,omitempty"`
	Hooks  bool     `json:"hooks,omitempty"`
	Events []string `json:"events,omitempty"`
}

// Merge is what m and o created, together.
func (m Made) Merge(o Made) Made {
	out := Made{File: m.File || o.File, Hooks: m.Hooks || o.Hooks}
	for _, e := range append(append([]string{}, m.Events...), o.Events...) {
		if !contains(out.Events, e) {
			out.Events = append(out.Events, e)
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Update makes pipefall's entries in the settings file at path exactly want,
// or none when want is nil, and reports whether it changed the file.
//   - Putting entries in, it says what it created (made is ignored).
//   - Taking them out, made says what pipefall created before: those of them
//     left empty go too, the file included, which then goes without a backup,
//     as nothing of the person's was in it.
//
// It reads the file again just before putting the new one in place, and
// starts over if it changed meanwhile; it keeps the file as it was in
// backups; and it checks what it wrote.
func Update(path string, want *hooks.Events, mine func(string) bool, backups string, made Made) (bool, Made, error) {
	for attempt := 0; attempt < 8; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt*20) * time.Millisecond)
		}
		orig, err := os.ReadFile(path)
		missing := errors.Is(err, fs.ErrNotExist)
		if err != nil && !missing {
			return false, Made{}, err
		}
		if missing && want == nil {
			return false, Made{}, nil
		}
		if !missing && want != nil && Check(orig, want, mine) == nil {
			return false, Made{}, nil // already as wanted, wherever the entries sit
		}
		next, created, err := Rewrite(orig, want, mine, made)
		if err != nil {
			return false, Made{}, fmt.Errorf("%s: %v", path, err)
		}
		created.File = missing
		if !missing && bytes.Equal(next, orig) {
			return false, Made{}, nil
		}
		if err := Check(next, want, mine); err != nil {
			return false, Made{}, fmt.Errorf("%s: what pipefall would write is wrong: %v", path, err)
		}
		if want == nil && made.File && emptyObject(next) {
			beforeRename(path)
			if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, orig) {
				continue // it changed: start over from what is there now
			}
			if err := os.Remove(path); err != nil {
				return false, Made{}, err
			}
			return true, Made{}, nil
		}
		if !missing {
			if err := backup(path, orig, backups); err != nil {
				return false, Made{}, err
			}
		}
		mode := fs.FileMode(0o644)
		if info, err := os.Stat(path); err == nil {
			mode = info.Mode().Perm()
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return false, Made{}, err
		}
		staging := path + ".pipefall-" + strconv.Itoa(os.Getpid()) + ".tmp"
		if err := os.WriteFile(staging, next, mode); err != nil {
			return false, Made{}, err
		}
		beforeRename(path)
		now, err := os.ReadFile(path)
		if missing && err == nil || !missing && (err != nil || !bytes.Equal(now, orig)) {
			os.Remove(staging) // it changed: start over from what is there now
			continue
		}
		if err := rename(staging, path); err != nil {
			os.Remove(staging)
			return false, Made{}, err
		}
		after, err := os.ReadFile(path)
		if err != nil {
			return false, Made{}, err
		}
		if !bytes.Equal(after, next) && Check(after, want, mine) != nil {
			continue // written over at once: again
		}
		if want == nil {
			created = Made{}
		}
		return true, created, nil
	}
	return false, Made{}, fmt.Errorf("%s kept changing while pipefall wrote it", path)
}

// rename puts a file in place, trying again while another program holds the
// target open, as Windows refuses then.
func rename(from, to string) error {
	var err error
	for i := 0; i < 20; i++ {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	return err
}

// backup keeps a copy of the file as it was, as pipefall.<name>.<time>, and
// the newest Keep such copies; nothing else in the folder.
func backup(path string, data []byte, folder string) error {
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	prefix := "pipefall." + filepath.Base(path) + "."
	name := prefix + time.Now().UTC().Format("20060102T150405.000000000Z")
	if err := os.WriteFile(filepath.Join(folder, name), data, 0o600); err != nil {
		return err
	}
	old, _ := filepath.Glob(filepath.Join(folder, prefix+"*"))
	sort.Strings(old)
	for len(old) > Keep {
		os.Remove(old[0])
		old = old[1:]
	}
	return nil
}

// Rewrite is the document with pipefall's entries taken out and want put
// in, and what putting them in created. Each of its groups goes at the end
// of its event's list. With want nil, what made names and is left empty
// goes too.
func Rewrite(doc []byte, want *hooks.Events, mine func(string) bool, made Made) ([]byte, Made, error) {
	var created Made
	if len(bytes.TrimSpace(doc)) == 0 {
		if want == nil {
			return doc, created, nil
		}
		doc = []byte("{}\n")
	}
	root, err := jsonedit.Parse(doc)
	if err != nil {
		return nil, created, err
	}
	if root.Kind != jsonedit.Object {
		return nil, created, errors.New("the settings are not a JSON object")
	}
	reparse := func(edits []jsonedit.Edit) error {
		if len(edits) == 0 {
			return nil
		}
		if doc, err = jsonedit.Apply(doc, edits); err != nil {
			return err
		}
		root, err = jsonedit.Parse(doc)
		return err
	}
	if err := reparse(removal(doc, root, mine)); err != nil {
		return nil, created, err
	}
	if want == nil {
		if err := reparse(emptied(doc, root, made)); err != nil {
			return nil, created, err
		}
		return doc, created, nil
	}
	style := jsonedit.StyleOf(doc, root)
	events := list(*want)
	hooksValue := root.Get("hooks")
	var edits []jsonedit.Edit
	switch {
	case hooksValue == nil:
		indent := itemIndent(doc, root, style)
		edits = append(edits, jsonedit.Append(doc, root, []string{`"hooks": ` + layoutEvents(events, indent, style)}, style))
		created.Hooks = true
		for _, e := range events {
			created.Events = append(created.Events, e.name)
		}
	case hooksValue.Kind != jsonedit.Object:
		return nil, created, errors.New(`"hooks" is not an object`)
	default:
		var missing []string
		indent := itemIndent(doc, hooksValue, style)
		for _, e := range events {
			groups := hooksValue.Get(e.name)
			if groups == nil {
				missing = append(missing, quote(e.name)+": "+layoutGroups(e.groups, indent, style))
				created.Events = append(created.Events, e.name)
				continue
			}
			if groups.Kind != jsonedit.Array {
				return nil, created, fmt.Errorf("hooks.%s is not a list", e.name)
			}
			inner := itemIndent(doc, groups, style)
			var items []string
			for _, g := range e.groups {
				items = append(items, layoutGroup(g, inner, style))
			}
			edits = append(edits, jsonedit.Append(doc, groups, items, style))
		}
		if len(missing) > 0 {
			edits = append(edits, jsonedit.Append(doc, hooksValue, missing, style))
		}
	}
	doc, err = jsonedit.Apply(doc, edits)
	return doc, created, err
}

// emptied is the edits that take out what pipefall made and left empty: its
// event lists, then its "hooks" object.
func emptied(doc []byte, root *jsonedit.Value, made Made) []jsonedit.Edit {
	hooksValue := root.Get("hooks")
	if hooksValue == nil || hooksValue.Kind != jsonedit.Object {
		return nil
	}
	drop := map[int]bool{}
	for i, member := range hooksValue.Members {
		if contains(made.Events, member.Key) && member.Value.Kind == jsonedit.Array && len(member.Value.Elems) == 0 {
			drop[i] = true
		}
	}
	if made.Hooks && len(drop) == len(hooksValue.Members) {
		for i := len(root.Members) - 1; i >= 0; i-- {
			if root.Members[i].Value == hooksValue {
				return jsonedit.Remove(doc, root, map[int]bool{i: true})
			}
		}
	}
	return jsonedit.Remove(doc, hooksValue, drop)
}

// emptyObject reports whether a document is an object with nothing in it.
func emptyObject(doc []byte) bool {
	root, err := jsonedit.Parse(doc)
	return err == nil && root.Kind == jsonedit.Object && len(root.Members) == 0
}

// removal is the edits that take pipefall's entries out: a group of only
// its entries goes whole. The lists and objects that held them stay, for
// emptied to judge.
func removal(doc []byte, root *jsonedit.Value, mine func(string) bool) []jsonedit.Edit {
	hooksValue := root.Get("hooks")
	if hooksValue == nil || hooksValue.Kind != jsonedit.Object {
		return nil
	}
	var edits []jsonedit.Edit
	for _, member := range hooksValue.Members {
		groups := member.Value
		if groups.Kind != jsonedit.Array {
			continue
		}
		dropGroups := map[int]bool{}
		var inner []jsonedit.Edit
		for gi, group := range groups.Elems {
			entries := group.Get("hooks")
			if entries == nil || entries.Kind != jsonedit.Array {
				continue
			}
			drop := map[int]bool{}
			for hi, entry := range entries.Elems {
				if command := entry.Get("command"); command != nil && command.Kind == jsonedit.String && mine(command.Text) {
					drop[hi] = true
				}
			}
			switch {
			case len(drop) == 0:
			case len(drop) == len(entries.Elems):
				dropGroups[gi] = true
			default:
				inner = append(inner, jsonedit.Remove(doc, entries, drop)...)
			}
		}
		edits = append(edits, inner...)
		edits = append(edits, jsonedit.Remove(doc, groups, dropGroups)...)
	}
	return edits
}

// Check reports whether pipefall's entries in a document are exactly want.
func Check(doc []byte, want *hooks.Events, mine func(string) bool) error {
	root, err := jsonedit.Parse(doc)
	if err != nil {
		return err
	}
	var got []event
	if hooksValue := root.Get("hooks"); hooksValue != nil && hooksValue.Kind == jsonedit.Object {
		for _, member := range hooksValue.Members {
			if member.Value.Kind != jsonedit.Array {
				continue
			}
			var groups []hooks.Group
			for _, group := range member.Value.Elems {
				var g hooks.Group
				if err := json.Unmarshal(doc[group.Start:group.End], &g); err != nil {
					continue
				}
				var ours []hooks.Hook
				for _, h := range g.Hooks {
					if mine(h.Command) {
						ours = append(ours, h)
					}
				}
				if len(ours) > 0 {
					groups = append(groups, hooks.Group{Matcher: g.Matcher, Hooks: ours})
				}
			}
			if len(groups) > 0 {
				got = append(got, event{member.Key, groups})
			}
		}
	}
	var wanted []event
	if want != nil {
		wanted = list(*want)
	}
	sort.SliceStable(got, func(i, j int) bool { return order(got[i].name) < order(got[j].name) })
	a, _ := json.Marshal(eventsJSON(got))
	b, _ := json.Marshal(eventsJSON(wanted))
	if !bytes.Equal(a, b) {
		return fmt.Errorf("pipefall's entries are %s, not %s", abbreviate(a), abbreviate(b))
	}
	return nil
}

func abbreviate(b []byte) string {
	if len(b) > 300 {
		return string(b[:300]) + "..."
	}
	return string(b)
}

// event is one event's groups, in the order the settings keep them.
type event struct {
	name   string
	groups []hooks.Group
}

func eventsJSON(events []event) []any {
	var out []any
	for _, e := range events {
		out = append(out, []any{e.name, e.groups})
	}
	return out
}

var names = []string{"SubagentStart", "SessionStart", "PreCompact"}

func order(name string) int {
	for i, n := range names {
		if n == name {
			return i
		}
	}
	return len(names)
}

// list is the events of e that have groups, in the order hooks.json has
// them.
func list(e hooks.Events) []event {
	var out []event
	for _, x := range []event{{"SubagentStart", e.SubagentStart}, {"SessionStart", e.SessionStart}, {"PreCompact", e.PreCompact}} {
		if len(x.groups) > 0 {
			out = append(out, x)
		}
	}
	return out
}

// itemIndent is the indentation of a container's items: as its first item
// has it, else one step in from the container's line.
func itemIndent(doc []byte, container *jsonedit.Value, style jsonedit.Style) string {
	first := -1
	switch container.Kind {
	case jsonedit.Array:
		if len(container.Elems) > 0 {
			first = container.Elems[0].Start
		}
	case jsonedit.Object:
		if len(container.Members) > 0 {
			first = container.Members[0].KeyStart
		}
	}
	if first >= 0 {
		gap := string(doc[container.Start+1 : first])
		if i := strings.LastIndexByte(gap, '\n'); i >= 0 {
			return gap[i+1:]
		}
		return ""
	}
	return jsonedit.LineIndent(doc, container.Start) + style.Indent
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func compact(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // fixed types: never
	}
	return string(b)
}

// layoutEvents lays out a hooks object whose opening brace is on a line
// indented by indent.
func layoutEvents(events []event, indent string, style jsonedit.Style) string {
	if style.Newline == "" {
		var members []string
		for _, e := range events {
			members = append(members, quote(e.name)+": "+layoutGroups(e.groups, "", style))
		}
		return "{" + strings.Join(members, ", ") + "}"
	}
	inner := indent + style.Indent
	var members []string
	for _, e := range events {
		members = append(members, inner+quote(e.name)+": "+layoutGroups(e.groups, inner, style))
	}
	return "{" + style.Newline + strings.Join(members, ","+style.Newline) + style.Newline + indent + "}"
}

// layoutGroups lays out a list of groups whose opening bracket is on a line
// indented by indent.
func layoutGroups(groups []hooks.Group, indent string, style jsonedit.Style) string {
	if style.Newline == "" {
		return compact(groups)
	}
	inner := indent + style.Indent
	var items []string
	for _, g := range groups {
		items = append(items, inner+layoutGroup(g, inner, style))
	}
	return "[" + style.Newline + strings.Join(items, ","+style.Newline) + style.Newline + indent + "]"
}

// layoutGroup lays out one group starting on a line indented by indent, its
// entries one to a line.
func layoutGroup(g hooks.Group, indent string, style jsonedit.Style) string {
	if style.Newline == "" {
		return compact(g)
	}
	nl, in1 := style.Newline, indent+style.Indent
	in2 := in1 + style.Indent
	var b strings.Builder
	b.WriteString("{" + nl)
	if g.Matcher != "" {
		b.WriteString(in1 + `"matcher": ` + quote(g.Matcher) + "," + nl)
	}
	b.WriteString(in1 + `"hooks": [` + nl)
	for i, h := range g.Hooks {
		b.WriteString(in2 + compact(h))
		if i < len(g.Hooks)-1 {
			b.WriteString(",")
		}
		b.WriteString(nl)
	}
	b.WriteString(in1 + "]" + nl + indent + "}")
	return b.String()
}
