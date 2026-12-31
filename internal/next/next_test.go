package next

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/carry"
	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/made"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/proc"
	"github.com/elijahmontenegro/pipefall/internal/register"
	"github.com/elijahmontenegro/pipefall/internal/release"
)

func TestMain(m *testing.M) {
	carry.Transcript = fixture.Transcript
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
	for _, want := range []string{"agents handed on: 2 of the 2 with work that has ended, in the order it ended:\n  agent-older (session session-1), ended ",
		" UTC\n  agent-old (session session-1), ended ",
		fmt.Sprintf("\nparts: %d, lines: 403, transcript: agent-old-", pieces),
		"last lines:", "  " + fixture.Line("", "agent-old.jsonl", 399) + "\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "still running") {
		t.Errorf("an agent is said to be running:\n%s", out)
	}
}

// TestNextNamesAnAgentStillRunning: next names an agent of the charge still at work, also
// when nothing else is there to hand on, and says whether what it had finished goes in.
func TestNextNamesAnAgentStillRunning(t *testing.T) {
	p := fixture.New(t, 400)
	p.Setenv()
	p.Define("builder", "", "")
	p.List("s1", proc.Self(), map[string]any{"name": "Orchard"})
	made.Agent(t, p.Folder, "s1", "busy", "builder", p.Real).At(time.Now().Add(-10*time.Minute - 20*time.Second)).Asked("Build the gate.\n\nOf oak.").Said("Starting on it.")
	const left = `still at work: agent-busy, started by the session "Orchard", last wrote 10 minutes ago. The task below is taken: ` +
		"it is left out until that agent has reported on it, and the next one is told to leave it alone.\n  \U0000276F Build the gate.\n\n    Of oak.\n"
	if code, out, _ := run(t, "builder", "--project", p.Project); code != 0 ||
		!strings.Contains(out, "agents handed on: 0 of the 0 with work that has ended, in the order it ended:\n"+left+"parts: 1, lines: ") {
		t.Errorf("exit %d:\n%s", code, out)
	}
	p.Agent("old", "builder", true, nil, time.Minute)
	if code, out, _ := run(t, "builder", "--project", p.Project); code != 0 ||
		!strings.Contains(out, "agents handed on: 1 of the 1 with work that has ended") || !strings.Contains(out, left) || strings.Contains(out, "  agent-busy") {
		t.Errorf("exit %d:\n%s", code, out)
	}
}

// TestNextSaysAHandoverKeptWithinItsParts: a transcript larger than there are
// entries for is kept within them by the renderer, and next says so.
func TestNextSaysAHandoverKeptWithinItsParts(t *testing.T) {
	p := fixture.New(t, 5000)
	p.Set("PIPEFALL_TEST_LINE", strings.Repeat("a long line, ", 24)) // more than 40 parts in 2,000 lines
	p.Setenv()
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	code, out, _ := run(t, "--project="+p.Project, "builder")
	if n := len(parts.Cut(p.Rendering())); code != 0 || n != parts.Count || !strings.Contains(out, fmt.Sprintf("parts: %d, lines: ", n)) ||
		!strings.Contains(out, "\n  line 2: **Left out for length.** The ") {
		t.Errorf("exit %d, %d parts:\n%s", code, n, out)
	}
}

// TestNextNamesAChargeMadeSinceTheSessionStarted: with pipefall's program
// installed, and entries that don't name a charge made since the session
// started, `next` brings them up to date and says so, once.
func TestNextNamesAChargeMadeSinceTheSessionStarted(t *testing.T) {
	p := fixture.New(t, 400)
	p.Setenv()
	bin := filepath.Join(t.TempDir(), "pipefall-test")
	os.WriteFile(bin, []byte("a pipefall binary"), 0o755)
	if _, err := register.Install(bin, release.Version, register.ByPlugin, false); err != nil {
		t.Fatal(err)
	}
	if e := register.ReadEntries(); e.Total == 0 || e.Count["SubagentStart"] != 0 {
		t.Fatalf("before the charge: %+v", e)
	}
	p.Define("builder", "", "")
	if code, out, _ := run(t, "builder", "--project", p.Project); code != 0 ||
		!strings.Contains(out, "hook entries: they name builder now, in ") || !strings.Contains(out, "no earlier agent of builder") {
		t.Errorf("exit %d:\n%s", code, out)
	}
	if e := register.ReadEntries(); !slices.Equal(e.Charges, []string{"builder"}) || e.Count["SubagentStart"] != parts.Count {
		t.Errorf("after next: %+v", e)
	}
	if _, out, _ := run(t, "builder", "--project", p.Project); strings.Contains(out, "hook entries") {
		t.Errorf("named already, next said:\n%s", out)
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
