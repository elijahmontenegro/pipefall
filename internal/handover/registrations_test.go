package handover

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/parts"
)

// registration is one registration's binary, as its parts know themselves,
// and how many parts it has entries for (parts.Count when 0).
type registration struct {
	name, binary string
	count        int
}

// registrations are two that fire on one start: a plugin of an earlier
// version, whose own file still holds every hook (an organisation's managed
// entries stand beside the settings' the same way), and pipefall's program,
// from its entries in the person's settings.
func registrations(p *fixture.Project) (plugin, ownCopy registration) {
	return registration{"the plugin", filepath.Join(p.Base, "plugin", "dist", "pipefall.exe"), 0},
		registration{"the own copy", filepath.Join(p.Claude, "pipefall", "bin", "0.2.0", "pipefall.exe"), 0}
}

// startAs runs every part of each registration at once, all shuffled
// together, as Claude Code runs every registration's hooks for one agent's
// start; it gives each registration's parts' runs.
func startAs(t *testing.T, p *fixture.Project, id string, regs ...registration) map[string]map[int]finished {
	t.Helper()
	event, _ := json.Marshal(map[string]string{
		"hook_event_name": "SubagentStart", "agent_type": "builder", "agent_id": id, "session_id": "session-1",
		"cwd": p.Real, "transcript_path": filepath.Join(p.Session, "subagents", "agent-"+id+".jsonl"),
	})
	type job struct {
		reg  registration
		part int
	}
	var jobs []job
	for _, r := range regs {
		if r.count == 0 {
			r.count = parts.Count
		}
		for part := 1; part <= r.count; part++ {
			jobs = append(jobs, job{r, part})
		}
	}
	rand.Shuffle(len(jobs), func(i, j int) { jobs[i], jobs[j] = jobs[j], jobs[i] })
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	done := map[string]map[int]finished{}
	for _, r := range regs {
		done[r.name] = map[int]finished{}
	}
	for _, j := range jobs {
		cmd := exec.Command(self, "--part", strconv.Itoa(j.part), "--parts", strconv.Itoa(j.reg.count))
		cmd.Env = append(p.Environ(), "PIPEFALL_TEST_ROLE=hook-as", "PIPEFALL_TEST_SELF="+j.reg.binary)
		cmd.Stdin = bytes.NewReader(event)
		var out, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := cmd.Wait()
			ended := time.Now()
			mu.Lock()
			done[j.reg.name][j.part] = finished{out.String(), 0, ended}
			mu.Unlock()
			if err != nil || stderr.Len() > 0 {
				t.Errorf("%s's part %d: %v %s", j.reg.name, j.part, err, stderr.String())
			}
		}()
	}
	wg.Wait()
	return done
}

// errorsLogged is what the parts wrote to pipefall's errors.log files, to
// say why one put nothing in.
func errorsLogged(p *fixture.Project) string {
	found, _ := filepath.Glob(filepath.Join(p.Data, "*", "errors.log"))
	root, _ := filepath.Glob(filepath.Join(p.Data, "errors.log"))
	var all []byte
	for _, f := range append(found, root...) {
		data, _ := os.ReadFile(f)
		all = append(all, data...)
	}
	return string(all)
}

// TestOneRegistrationDoesTheWork: two registrations' parts all start at once
// for one agent; the parts of one of them insert the handover, whole and in
// order, and the other's insert nothing.
func TestOneRegistrationDoesTheWork(t *testing.T) {
	p := fixture.New(t, 1200)
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	plugin, ownCopy := registrations(p)
	oneOrTheOther(t, p, plugin, ownCopy)
}

// TestAnEarlierPluginBesideTheNewEntriesGivesOneHandover: until the plugin
// is updated, its file's 40 parts fire beside the settings' 64 for a charge's
// start, as an earlier version laid them out: one of them does the work,
// whole and in order, and nothing goes in twice.
func TestAnEarlierPluginBesideTheNewEntriesGivesOneHandover(t *testing.T) {
	p := fixture.New(t, 1200)
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	plugin, ownCopy := registrations(p)
	plugin.count = 40
	oneOrTheOther(t, p, plugin, ownCopy)
}

// oneOrTheOther starts an agent three times with both registrations' parts,
// and checks that each time one inserts the handover whole and in order, and
// the other nothing.
func oneOrTheOther(t *testing.T, p *fixture.Project, plugin, ownCopy registration) {
	t.Helper()
	for round := 0; round < 3; round++ {
		id := "new" + strconv.Itoa(round)
		done := startAs(t, p, id, plugin, ownCopy)
		a, b := inserted(t, done[plugin.name]), inserted(t, done[ownCopy.name])
		if len(a) > 0 == (len(b) > 0) {
			t.Fatalf("round %d: the plugin's parts inserted %d, the own copy's %d: exactly one should; errors.log:\n%s",
				round, len(a), len(b), errorsLogged(p))
		}
		winner := done[plugin.name]
		if len(b) > 0 {
			winner = done[ownCopy.name]
		}
		pieces := parts.Cut(p.Rendering())
		if got := keys(inserted(t, winner)); len(got) != len(pieces) || !inOrder(t, p, id, upTo(len(pieces))) || !observedInOrder(winner, upTo(len(pieces))) {
			t.Errorf("round %d: the handover went in as parts %v, in order: %v; errors.log:\n%s",
				round, got, inOrder(t, p, id, upTo(len(pieces))) && observedInOrder(winner, upTo(len(pieces))), errorsLogged(p))
		}
	}
	if got := p.Renders(); len(got) != 1 {
		t.Errorf("rendered %d times for three starts of two registrations", len(got))
	}
}

// TestEitherRegistrationGivesTheSameHandover: with the plugin blocked, the
// settings' parts alone do the work; with the plugin alone, the same comes
// out.
func TestEitherRegistrationGivesTheSameHandover(t *testing.T) {
	p := fixture.New(t, 600)
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	plugin, ownCopy := registrations(p)
	alone := inserted(t, startAs(t, p, "via-plugin", plugin)[plugin.name])
	settings := inserted(t, startAs(t, p, "via-settings", ownCopy)[ownCopy.name])
	if len(alone) == 0 || len(alone) != len(settings) {
		t.Fatalf("the plugin alone inserted %d parts, the settings alone %d", len(alone), len(settings))
	}
	for part, text := range alone {
		if settings[part] != text {
			t.Errorf("part %d differs between the registrations", part)
		}
	}
}

// TestTurnedOffForTheProjectTheSettingsStandDown: off means off, wherever
// it's said for the project, for the settings' entries and for any other
// that does the work, such as an organisation's: Claude Code runs those
// whether or not the plugin is on.
func TestTurnedOffForTheProjectTheSettingsStandDown(t *testing.T) {
	p := fixture.New(t, 600)
	p.Define("builder", "", "")
	p.Agent("old", "builder", true, nil, 0)
	other, ownCopy := registrations(p)
	os.WriteFile(filepath.Join(p.Project, ".claude", "settings.local.json"),
		[]byte(`{"enabledPlugins": {"pipefall@pipefall": false}}`), 0o644)
	if got := inserted(t, startAs(t, p, "new", ownCopy)[ownCopy.name]); len(got) != 0 {
		t.Errorf("turned off for the project, the settings' parts inserted %d", len(got))
	}
	if got := inserted(t, startAs(t, p, "newer", other)[other.name]); len(got) != 0 {
		t.Errorf("turned off for the project, another registration's parts inserted %d", len(got))
	}
}
