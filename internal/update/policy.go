package update

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/elijahmontenegro/pipefall/internal/standing"
)

// Policy is how pipefall updates, from Claude Code's own update settings:
// it has none of its own.
type Policy struct {
	Channel     string // "latest" or "stable", from autoUpdatesChannel
	ChannelFrom string // the settings that choose it, or "" for the default
	AutoOff     string // why automatic updates are off, or ""
	AllOff      string // why every update is off, `pipefall update` included, or ""
}

// ReadPolicy reads the update settings that reach a project, as Claude Code
// does: autoUpdatesChannel from the highest settings that give it (latest
// unless one says stable; rc is taken as latest, as pipefall makes no
// candidates), and DISABLE_AUTOUPDATER or DISABLE_UPDATES in any settings'
// env, managed included, or in the environment. DISABLE_UPDATES turns off
// `pipefall update` too, as it does `claude update`.
func ReadPolicy(project string) Policy {
	p := Policy{Channel: "latest"}
	for _, s := range standing.Scopes(project) { // lowest first: the last to set the channel wins
		data, err := os.ReadFile(s.Path)
		if err != nil {
			continue
		}
		var v struct {
			Channel string         `json:"autoUpdatesChannel"`
			Env     map[string]any `json:"env"`
		}
		if json.Unmarshal(data, &v) != nil {
			continue
		}
		if v.Channel != "" {
			p.Channel, p.ChannelFrom = channel(v.Channel), s.Name
		}
		if p.AllOff == "" && truthy(v.Env["DISABLE_UPDATES"]) {
			p.AllOff = "DISABLE_UPDATES in " + s.Name
		}
		if p.AutoOff == "" && truthy(v.Env["DISABLE_AUTOUPDATER"]) {
			p.AutoOff = "DISABLE_AUTOUPDATER in " + s.Name
		}
	}
	if v, ok := os.LookupEnv("DISABLE_UPDATES"); ok && p.AllOff == "" && truthy(v) {
		p.AllOff = "DISABLE_UPDATES in the environment"
	}
	if v, ok := os.LookupEnv("DISABLE_AUTOUPDATER"); ok && p.AutoOff == "" && truthy(v) {
		p.AutoOff = "DISABLE_AUTOUPDATER in the environment"
	}
	if p.AutoOff == "" {
		p.AutoOff = p.AllOff
	}
	return p
}

func channel(s string) string {
	if strings.ToLower(strings.TrimSpace(s)) == "stable" {
		return "stable"
	}
	return "latest"
}

// truthy is Claude Code's reading of such a switch: true, or "1", "true",
// "yes" or "on" in any case, spaces aside.
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	}
	switch strings.ToLower(strings.TrimSpace(fmt.Sprint(v))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}
