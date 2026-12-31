package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/release"
)

func TestTheCommands(t *testing.T) {
	// A hook given nothing writes errors.log: into a scratch folder, never the
	// real one.
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("CLAUDE_PLUGIN_DATA", t.TempDir())
	for _, c := range []struct {
		args     []string
		status   int
		out, err string
	}{
		{nil, 0, "", ""},
		{[]string{"version"}, 0, "pipefall " + release.Version + " (commit ", ""},
		{[]string{"help"}, 0, "usage: pipefall", ""},
		{[]string{"transcript"}, 2, "", "no Claude projects directory"},
		{[]string{"transcript", "-l"}, 2, "", "no Claude projects directory"},
		{[]string{"transcript", "--help"}, 0, "usage: pipefall transcript", ""},
		{[]string{"transcript", "--last"}, 2, "", "--last needs a value"},
		{[]string{"restore", "prepare"}, 0, "", ""},
		{[]string{"restore", "--part", "1", "--parts", "2"}, 0, "", ""},
		{[]string{"restore", "--part", "x"}, 0, "", ""},
		{[]string{"nonsense"}, 1, "", "unknown command"},
		{[]string{"handover"}, 0, "", ""},
		{[]string{"tell"}, 0, "", ""},
		{[]string{"tell", "--nonsense"}, 0, "", ""},
	} {
		var stdout, stderr bytes.Buffer
		status := run(c.args, strings.NewReader(""), &stdout, &stderr)
		if status != c.status || !strings.Contains(stdout.String(), c.out) || !strings.Contains(stderr.String(), c.err) ||
			(c.out == "" && stdout.Len() > 0) || (c.err == "" && stderr.Len() > 0) {
			t.Errorf("pipefall %q: exit %d, %q, %q", c.args, status, stdout.String(), stderr.String())
		}
	}
}
