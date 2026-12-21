package register

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/hooks"
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/release"
	"github.com/elijahmontenegro/pipefall/internal/settings"
	"github.com/elijahmontenegro/pipefall/internal/standing"
)

// The charges pipefall's SubagentStart entries fire for.
//
// The entries are in the user's settings, which reach every project, so they
// name every charge pipefall knows of: the person's own, in their folder of
// definitions, and each project's that a session has started in. A name that
// is a charge in one project fires in all of them; where it isn't one, the
// part finds no charge and exits at once.
//
// A charge whose name the entries don't hold yet loses nothing at its first
// agent's start: that agent has no agent of the charge before it, so there is
// nothing to hand over (charge.LineageOf holds none that has ended). A type
// whose agents ran before it was made a charge has some, and its next start
// needs the name. Claude Code takes up a new definition, and changed entries,
// within the session; the entries are brought up to date at every session's
// start, and by `pipefall next`, which the skill has Claude run before it
// starts an agent of a charge, so a charge made in the middle of a session has
// its name in them before its next agent starts. An install or an update
// looks at every project Claude Code lists, so that a charge defined before
// pipefall's program was, or before this version kept a record of charges, is
// named from the start.

// chargesFile is pipefall's record of each project's charges.
func chargesFile() string { return filepath.Join(own.State(), "charges.json") }

// chargeRecord is that record: the charges each project's definitions mark,
// by the project's folder.
type chargeRecord struct {
	Projects map[string][]string `json:"projects"`
}

// installLock is the lock that the settings entries, the own copy's record and
// the record of charges are changed under.
func installLock() string { return filepath.Join(own.Dir(), "install.lock") }

// scanCharges records the charges project's definitions mark (none when
// project is ""), looks again at every project recorded before, and gives the
// names of every charge there is, the person's own with them, sorted. A
// project whose definitions mark none now leaves the record, as does one that
// is gone. everywhere looks at every project Claude Code lists too: an install
// or an update does, so that its entries name the charges of projects no
// session of this version has started in yet. The caller holds the install
// lock.
func scanCharges(project string, everywhere bool) []string {
	var before chargeRecord
	data, _ := os.ReadFile(chargesFile())
	json.Unmarshal(data, &before)
	now := chargeRecord{Projects: map[string][]string{}}
	look := func(p string) {
		if names := charge.Marked(charge.ProjectDefinitions(p)); len(names) > 0 {
			now.Projects[p] = names
		}
	}
	for p := range before.Projects {
		look(p)
	}
	if everywhere {
		for _, p := range claude.Projects() {
			look(p)
		}
	}
	if project != "" {
		look(filepath.Clean(project))
	}
	names := charge.Marked(charge.PersonsDefinitions())
	for _, n := range now.Projects {
		names = append(names, n...)
	}
	if after, _ := json.MarshalIndent(now, "", "  "); !bytes.Equal(after, mustJSON(before)) {
		writeWhole(chargesFile(), append(after, '\n'))
	}
	return slices.Compact(slices.Sorted(slices.Values(names)))
}

func mustJSON(r chargeRecord) []byte {
	if r.Projects == nil {
		r.Projects = map[string][]string{}
	}
	data, _ := json.MarshalIndent(r, "", "  ")
	return data
}

// writeWhole puts a file in place whole, by way of a staging file.
func writeWhole(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	staging := path + ".writing-" + strconv.Itoa(os.Getpid())
	if err := os.WriteFile(staging, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(staging, path); err != nil {
		os.Remove(staging)
		return err
	}
	return nil
}

// entries is what pipefall's settings entries are for the own copy as its
// record has it, firing for these charges: those of its version, and while
// that version is on trial, the upkeep entry running the version before.
func entries(rec own.Record, charges []string) hooks.Events {
	command := own.Command(own.Binary(rec.Version))
	if rec.OnTrial != nil && rec.Previous != "" {
		return hooks.Watched(command, own.Command(own.Binary(rec.Previous)), charges)
	}
	return hooks.For(command, charges)
}

// Refresh brings pipefall's settings entries up to date with the charges
// there are, at a session's start and before an agent of a charge starts. It
// records the charges project's definitions mark; then, when this binary is
// the version the entries run, which knows how they are laid out, it writes
// the entries again if they aren't what that version and every charge's name
// make. Nothing is written when they are, and nothing at all before
// pipefall's program is installed: its install looks at every project.
func Refresh(project string) error {
	if _, err := os.Stat(own.Dir()); err != nil {
		return nil
	}
	unlock, err := standing.Lock(installLock())
	if err != nil {
		return err
	}
	defer unlock()
	names := scanCharges(project, false)
	rec, ok := own.Read()
	if !ok || rec.Version != release.Version {
		return nil
	}
	want := entries(rec, names)
	changed, created, err := settings.Update(own.Settings(), &want, own.Mine, own.Backups(), settings.Made{})
	if err != nil || !changed {
		return err
	}
	rec.Made.Settings = own.SettingsMade(settings.Made(rec.Made.Settings).Merge(created))
	return own.Write(rec)
}

// Entries is what pipefall has in the user's settings: how many entries, by
// event, and the charges its SubagentStart entries fire for.
type Entries struct {
	Count   map[string]int
	Total   int
	Charges []string
	// Every says a SubagentStart entry of pipefall's fires for every agent,
	// as an earlier version's did.
	Every bool
}

// ReadEntries reads pipefall's entries in the user's settings.
func ReadEntries() Entries {
	e := Entries{Count: map[string]int{}}
	data, err := os.ReadFile(own.Settings())
	if err != nil {
		return e
	}
	var file struct {
		Hooks map[string][]hooks.Group `json:"hooks"`
	}
	json.Unmarshal(data, &file)
	for event, groups := range file.Hooks {
		for _, g := range groups {
			mine := 0
			for _, h := range g.Hooks {
				if own.Mine(h.Command) {
					mine++
				}
			}
			e.Count[event] += mine
			e.Total += mine
			if event != "SubagentStart" || mine == 0 {
				continue
			}
			if names, ok := hooks.Named(g.Matcher); ok {
				e.Charges = append(e.Charges, names...)
			} else {
				e.Every = true
			}
		}
	}
	e.Charges = slices.Compact(slices.Sorted(slices.Values(e.Charges)))
	return e
}

// Want is the entries pipefall would keep in the user's settings now, firing
// for these charges, and whether its program is installed to run them.
func Want(charges []string) (hooks.Events, bool) {
	rec, ok := own.Read()
	if !ok {
		return hooks.Events{}, false
	}
	return entries(rec, charges), true
}

// KnownCharges is every charge pipefall would name now, for project, without
// recording anything: the person's own, project's, and those of the projects
// recorded.
func KnownCharges(project string) []string {
	var rec chargeRecord
	data, _ := os.ReadFile(chargesFile())
	json.Unmarshal(data, &rec)
	names := charge.Marked(charge.PersonsDefinitions())
	if project != "" {
		names = append(names, charge.Marked(charge.ProjectDefinitions(project))...)
	}
	for p := range rec.Projects {
		names = append(names, charge.Marked(charge.ProjectDefinitions(p))...)
	}
	return slices.Compact(slices.Sorted(slices.Values(names)))
}
