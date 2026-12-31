// Package standing decides whether this binary does the work of an event.
// More than one registration of pipefall can fire on one event: its installed
// program's entries in the user's settings, an organisation's entries in
// managed settings, and, until it is updated, a plugin of an earlier version
// whose own file still holds every hook. The first to claim an event does it,
// and the others' parts exit silently. Each reads Claude Code's own records,
// and stands down wherever pipefall is off.
package standing

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/own"
)

// ManagedFiles are the organisation's managed settings files, in the order
// they are read. Tests replace it.
var ManagedFiles = func() []string {
	var dir string
	switch runtime.GOOS {
	case "windows":
		dir = `C:\Program Files\ClaudeCode`
	case "darwin":
		dir = "/Library/Application Support/ClaudeCode"
	default:
		dir = "/etc/claude-code"
	}
	files := []string{filepath.Join(dir, "managed-settings.json")}
	dropIns, _ := filepath.Glob(filepath.Join(dir, "managed-settings.d", "*.json"))
	sort.Strings(dropIns)
	return append(files, dropIns...)
}

// Records is what Claude Code's own records say of pipefall, for one project.
type Records struct {
	Installed    bool     // installed_plugins.json lists the plugin, for any project
	InstalledFor bool     // ... for this project: at user or managed scope, or for this project alone
	Projects     []string // the projects it is installed for alone (project and local scope)
	Installs     []string // its entries there: key, scope, version, project
	Disabled     []string // the settings that turn it off for this project
	BlockedByOrg bool     // managed enabledPlugins turns it off by name
	EnabledByOrg bool     // managed enabledPlugins turns it on
	Marketplaces bool     // managed strictKnownMarketplaces lists what may be installed
	HooksLocked  []string // why hooks from the user's own settings don't run
	SkillsLocked []string // why skills from the user's own folder don't load
	SkillHidden  []string // the settings that hide pipefall's skill

	// Which hooks run, as Claude Code decides it from the locks above.
	AllHooksOff      bool // disableAllHooks, in any settings: the person's hooks and plugins' don't run
	AllHooksOffByOrg bool // ... in managed settings: the organisation's own don't run either
	ManagedHooks     bool // managed allowManagedHooksOnly: only the organisation's hooks, and those of the plugins it turns on
	PluginsOnly      bool // managed strictPluginOnlyCustomization covers hooks: plugins' and the organisation's still run

	// ManagedEntries is how many of pipefall's entries the organisation's
	// managed settings hold (`pipefall hooks --managed`): those that run
	// `handover`, `restore` or `tell`. ManagedMatcher is the matcher of their
	// SubagentStart entries.
	ManagedEntries int
	ManagedMatcher string
}

// Scope is one settings file, its name, and whether an organisation
// manages it.
type Scope struct {
	Name, Path string
	Managed    bool
}

// RemoteSettings is the organisation's settings from the claude.ai console,
// as Claude Code caches them: managed settings, read like the files.
func RemoteSettings() string { return filepath.Join(claude.Home(), "remote-settings.json") }

// Scopes are the settings files that reach a project, in the order Claude
// Code ranks them, lowest first: the person's, the project's, its local
// ones, then the managed ones, the server-managed cache last.
func Scopes(project string) []Scope {
	s := []Scope{{"user settings", own.Settings(), false}}
	if project != "" {
		s = append(s, Scope{"project settings", filepath.Join(project, ".claude", "settings.json"), false},
			Scope{"local settings", filepath.Join(project, ".claude", "settings.local.json"), false})
	}
	for _, m := range ManagedFiles() {
		s = append(s, Scope{"managed settings (" + m + ")", m, true})
	}
	return append(s, Scope{"server-managed settings (" + RemoteSettings() + ")", RemoteSettings(), true})
}

// isPipefall reports whether a plugin key, name@marketplace, is pipefall's.
func isPipefall(key string) bool { return key == "pipefall" || strings.HasPrefix(key, "pipefall@") }

