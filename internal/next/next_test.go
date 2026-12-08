package next

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/parts"
)

func TestMain(m *testing.M) {
	charge.Transcript = fixture.Transcript
	os.Exit(m.Run())
}

func run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Main(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestNextSaysWhatTheNextAgentWillBeGiven(t *testing.T) {
	p := fixture.New(t, 400)
	p.Setenv()
	p.Define("builder", "", "")
	p.Agent("older", "builder", true, nil, time.Hour)
	p.Agent("old", "builder", true, nil, time.Minute)
	code, out, errs := run(t, "builder", "--project", p.Project)
	if code != 0 || errs != "" {
		t.Fatalf("exit %d: %s", code, errs)
	}
	pieces := len(parts.Cut(p.Rendering()))
	for _, want := range []string{"previous agent: agent-old.jsonl (session session-1)",
		fmt.Sprintf("parts: %d of 40, lines: 402, sessions: 3, rendering: agent-old-", pieces),
		"last lines:", "  [Claude Resuming...]"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
}

func TestNextSaysWhatWillNotFit(t *testing.T) {
	p := fixture.New(t, 5000)
	p.Setenv()
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	code, out, _ := run(t, "--project="+p.Project, "builder")
	n := len(parts.Cut(p.Rendering()))
	want := fmt.Sprintf("parts: %d of 40  (DOES NOT FIT: parts 2 to %d, the oldest after the first, will be left out)", n, n-39)
	if code != 0 || n <= 40 || !strings.Contains(out, want) {
		t.Errorf("exit %d, %d pieces:\n%s", code, n, out)
	}
}

func TestNextWithoutAnEarlierAgentOrACharge(t *testing.T) {
	p := fixture.New(t, 10)
	p.Setenv()
	p.Define("builder", "", "")
	if code, out, _ := run(t, "builder", "--project", p.Project); code != 0 || !strings.Contains(out, "no earlier agent of builder") {
		t.Errorf("exit %d: %s", code, out)
	}
	if code, _, errs := run(t, "reviewer", "--project", p.Project); code != 1 || !strings.Contains(errs, "takes no charge here") {
		t.Errorf("exit %d: %s", code, errs)
	}
	if code, _, errs := run(t, "--wrong"); code != 1 || !strings.Contains(errs, "usage:") {
		t.Errorf("exit %d: %s", code, errs)
	}
}
