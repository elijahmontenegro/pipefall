package main

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/hooks"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/restore"
)

// managed runs `pipefall hooks` with args and reads what it prints.
func managed(t *testing.T, args ...string) (hooks.Events, string) {
	t.Helper()
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	var stdout, stderr bytes.Buffer
	if status := run(append([]string{"hooks"}, args...), strings.NewReader(""), &stdout, &stderr); status != 0 || stderr.Len() > 0 {
		t.Fatalf("pipefall hooks %q: exit %d, %s", args, status, stderr.String())
	}
	var printed struct {
		Hooks hooks.Events `json:"hooks"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &printed); err != nil {
		t.Fatalf("pipefall hooks %q printed what isn't JSON: %v\n%s", args, err, stdout.String())
	}
	return printed.Hooks, stdout.String()
}

// TestHooksManaged: the entries an administrator adds to managed settings, for
// every agent's start or for the charges named, running pipefall from the PATH
// or the program named, with no upkeep.
func TestHooksManaged(t *testing.T) {
	every, text := managed(t, "--managed")
	if !strings.HasPrefix(text, "{\n  \"hooks\": {\n    \"SubagentStart\": [") {
		t.Errorf("the output doesn't start as a settings file's hooks:\n%.200s", text)
	}
	if len(every.SubagentStart) != 1 || every.SubagentStart[0].Matcher != "*" || len(every.SubagentStart[0].Hooks) != parts.Count {
		t.Errorf("SubagentStart: %+v", every.SubagentStart)
	}
	if every.Count() != parts.Count+restore.Count+1 {
		t.Errorf("%d entries, want %d", every.Count(), parts.Count+restore.Count+1)
	}
	for _, groups := range [][]hooks.Group{every.SubagentStart, every.SessionStart, every.PreCompact} {
		for _, g := range groups {
			if g.Matcher == "startup" {
				t.Error("managed entries hold an upkeep")
			}
			for _, h := range g.Hooks {
				if h.Command != "pipefall" || len(h.Args) == 0 {
					t.Errorf("an entry runs %q %q", h.Command, h.Args)
				}
			}
		}
	}

	named, _ := managed(t, "--managed", "--charges", " reviewer, a.b ,", "--command", "/opt/pipefall/pipefall")
	if m := named.SubagentStart[0].Matcher; m != `^(a\.b|reviewer)$` {
		t.Errorf("the matcher for the charges named: %q", m)
	}
	if names, ok := hooks.Named(named.SubagentStart[0].Matcher); !ok || !slices.Equal(names, []string{"a.b", "reviewer"}) {
		t.Errorf("the matcher names %q", names)
	}
	if c := named.PreCompact[0].Hooks[0].Command; c != "/opt/pipefall/pipefall" {
		t.Errorf("the command: %q", c)
	}
}

// TestHooksWithoutAnInstallSaysSo: the person's entries need pipefall's
// program installed.
func TestHooksWithoutAnInstallSaysSo(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	var stdout, stderr bytes.Buffer
	if status := run([]string{"hooks"}, strings.NewReader(""), &stdout, &stderr); status != 1 ||
		!strings.Contains(stderr.String(), "pipefall's program isn't installed") {
		t.Errorf("exit %d: %q %q", status, stdout.String(), stderr.String())
	}
	if status := run([]string{"hooks", "--nonsense"}, strings.NewReader(""), &stdout, &stderr); status != 1 {
		t.Errorf("an unknown option: exit %d", status)
	}
}
