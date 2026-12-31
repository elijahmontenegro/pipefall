package register

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/health"
	"github.com/elijahmontenegro/pipefall/internal/hooks"
	"github.com/elijahmontenegro/pipefall/internal/missing"
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/release"
	"github.com/elijahmontenegro/pipefall/internal/standing"
	"github.com/elijahmontenegro/pipefall/internal/text"
	"github.com/elijahmontenegro/pipefall/internal/update"
)

// Upkeep is the SessionStart hook at a session's start, the plugin's one
// entry and one of the own copy's, and returns its exit status: always 0.
//   - Either way, it records the charges the session's project defines, and
//     brings the settings entries' list of charges up to date (Refresh).
//   - Run by the plugin, it installs or refreshes the own copy from the
//     plugin's binary, never over a newer one.
//   - Run by the own copy, it removes pipefall when the plugin is uninstalled
//     and pipefall wasn't installed directly, stands down where the plugin is
//     off, and puts back the skills' missing files: the transcript skill's
//     only where its folder is free or pipefall's. It judges a version on
//     trial when it is the version before (watch), removes the binaries of
//     versions no longer needed, and once a day starts the update check,
//     detached, so the session waits for nothing (package update).
//   - Either way, where the skill can't be seen, one of them tells Claude in
//     one line where the same text is; and where a handover or a restore went
//     in with parts missing, as Claude Code recorded it, one of them tells
//     the person in one line (package missing).
func Upkeep(stdin io.Reader, stdout io.Writer) (status int) {
	defer func() {
		if v := recover(); v != nil {
			err := fmt.Errorf("panic: %v\n%s", v, debug.Stack())
			health.Fault(err)
			note("upkeep", err)
		}
	}()
	var in struct {
		Event   string `json:"hook_event_name"`
		Session string `json:"session_id"`
		Cwd     string `json:"cwd"`
	}
	data, _ := io.ReadAll(stdin)
	json.Unmarshal(data, &in)
	if in.Event != "" && in.Event != "SessionStart" {
		return 0
	}
	project := os.Getenv("CLAUDE_PROJECT_DIR")
	if project == "" {
		project = in.Cwd
	}
	records := standing.Read(project)
	var skillsErr error
	if own.IsOwn() {
		rec, _ := own.Read()
		if !records.Installed && rec.Plugin && !rec.Direct && !rec.Inline {
			if err := Uninstall(); err != nil {
				note("upkeep", err)
			}
			return 0
		}
		if records.Off() != "" {
			return 0
		}
		rec = watch(rec)
		if err := Refresh(project); err != nil {
			note("upkeep: the charges", err)
		}
		if rec.Version == release.Version && len(records.SkillsLocked) == 0 {
			if chargeSkill.missing() {
				var made []string
				made, skillsErr = chargeSkill.install()
				noteMade(made)
			}
			// The transcript skill goes in once its name is free.
			if transcriptSkill.missing() {
				made, err := transcriptSkill.install()
				noteMade(made)
				if err != nil {
					note("upkeep: the transcript skill", err)
				}
			}
		}
		prune()
		own.ClearAsides(own.Asides()...)
		if update.Due(project) {
			if err := update.StartCheck(own.Self(), project); err != nil {
				update.WriteLast("the update check couldn't start: "+err.Error(), true)
			}
		}
	} else {
		how := ByPlugin
		if data := filepath.Base(filepath.Clean(os.Getenv("CLAUDE_PLUGIN_DATA"))); strings.HasSuffix(data, "-inline") {
			how = ByPluginDir // Claude Code's data folder for a plugin loaded from a folder
		}
		res, err := Install(own.Self(), release.Version, how, false)
		if err != nil {
			note("upkeep", err)
		}
		// After the install, which makes pipefall's folder: the lock is there.
		if err := Refresh(project); err != nil {
			note("upkeep: the charges", err)
		}
		skillsErr = res.SkillsError
	}
	standing.PruneClaims()

	var why []string
	why = append(why, records.SkillsLocked...)
	why = append(why, records.SkillHidden...)
	if skillsErr != nil {
		why = append(why, "it couldn't be written: "+skillsErr.Error())
	}
	// Two may run at this start, the plugin's program and the installed one, and one of
	// them says each thing. The checks have a claim of their own: a program too old for a
	// note leaves it to the other, whatever else it says.
	takes := func(what string) bool {
		if in.Session == "" {
			return false
		}
		mine, err := standing.Claim(what+"-"+in.Session, 30*time.Second)
		return err == nil && mine
	}
	var said []string
	if missing.Pending() && takes("checks") {
		found, joinChanged := missing.Check(time.Now())
		var tell []string
		for _, line := range []string{missing.Line(found), joinChanged} {
			if line != "" {
				tell = append(tell, line)
			}
		}
		if len(tell) > 0 {
			said = append(said, `"systemMessage": `+text.QuoteJSON(strings.Join(tell, " ")))
		}
	}
	if len(why) > 0 && takes("upkeep") {
		line := fmt.Sprintf("[pipefall: its skill isn't available here (%s); the same text is at %s. "+
			"Read it before starting or checking an agent of a charge.]",
			strings.Join(why, "; "), filepath.Join(own.SkillText(), "SKILL.md"))
		said = append(said, `"hookSpecificOutput": {"hookEventName": "SessionStart", "additionalContext": `+text.QuoteJSON(line)+`}`)
	}
	if len(said) > 0 {
		fmt.Fprintf(stdout, "{%s}", strings.Join(said, ", "))
	}
	return 0
}

