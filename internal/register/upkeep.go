package register

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/health"
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/release"
	"github.com/elijahmontenegro/pipefall/internal/standing"
	"github.com/elijahmontenegro/pipefall/internal/text"
	"github.com/elijahmontenegro/pipefall/internal/update"
)

// Upkeep is the SessionStart hook at a session's start, in both
// registrations, and returns its exit status: always 0.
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
//     one line where the same text is.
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
		update.Prune(rec.Version, rec.Previous, release.Version)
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
		skillsErr = res.SkillsError
	}
	standing.PruneClaims()

	var why []string
	why = append(why, records.SkillsLocked...)
	why = append(why, records.SkillHidden...)
	if skillsErr != nil {
		why = append(why, "it couldn't be written: "+skillsErr.Error())
	}
	if len(why) == 0 || in.Session == "" {
		return 0
	}
	if mine, err := standing.Claim("upkeep-"+in.Session, 30*time.Second); err != nil || !mine {
		return 0
	}
	line := fmt.Sprintf("[pipefall: its skill isn't available here (%s); the same text is at %s. "+
		"Read it before starting or checking an agent of a charge.]",
		strings.Join(why, "; "), filepath.Join(own.SkillText(), "SKILL.md"))
	fmt.Fprintf(stdout, `{"hookSpecificOutput": {"hookEventName": "SessionStart", "additionalContext": %s}}`,
		text.QuoteJSON(line))
	return 0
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
	unlock, err := standing.Lock(filepath.Join(own.Dir(), "install.lock"))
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

// ownEntries counts pipefall's own entries in the user's settings, by event.
func ownEntries() (map[string]int, int) {
	counts, total := map[string]int{}, 0
	data, err := os.ReadFile(own.Settings())
	if err != nil {
		return counts, 0
	}
	var file struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	json.Unmarshal(data, &file)
	for event, groups := range file.Hooks {
		for _, g := range groups {
			for _, h := range g.Hooks {
				if own.Mine(h.Command) {
					counts[event]++
					total++
				}
			}
		}
	}
	return counts, total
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
	counts, total := ownEntries()
	if total > 0 {
		fmt.Fprintf(w, "settings entries in %s: %d (SubagentStart %d, SessionStart %d, PreCompact %d)\n",
			own.Settings(), total, counts["SubagentStart"], counts["SessionStart"], counts["PreCompact"])
	} else {
		fmt.Fprintf(w, "settings entries in %s: none\n", own.Settings())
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
	fmt.Fprintf(w, "does the work here: %s\n", verdict(records, total > 0))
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

func verdict(r standing.Records, entries bool) string {
	switch {
	case r.BlockedByOrg:
		return "nothing: the organisation turns pipefall off by name"
	case len(r.Disabled) > 0:
		return "nothing: pipefall is turned off in " + strings.Join(r.Disabled, ", ")
	case r.AllHooksOff:
		return "nothing: disableAllHooks turns off every hook here, a plugin's included"
	case r.ManagedHooks && r.EnabledByOrg && r.InstalledFor:
		return "the plugin's hooks: the organisation turns the plugin on, which exempts it from the hook lock"
	case r.ManagedHooks && r.EnabledByOrg:
		return "the plugin's hooks, once Claude Code installs the plugin the organisation turns on, at a session's start"
	case r.ManagedHooks:
		return "nothing: only the organisation's own hooks run here. Only an administrator can turn pipefall on: a " +
			"plugin the organisation turns on in its managed settings is exempt from the lock"
	case r.PluginsOnly && r.InstalledFor && r.Marketplaces:
		return "the plugin's hooks, if the organisation's marketplace policy lets the plugin load: hooks from your " +
			"own settings are locked here, a plugin's are not"
	case r.PluginsOnly && r.InstalledFor:
		return "the plugin's hooks: hooks from your own settings are locked here, a plugin's are not"
	case r.PluginsOnly && r.Marketplaces:
		return "nothing: hooks from your own settings are locked here. A plugin's would run, if the organisation's " +
			"marketplace policy allows pipefall's: claude plugin install pipefall@pipefall"
	case r.PluginsOnly:
		return "nothing: hooks from your own settings are locked here. A plugin's would run: claude plugin install pipefall@pipefall"
	case !entries && !r.Installed:
		return "nothing: pipefall isn't installed"
	case !entries:
		return "the plugin's hooks; the settings registration goes in at the plugin's next session start, or with `pipefall install`"
	case r.Off() != "":
		return "nothing: " + r.Off()
	case !r.Installed:
		return "the settings hooks, pipefall's own copy"
	case r.Marketplaces:
		return "the settings hooks if the organisation's marketplace policy blocks the plugin; otherwise whichever " +
			"registration claims each event first"
	}
	return "whichever registration claims each event first: the plugin's hooks and the settings hooks both fire, and the other stands down"
}