// Read reads the records.
func Read(project string) Records {
	var r Records
	var installed struct {
		Plugins map[string][]struct {
			Scope       string `json:"scope"`
			ProjectPath string `json:"projectPath"`
			Version     string `json:"version"`
		} `json:"plugins"`
	}
	if data, err := os.ReadFile(filepath.Join(claude.Home(), "plugins", "installed_plugins.json")); err == nil {
		json.Unmarshal(data, &installed)
	}
	for key, entries := range installed.Plugins {
		if !isPipefall(key) {
			continue
		}
		for _, e := range entries {
			r.Installed = true
			if e.Scope == "project" || e.Scope == "local" {
				// Claude Code loads it only where the project is that path.
				r.Projects = append(r.Projects, e.ProjectPath)
				r.InstalledFor = r.InstalledFor || own.Same(e.ProjectPath, project)
				r.Installs = append(r.Installs, key+" ("+e.Scope+", "+e.Version+", for "+e.ProjectPath+")")
				continue
			}
			r.InstalledFor = true
			r.Installs = append(r.Installs, key+" ("+e.Scope+", "+e.Version+")")
		}
	}
	sort.Strings(r.Installs)
	sort.Strings(r.Projects)
	for _, s := range Scopes(project) {
		data, err := os.ReadFile(s.Path)
		if err != nil {
			continue
		}
		var settings struct {
			EnabledPlugins    map[string]any  `json:"enabledPlugins"`
			DisableAllHooks   bool            `json:"disableAllHooks"`
			ManagedHooksOnly  bool            `json:"allowManagedHooksOnly"`
			StrictPluginOnly  json.RawMessage `json:"strictPluginOnlyCustomization"`
			KnownMarketplaces json.RawMessage `json:"strictKnownMarketplaces"`
			SkillOverrides    map[string]any  `json:"skillOverrides"`
			Hooks             map[string][]struct {
				Matcher string `json:"matcher"`
				Hooks   []struct {
					Args []string `json:"args"`
				} `json:"hooks"`
			} `json:"hooks"`
		}
		if json.Unmarshal(data, &settings) != nil {
			continue
		}
		managed := s.Managed
		for key, value := range settings.EnabledPlugins {
			if !isPipefall(key) {
				continue
			}
			switch {
			case value == false && managed:
				r.BlockedByOrg = true
			case value == false:
				r.Disabled = append(r.Disabled, s.Name)
			case value == true && managed:
				r.EnabledByOrg = true
			}
		}
		if settings.DisableAllHooks {
			r.HooksLocked = append(r.HooksLocked, "disableAllHooks in "+s.Name)
			r.AllHooksOff = true
			r.AllHooksOffByOrg = r.AllHooksOffByOrg || managed
		}
		if managed {
			for event, groups := range settings.Hooks {
				for _, g := range groups {
					for _, h := range g.Hooks {
						if len(h.Args) == 0 || h.Args[0] != "handover" && h.Args[0] != "restore" && h.Args[0] != "tell" {
							continue
						}
						r.ManagedEntries++
						if event == "SubagentStart" && h.Args[0] == "handover" {
							r.ManagedMatcher = g.Matcher
						}
					}
				}
			}
			if settings.ManagedHooksOnly {
				r.HooksLocked = append(r.HooksLocked, "allowManagedHooksOnly in "+s.Name)
				r.ManagedHooks = true
			}
			if locks(settings.StrictPluginOnly, "hooks") {
				r.HooksLocked = append(r.HooksLocked, "strictPluginOnlyCustomization in "+s.Name)
				r.PluginsOnly = true
			}
			if locks(settings.StrictPluginOnly, "skills") {
				r.SkillsLocked = append(r.SkillsLocked, "strictPluginOnlyCustomization in "+s.Name)
			}
			if len(settings.KnownMarketplaces) > 0 && string(settings.KnownMarketplaces) != "null" {
				r.Marketplaces = true
			}
		}
		if value, ok := settings.SkillOverrides["pipefall"]; ok && !shown(value) {
			r.SkillHidden = append(r.SkillHidden, "skillOverrides in "+s.Name)
		}
	}
	return r
}

// locks reports whether strictPluginOnlyCustomization locks a kind of thing:
// true locks everything, an object or a list names what it locks.
func locks(raw json.RawMessage, kind string) bool {
	var all bool
	if json.Unmarshal(raw, &all) == nil {
		return all
	}
	var some map[string]any
	if json.Unmarshal(raw, &some) == nil {
		return some[kind] == true
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		for _, item := range list {
			if item == kind {
				return true
			}
		}
	}
	return false
}

// shown reports whether a skillOverrides value leaves a skill as it is.
func shown(value any) bool {
	switch v := value.(type) {
	case bool:
		return v
	case string:
		switch strings.ToLower(v) {
		case "on", "shown", "visible", "enabled", "default":
			return true
		}
	}
	return false
}

// Off reports why the settings registration stands down in a project, or ""
// when it works there: the plugin turned off by name by the organisation,
// turned off in a settings file that reaches the project, or, when only the
// plugin installed pipefall, the plugin uninstalled or installed only for
// other projects. A marketplace block alone doesn't stop it: that is what
// it is for.
func (r Records) Off() string {
	rec, _ := own.Read()
	pluginOnly := rec.Plugin && !rec.Direct && !rec.Inline
	switch {
	case r.BlockedByOrg:
		return "the organisation turns pipefall off by name"
	case len(r.Disabled) > 0:
		return "pipefall is turned off in " + strings.Join(r.Disabled, ", ")
	case !r.Installed && pluginOnly:
		return "the plugin is uninstalled, and pipefall wasn't installed directly"
	case !r.InstalledFor && pluginOnly:
		return "the plugin is installed only for " + strings.Join(r.Projects, ", ") + ", and pipefall wasn't installed directly"
	}
	return ""
}
