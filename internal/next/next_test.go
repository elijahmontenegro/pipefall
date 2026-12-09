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

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/register"
	"github.com/elijahmontenegro/pipefall/internal/release"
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
	for _, want := range []string{"previous agent: agent-old.jsonl (session session-1)\n",
		fmt.Sprintf("parts: %d, lines: 401, sessions: 3, transcript: agent-old-", pieces),
		"last lines:", "  " + fixture.Line("", "agent-old.jsonl", 399) + "\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "budget") {
		t.Errorf("a budget is said:\n%s", out)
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
	if n := len(parts.Cut(p.Rendering())); code != 0 || n != parts.Count || !strings.Contains(out, fmt.Sprintf("parts: %d, lines: ", n)) {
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
