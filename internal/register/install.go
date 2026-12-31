package register

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/health"
	"github.com/elijahmontenegro/pipefall/internal/hooks"
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/release"
	"github.com/elijahmontenegro/pipefall/internal/settings"
	"github.com/elijahmontenegro/pipefall/internal/standing"
	"github.com/elijahmontenegro/pipefall/internal/update"
	"github.com/elijahmontenegro/pipefall/internal/userpath"
)

// How says what installs the own copy.
type How int

const (
	ByPlugin    How = iota // the plugin's first run, or its upkeep
	Directly               // `pipefall install`
	ByPluginDir            // the plugin loaded from a folder (--plugin-dir): no install record names it
)

// Result is what an install did.
type Result struct {
	Version, Binary string
	Copied          bool   // the binary was put in place
	Settings        bool   // settings.json was changed
	Kept            string // why the binary there was kept, when it was
	SkillsError     error  // why the skill couldn't go in the skills folder
	Path            string // for a direct install, how to run pipefall by name
}

// UserPath is the user's Path, which a direct install puts pipefall's
// folder on, on Windows. Tests replace it.
var UserPath = userpath.User

// Linked says whether a direct install links ~/.local/bin/pipefall instead,
// as on Mac and Linux, and LinkPath where. Tests replace them.
var (
	Linked   = runtime.GOOS != "windows"
	LinkPath = userpath.LinkPath
)

// Install makes src, a binary of version, pipefall's own copy, with its hook
// entries in the user's settings and its skill in the user's skills folder.
// It never puts an older version over a newer one, unless exact asks for
// this version: then it only notes how pipefall was installed, and leaves
// the rest to the newer copy. A version on trial (package update) is left to
// its trial when the same version is installed again.
func Install(src, version string, how How, exact bool) (Result, error) {
	res := Result{Version: version}
	madeHome, err := own.Mkdirs(own.Dir())
	if err != nil {
		return res, err
	}
	unlock, err := standing.Lock(installLock())
	if err != nil {
		return res, err
	}
	defer unlock()
	rec, had := own.Read()
	if !had {
		rec = own.Record{}
	}
	rec.Made.AddFolders(outside(madeHome)...)
	rec.Plugin = rec.Plugin || how == ByPlugin
	rec.Direct = rec.Direct || how == Directly
	rec.Inline = rec.Inline || how == ByPluginDir
	switch {
	case had && !exact && Newer(rec.Version, version):
		res.Version, res.Binary, res.Kept = rec.Version, rec.Binary, "a newer version, "+rec.Version+", is installed"
		return res, own.Write(rec)
	case had && rec.Version == version && rec.OnTrial != nil:
		res.Binary, res.Kept = rec.Binary, version+" is on trial after an update"
		return res, own.Write(rec)
	}
	if had && rec.Version != version {
		rec.Previous, rec.OnTrial = rec.Version, nil
	}
	if err := activate(&rec, &res, src, version, hooks.For(own.Command(own.Binary(version)), scanCharges("", true))); err != nil {
		return res, err
	}
	if how == Directly {
		res.Path = onPath(&rec)
	}
	return res, own.Write(rec)
}

// activate makes src, a binary of version, current: in bin/<version>/ and
// as the copy run by hand, with events as its settings entries and its
// skill written out. It notes in rec what it made; the caller writes rec.
func activate(rec *own.Record, res *Result, src, version string, events hooks.Events) error {
	var err error
	res.Binary = own.Binary(version)
	if !own.Same(src, res.Binary) {
		if res.Copied, err = place(src, res.Binary); err != nil {
			return err
		}
	}
	place(src, own.Stable()) // for running by hand; one in use is refreshed next time
	var created settings.Made
	if res.Settings, created, err = settings.Update(own.Settings(), &events, own.Mine, own.Backups(), settings.Made{}); err != nil {
		return err
	}
	rec.Made.Settings = own.SettingsMade(settings.Made(rec.Made.Settings).Merge(created))
	for _, s := range skills {
		if _, err := s.write(s.text()); err != nil {
			return err
		}
	}
	madeSkill, skillErr := chargeSkill.install()
	rec.Made.AddFolders(madeSkill...)
	res.SkillsError = skillErr
	// The transcript skill goes in where its name is free, or already
	// pipefall's; a failure there is noted, and the next upkeep tries again.
	madeSkill, err = transcriptSkill.install()
	rec.Made.AddFolders(madeSkill...)
	if err != nil {
		own.Note("the transcript skill", err)
	}
	rec.Version, rec.Binary, rec.Installed = version, res.Binary, time.Now().UTC()
	return nil
}

// canWatch is the first version whose upkeep can be left to watch another on trial:
// one before it can remove the program of the version it watches (prune).
const canWatch = "0.6.1"