// prune removes the programs of versions no longer needed, as the record says. An
// install puts a version's program in its place before it writes the record, and both
// under one lock. So the record is read under that lock too, and where it can't be
// read nothing goes. Up to 0.6.0 it was read beforehand, and a record that couldn't be
// read was taken for none: the version in use lost its program when sessions started
// together while it was on trial, and whenever the plugin brought a new version.
func prune() {
	unlock, err := standing.Lock(installLock())
	if err != nil {
		return // the next start's upkeep does it
	}
	defer unlock()
	if rec, ok := own.Read(); ok {
		update.Prune(rec.Version, rec.Previous, release.Version)
	}
}

// watch judges the version on trial, when this binary is the version before
// it, which the upkeep entry runs during the trial: proven, the new version
// takes the upkeep entry too; failed, this version takes everything back,
// and the other is noted as bad. It returns the record as it then stands.
func watch(rec own.Record) own.Record {
	if rec.OnTrial == nil || rec.Previous != release.Version || rec.Version == release.Version {
		return rec
	}
	unlock, ok := update.Watching()
	if !ok {
		return rec // another session's upkeep is judging it
	}
	defer unlock()
	if now, ok := own.Read(); !ok || now.OnTrial == nil || now.Version != rec.Version {
		return now
	}
	verdict, why := health.Judge(rec.Version, *rec.OnTrial, time.Now())
	switch verdict {
	case health.Failed:
		if err := Switch(own.Self(), release.Version, "", rec.Version, why); err != nil {
			update.WriteLast("switching back from "+rec.Version+" failed: "+err.Error(), true)
		} else {
			update.WriteLast("switched back from "+rec.Version+" to "+release.Version+": "+why, true)
		}
	case health.Proven:
		if err := update.RunSwitch(own.Binary(rec.Version)); err != nil {
			update.WriteLast(rec.Version+" has proven itself, but handing over to it failed: "+err.Error(), true)
		} else {
			update.WriteLast(rec.Version+" has proven itself: "+why, false)
		}
	}
	now, _ := own.Read()
	return now
}

// noteMade adds folders pipefall made to its record.
func noteMade(dirs []string) {
	if len(dirs) == 0 {
		return
	}
	unlock, err := standing.Lock(installLock())
	if err != nil {
		note("upkeep", err)
		return
	}
	defer unlock()
	if rec, ok := own.Read(); ok {
		rec.Made.AddFolders(dirs...)
		if err := own.Write(rec); err != nil {
			note("upkeep", err)
		}
	}
}

