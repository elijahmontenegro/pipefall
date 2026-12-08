package hooks

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/restore"
)

func TestTheCommittedHooksJSONIsWhatTheConstantsGive(t *testing.T) {
	committed, err := os.ReadFile(filepath.Join("..", "..", "hooks", "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	committed = bytes.ReplaceAll(committed, []byte("\r\n"), []byte("\n"))
	if !bytes.Equal(committed, Plugin()) {
		t.Fatal("hooks/hooks.json differs from what the binary's constants give: run `go run ./tools/hooksjson`")
	}
}

func TestTheFileReadsBackAsTheEntries(t *testing.T) {
	var file File
	if err := json.Unmarshal(Plugin(), &file); err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(File{Description: Description, Hooks: For(PluginCommand)})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := json.Marshal(file); !bytes.Equal(got, want) {
		t.Errorf("hooks.json reads back as\n%s\nwant\n%s", got, want)
	}
}

func TestEveryEntryRunsTheBinaryInExecForm(t *testing.T) {
	var file struct {
		Hooks map[string][]struct {
			Matcher *string          `json:"matcher"`
			Hooks   []map[string]any `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(Plugin(), &file); err != nil {
		t.Fatal(err)
	}
	want := map[string]struct {
		matcher string
		count   int
		first   []any
		timeout float64
		async   bool
	}{
		"SubagentStart": {"*", 40, []any{"handover", "--part", "1", "--parts", "40"}, 300, false},
		"SessionStart":  {"compact", 64, []any{"restore", "--part", "1", "--parts", "64"}, RestoreTimeout, false},
		"PreCompact":    {"", 1, []any{"restore", "prepare"}, PrepareTimeout, true},
	}
	if len(file.Hooks) != len(want) {
		t.Errorf("events: %d, want %d", len(file.Hooks), len(want))
	}
	for event, w := range want {
		groups := file.Hooks[event]
		if event == "SessionStart" {
			if len(groups) != 2 || groups[1].Matcher == nil || *groups[1].Matcher != "startup" || len(groups[1].Hooks) != 1 ||
				!equal(groups[1].Hooks[0]["args"].([]any), []any{"upkeep"}) || groups[1].Hooks[0]["command"] != PluginCommand {
				t.Errorf("SessionStart's second group should be one upkeep entry at startup: %v", groups)
			}
			groups = groups[:1]
		}
		if len(groups) != 1 {
			t.Errorf("%s: %d groups", event, len(groups))
			continue
		}
		g := groups[0]
		matcher := "" // none: every trigger
		if g.Matcher != nil {
			matcher = *g.Matcher
		}
		if matcher != w.matcher {
			t.Errorf("%s: matcher %q, want %q", event, matcher, w.matcher)
		}
		if len(g.Hooks) != w.count {
			t.Errorf("%s: %d entries, want %d", event, len(g.Hooks), w.count)
		}
		for k, h := range g.Hooks {
			if h["type"] != "command" || h["command"] != PluginCommand || h["timeout"] != w.timeout {
				t.Errorf("%s entry %d: %v", event, k+1, h)
			}
			if async, _ := h["async"].(bool); async != w.async {
				t.Errorf("%s entry %d: async %v", event, k+1, h["async"])
			}
			args, _ := h["args"].([]any)
			if k == 0 && !equal(args, w.first) {
				t.Errorf("%s entry 1: args %v, want %v", event, args, w.first)
			}
			if w.count > 1 && (len(args) != 5 || args[2] != strconv.Itoa(k+1)) {
				t.Errorf("%s entry %d: args %v", event, k+1, args)
			}
		}
	}
}

func equal(a, b []any) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestTheTimeoutsCoverTheWaits: a part's timeout must outlast what it may
// wait for, or Claude Code kills it before it goes in.
func TestTheTimeoutsCoverTheWaits(t *testing.T) {
	seconds := func(n int) time.Duration { return time.Duration(n) * time.Second }
	handover := charge.Wait + time.Duration(parts.Count-1)*parts.AfterExit
	if seconds(HandoverTimeout) < handover+30*time.Second {
		t.Errorf("a handover's parts may take %s, and their timeout is %d s", handover, HandoverTimeout)
	}
	restoring := restore.Deadline + time.Duration(restore.Count-1)*parts.AfterExit
	if seconds(RestoreTimeout) < restoring+30*time.Second {
		t.Errorf("a restore's parts may take %s, and their timeout is %d s", restoring, RestoreTimeout)
	}
	if seconds(PrepareTimeout) < restore.RenderTimeout+60*time.Second {
		t.Errorf("prepare may render for %s, and its timeout is %d s", restore.RenderTimeout, PrepareTimeout)
	}
}
