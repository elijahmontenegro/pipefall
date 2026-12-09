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
	"github.com/elijahmontenegro/pipefall/internal/text"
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
		"budget: about 50,000 tokens, a quarter of 200,000 tokens, since no reply in agent-old.jsonl records its usage\n",
		fmt.Sprintf("parts: %d of %d go in, lines: 402, sessions: 3, transcript: agent-old-", pieces, pieces),
		"last lines:", "  [Claude Resuming...]"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
}

func TestNextSaysWhatWillNotFit(t *testing.T) {
	p := fixture.New(t, 5000)
	p.Set("PIPEFALL_TEST_LINE", strings.Repeat("a wider line, ", 10)) // more than the budget holds, within the cap
	p.Setenv()
	p.Define("builder", "", "")
	log := p.Agent("old", "builder", true, nil, 0)
	code, out, _ := run(t, "--project="+p.Project, "builder")
	pieces := parts.Cut(p.Rendering())
	n := len(pieces)
	folder, _ := charge.Renderings(p.Folder, charge.DataRoot(""))
	stem, _ := charge.RenderingStem(log, 3)
	k := parts.Fit(pieces, parts.Count, parts.Floor/4*parts.CharsPerToken, parts.Label, filepath.Join(folder, stem+".md"))
	want := fmt.Sprintf("parts: %d of %d go in (2 to %d, the oldest after the first, are left out), lines: %d", k, n, n-k+1, charge.Lines+2)
	if code != 0 || k >= n || !strings.Contains(out, want) {
		t.Errorf("exit %d, %d pieces:\n%s", code, n, out)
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

// TestNextSaysTheBudgetAndWhatFitsIt: the budget is a quarter of what the
// agent before held when it stopped, or the definition's share of it.
func TestNextSaysTheBudgetAndWhatFitsIt(t *testing.T) {
	p := fixture.New(t, 3000)
	p.Set("PIPEFALL_TEST_LINE", strings.Repeat("a wider line, ", 10)) // more than the budget holds, within the cap
	p.Setenv()
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0, fixture.Usage(220000))
	for _, c := range []struct {
		extra, share string
		tokens       int
	}{
		{"", "a quarter", 55000},
		{"pipefall: true\npipefall-share: 0.15", "0.15 (pipefall-share in ", 33000},
	} {
		p.Define("builder", c.extra, "")
		code, out, errs := run(t, "builder", "--project", p.Project)
		if code != 0 || errs != "" {
			t.Fatalf("exit %d: %s", code, errs)
		}
		pieces := parts.Cut(p.Rendering())
		rendering, _ := filepath.Glob(filepath.Join(p.Data, "*", "*-last3.md"))
		k := parts.Fit(pieces, parts.Count, c.tokens*parts.CharsPerToken, parts.Label, rendering[0])
		for _, want := range []string{
			fmt.Sprintf("budget: about %s tokens, %s", text.Commas(int64(c.tokens)), c.share),
			"of the 220,000 tokens agent-old.jsonl held when it stopped, as its last reply's usage says\n",
			fmt.Sprintf("parts: %d of %d go in (2 to %d, the oldest after the first, are left out), lines: %d", k, len(pieces), len(pieces)-k+1, charge.Lines+2),
		} {
			if !strings.Contains(out, want) {
				t.Errorf("no %q in:\n%s", want, out)
			}
		}
	}
}

// TestNextSaysWhenTheBudgetIsOf200K: an agent that held less than 200,000
// tokens leaves a quarter of 200,000, and next says so.
func TestNextSaysWhenTheBudgetIsOf200K(t *testing.T) {
	p := fixture.New(t, 1200)
	p.Setenv()
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0, fixture.Usage(43043))
	_, out, _ := run(t, "builder", "--project", p.Project)
	n := len(parts.Cut(p.Rendering()))
	for _, want := range []string{
		"budget: about 50,000 tokens, a quarter of 200,000 tokens, since agent-old.jsonl held 43,043 when it stopped, as its last reply's usage says\n",
		fmt.Sprintf("parts: %d of %d go in, lines: 1202", n, n),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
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