// note appends a failure to the state folder's errors.log.
func note(what string, err error) {
	os.MkdirAll(own.State(), 0o755)
	f, openErr := os.OpenFile(filepath.Join(own.State(), "errors.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if openErr != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s, then\n%v\n\n", time.Now().UTC().Format(time.RFC3339), what, err)
}

// Status writes which registration does the work in a project, and why,
// from Claude Code's own records.
func Status(project string, w io.Writer) int {
	records := standing.Read(project)
	self := own.Self()
	which := "the plugin's, or another copy"
	switch {
	case own.IsOwn():
		which = "pipefall's own copy"
	case own.Same(self, own.Stable()):
		which = "pipefall's own copy, the one to run by hand"
	}
	fmt.Fprintln(w, release.String())
	fmt.Fprintf(w, "this binary: %s (%s)\n", self, which)
	if rec, ok := own.Read(); ok {
		var by []string
		if rec.Plugin {
			by = append(by, "the plugin's first run")
		}
		if rec.Direct {
			by = append(by, "pipefall install")
		}
		if rec.Inline {
			by = append(by, "the plugin loaded from a folder")
		}
		fmt.Fprintf(w, "own copy: %s at %s, installed %s by %s\n", rec.Version, rec.Binary,
			rec.Installed.Format("2006-01-02 15:04 UTC"), strings.Join(by, " and "))
		if rec.Made.Path != nil {
			fmt.Fprintf(w, "on your Path: %s, put there by pipefall install\n", rec.Made.Path.Folder)
		}
		if rec.Made.Link != "" {
			fmt.Fprintf(w, "link: %s, to %s\n", rec.Made.Link, own.Stable())
		}
	} else {
		fmt.Fprintf(w, "own copy: not installed (%s)\n", own.Dir())
	}
	e := ReadEntries()
	if e.Total > 0 {
		var counts []string
		for _, event := range slices.Sorted(maps.Keys(e.Count)) {
			if n := e.Count[event]; n > 0 {
				counts = append(counts, fmt.Sprintf("%s %d", event, n))
			}
		}
		fmt.Fprintf(w, "settings entries in %s: %d (%s)\n", own.Settings(), e.Total, strings.Join(counts, ", "))
		switch {
		case e.Every:
			fmt.Fprintln(w, "  agent starts: every one runs pipefall, as an earlier version laid the entries out; the next session's start names only the charges")
		case len(e.Charges) > 0:
			fmt.Fprintf(w, "  agent starts: only the charges' run pipefall: %s\n", strings.Join(e.Charges, ", "))
		default:
			fmt.Fprintln(w, "  agent starts: none runs pipefall, as no subagent's definition says `pipefall: true`")
		}
		if known := KnownCharges(project); !e.Every && !slices.Equal(known, e.Charges) {
			fmt.Fprintf(w, "  charges there are now: %s; the entries name them at the next session's start, or with `pipefall next CHARGE`\n",
				orNone(known))
		}
	} else {
		fmt.Fprintf(w, "settings entries in %s: none\n", own.Settings())
	}
	if records.ManagedEntries > 0 {
		starts := "every one runs pipefall"
		if names, ok := hooks.Named(records.ManagedMatcher); ok {
			starts = "only the charges' run pipefall: " + strings.Join(names, ", ")
		} else if m := records.ManagedMatcher; m != "" && m != "*" {
			starts = "those matching " + m + " run pipefall"
		}
		fmt.Fprintf(w, "managed entries: %d, put there by the organisation; agent starts: %s\n", records.ManagedEntries, starts)
	}
	if records.Installed {
		fmt.Fprintf(w, "plugin: installed: %s\n", strings.Join(records.Installs, "; "))
	} else {
		fmt.Fprintln(w, "plugin: not installed")
	}
	if project != "" {
		fmt.Fprintf(w, "project: %s\n", project)
	}
	if len(records.Disabled) > 0 {
		fmt.Fprintf(w, "  turned off in: %s\n", strings.Join(records.Disabled, ", "))
	}
	if records.BlockedByOrg {
		fmt.Fprintln(w, "  the organisation turns pipefall off by name")
	}
	if records.Marketplaces {
		fmt.Fprintln(w, "  the organisation lists the marketplaces plugins may come from: if pipefall's isn't listed, the plugin doesn't load")
	}
	if len(records.HooksLocked) > 0 {
		fmt.Fprintf(w, "  hooks from your own settings are locked: %s\n", strings.Join(records.HooksLocked, ", "))
	}
	switch {
	case len(records.SkillsLocked) > 0:
		fmt.Fprintf(w, "  skills from your own folder are locked: %s; the text is at %s\n", strings.Join(records.SkillsLocked, ", "), own.SkillText())
	case len(records.SkillHidden) > 0:
		fmt.Fprintf(w, "  the skill is hidden: %s; the text is at %s\n", strings.Join(records.SkillHidden, ", "), own.SkillText())
	case chargeSkill.missing():
		fmt.Fprintf(w, "  the skill: not (or not wholly) in %s\n", own.Skills())
	default:
		fmt.Fprintf(w, "  the skill: in %s\n", own.Skills())
	}
	switch {
	case transcriptSkill.waits():
		fmt.Fprintf(w, "  the transcript skill: waits, as %s is another skill's folder (it has no %s file); its text is at %s\n",
			own.TranscriptSkills(), own.Marker, own.TranscriptSkillText())
	case transcriptSkill.missing():
		fmt.Fprintf(w, "  the transcript skill: not (or not wholly) in %s\n", own.TranscriptSkills())
	default:
		fmt.Fprintf(w, "  the transcript skill: in %s\n", own.TranscriptSkills())
	}
	fmt.Fprintf(w, "does the work here: %s\n", verdict(records, e.Total > 0))
	updates(project, w)
	return 0
}

// updates writes how pipefall updates here, from Claude Code's update
// settings, and what the updater last did.
func updates(project string, w io.Writer) {
	p := update.ReadPolicy(project)
	from := "the default"
	if p.ChannelFrom != "" {
		from = "from " + p.ChannelFrom
	}
	automatic := "on, once a day at a session's start"
	switch {
	case p.AllOff != "":
		automatic = "off, and `pipefall update` too (" + p.AllOff + ")"
	case p.AutoOff != "":
		automatic = "off (" + p.AutoOff + "); `pipefall update` still updates"
	}
	fmt.Fprintf(w, "updates: the %s channel (%s); automatic updates %s\n", p.Channel, from, automatic)
	if update.PublicKey == "" {
		fmt.Fprintln(w, "  this build carries no release key, so it installs no update")
	}
	if last, ok := update.ReadLast(); ok {
		fmt.Fprintf(w, "  last: %s, %s\n", last.Time.Format("2006-01-02 15:04 UTC"), last.Outcome)
	}
	if rec, ok := own.Read(); ok && rec.OnTrial != nil {
		_, why := health.Judge(rec.Version, *rec.OnTrial, time.Now())
		fmt.Fprintf(w, "  %s is on trial since %s, watched by %s: %s\n", rec.Version,
			rec.OnTrial.Format("2006-01-02 15:04 UTC"), rec.Previous, why)
	}
	for version, why := range update.Bad() {
		fmt.Fprintf(w, "  %s is not taken again: %s\n", version, why)
	}
}

// orNone is a list of names, or "none".
func orNone(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

// verdict says which entries do pipefall's work in a project: those in the
// person's settings, the organisation's in managed settings, or none, and
// why. The plugin's own entry only installs; it does no work of an event.
func verdict(r standing.Records, entries bool) string {
	managed := r.ManagedEntries > 0
	locked := r.ManagedHooks || r.PluginsOnly
	switch {
	case r.BlockedByOrg:
		return "nothing: the organisation turns pipefall off by name"
	case len(r.Disabled) > 0:
		return "nothing: pipefall is turned off in " + strings.Join(r.Disabled, ", ")
	case r.AllHooksOffByOrg:
		return "nothing: disableAllHooks in managed settings turns off every hook, the organisation's own included"
	case managed && (locked || r.AllHooksOff):
		return "the organisation's entries in managed settings: hooks from your own settings are locked here, the organisation's are not"
	case r.AllHooksOff:
		return "nothing: disableAllHooks turns off your own hooks and plugins' here. An administrator's entries in managed " +
			"settings would still run: `pipefall hooks --managed` prints them"
	case locked:
		return "nothing: hooks from your own settings are locked here, and the plugin's one entry only installs. An " +
			"administrator can run pipefall from managed settings: `pipefall hooks --managed` prints the entries"
	case r.Off() != "":
		return "nothing: " + r.Off()
	case managed && entries:
		return "the entries in your settings and the organisation's in managed settings both fire: the first to claim " +
			"each event does it, and the other stands down"
	case managed:
		return "the organisation's entries in managed settings"
	case !entries && !r.Installed:
		return "nothing: pipefall isn't installed"
	case !entries:
		return "nothing yet: the plugin puts pipefall's program and its settings entries in at its next session start, " +
			"or `pipefall install` does now"
	}
	return "the entries in your settings, which run pipefall's installed program"
}