// Switch makes self, the own copy's binary of version, current, for the
// updater (`pipefall switch`). It never touches the Path.
//   - With from, version goes in on trial: every entry runs it except the
//     upkeep entry, which runs from's binary, the version that judges it.
//     Where from can't be left to watch it (canWatch), version goes in for good.
//   - With backFrom, version takes the place again of backFrom, a version
//     on trial that failed for the reason why: backFrom is noted as bad, and
//     its binary goes.
//   - With neither, version has proven itself: every entry runs it.
func Switch(self, version, from, backFrom, why string) error {
	unlock, err := standing.Lock(installLock())
	if err != nil {
		return err
	}
	defer unlock()
	rec, ok := own.Read()
	if !ok {
		return errors.New("pipefall's own copy isn't installed")
	}
	command, charges := own.Command(own.Binary(version)), scanCharges("", true)
	events := hooks.For(command, charges)
	trial := from != "" && !release.Newer(canWatch, from)
	if trial {
		events = hooks.Watched(command, own.Command(own.Binary(from)), charges)
	}
	var res Result
	if err := activate(&rec, &res, self, version, events); err != nil {
		return err
	}
	switch {
	case from != "":
		rec.Previous, rec.OnTrial = from, nil
		if trial {
			now := time.Now().UTC()
			rec.OnTrial = &now
		}
		health.Clear(version)
	case backFrom != "":
		update.MarkBad(backFrom, why)
		rec.Previous, rec.OnTrial = "", nil
		health.Clear(backFrom)
		os.RemoveAll(filepath.Dir(own.Binary(backFrom))) // a run of it still going keeps it, on Windows, till the next prune
	default:
		rec.OnTrial = nil
		health.Clear(version)
	}
	return own.Write(rec)
}

// outside is the folders that lie outside pipefall's own folder, which goes
// whole.
func outside(dirs []string) []string {
	var out []string
	for _, d := range dirs {
		if !own.Same(d, own.Dir()) && !own.Within(d, own.Dir()) {
			out = append(out, d)
		}
	}
	return out
}

// onPath lets a direct install be run by name, notes in the record what it
// changed for that, and says how it stands.
func onPath(rec *own.Record) string {
	if !Linked {
		e, err := userpath.Add(UserPath, own.Dir())
		switch {
		case err != nil:
			return fmt.Sprintf("%s couldn't go on your Path (%v); run %s", own.Dir(), err, own.Stable())
		case e != nil:
			entry := own.PathEntry(*e)
			rec.Made.Path = &entry
			return fmt.Sprintf("%s is on your Path now: terminals opened from now on run `pipefall` by name", own.Dir())
		}
		return fmt.Sprintf("%s is on your Path", own.Dir())
	}
	link, err := LinkPath()
	if err != nil {
		return fmt.Sprintf("no link to run it by name (%v); run %s", err, own.Stable())
	}
	made, err := userpath.Link(link, own.Stable())
	rec.Made.AddFolders(made...)
	if err != nil {
		return fmt.Sprintf("%s is left as it is (%v); run %s", link, err, own.Stable())
	}
	rec.Made.Link = link
	if !userpath.Searched(filepath.Dir(link)) {
		return fmt.Sprintf("%s links to it, but %s isn't on your PATH: add it there to run `pipefall` by name, or run %s",
			link, filepath.Dir(link), own.Stable())
	}
	return fmt.Sprintf("%s links to it: `pipefall` runs it by name", link)
}

// place copies a binary to dst unless the same bytes are there, by way of a
// staging file, and reports whether it copied. A dst that runs is moved aside
// (own.Replace); what earlier copies moved aside goes once nothing runs it.
func place(src, dst string) (bool, error) {
	own.ClearAsides(filepath.Dir(dst))
	data, err := os.ReadFile(src)
	if err != nil {
		return false, err
	}
	if old, err := os.ReadFile(dst); err == nil && bytes.Equal(old, data) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return false, err
	}
	staging := dst + ".installing-" + strconv.Itoa(os.Getpid())
	if err := os.WriteFile(staging, data, 0o755); err != nil {
		return false, err
	}
	if err := own.Replace(staging, dst); err != nil {
		os.Remove(staging)
		return false, err
	}
	return true, nil
}

// Uninstall takes out exactly what pipefall put in, as its record says: its
// settings entries, with the lists and the file it made when they are left
// empty (keeping a backup in Claude Code's backups folder, as its own folder
// goes); its skills' files; its entry in the user's Path or its link; the
// folders it made, when they are left empty; and its own folder.
func Uninstall() error {
	var errs []error
	rec, _ := own.Read()
	if unlock, err := standing.Lock(installLock()); err == nil {
		defer unlock() // the folder, lock and all, goes below
	}
	if _, _, err := settings.Update(own.Settings(), nil, own.Mine, filepath.Join(claude.Home(), "backups"),
		settings.Made(rec.Made.Settings)); err != nil {
		errs = append(errs, err)
	}
	for _, s := range skills {
		if err := s.remove(); err != nil {
			errs = append(errs, err)
		}
	}
	if rec.Made.Path != nil {
		if err := userpath.Remove(UserPath, userpath.Entry(*rec.Made.Path)); err != nil {
			errs = append(errs, err)
		}
	}
	if rec.Made.Link != "" {
		if err := userpath.Unlink(rec.Made.Link, own.Stable()); err != nil {
			errs = append(errs, err)
		}
	}
	self := own.Self()
	if runtime.GOOS == "windows" && strings.HasPrefix(strings.ToLower(filepath.ToSlash(self)), strings.ToLower(filepath.ToSlash(own.Dir()))+"/") {
		// A running program can't be deleted on Windows, but it can be moved.
		os.Rename(self, filepath.Join(os.TempDir(), fmt.Sprintf("pipefall-removed-%d.exe", os.Getpid())))
	}
	if err := os.RemoveAll(own.Dir()); err != nil {
		errs = append(errs, err)
	}
	folders := append([]string{}, rec.Made.Folders...)
	sort.Slice(folders, func(i, j int) bool { return len(folders[i]) > len(folders[j]) })
	for _, d := range folders {
		os.Remove(d) // only if empty: what the person has put there since stays
	}
	return errors.Join(errs...)
}

// Newer reports whether version a is newer than b, as release.Newer.
func Newer(a, b string) bool { return release.Newer(a, b) }
