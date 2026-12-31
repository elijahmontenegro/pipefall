package health

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/proc"
	"github.com/elijahmontenegro/pipefall/internal/release"
)

func setup(t *testing.T) {
	t.Helper()
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("PIPEFALL_STATE", "")
	selfWas, versionWas := own.Self, release.Version
	t.Cleanup(func() { own.Self, release.Version, fault = selfWas, versionWas, nil })
	fault = nil
}

// put writes a note as a run of version would leave it.
func put(t *testing.T, version, name string, n note) {
	os.MkdirAll(Dir(version), 0o755)
	data, _ := json.Marshal(n)
	if err := os.WriteFile(filepath.Join(Dir(version), name), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestARunOnTrialIsNoted(t *testing.T) {
	setup(t)
	since := time.Now().UTC()
	own.Write(own.Record{Version: "0.3.0", Previous: "0.2.0", OnTrial: &since})
	release.Version = "0.3.0"

	// Not the own copy: nothing is noted.
	own.Self = func() string { return filepath.Join(t.TempDir(), "plugin", "pipefall") }
	Watch("handover")()
	if _, err := os.Stat(Dir("0.3.0")); !os.IsNotExist(err) {
		t.Error("the plugin's binary noted a run")
	}

	own.Self = func() string { return own.Binary("0.3.0") }
	ended := Watch("handover")
	if notes, _ := filepath.Glob(filepath.Join(Dir("0.3.0"), "*.run")); len(notes) != 1 {
		t.Fatalf("a run under way should be noted once: %v", notes)
	}
	ended()
	if v, why := Judge("0.3.0", since, time.Now()); v != Undecided || !strings.Contains(why, "1 runs ended well") {
		t.Errorf("one run that ended well: %v %s", v, why)
	}
	ended = Watch("restore")
	Fault(errors.New("panic: something\nstack"))
	ended()
	if v, why := Judge("0.3.0", since, time.Now()); v != Failed || !strings.Contains(why, "(restore) failed: panic: something") {
		t.Errorf("a run that panicked: %v %s", v, why)
	}

	// The version before isn't on trial: its runs are not noted.
	Clear("0.3.0")
	release.Version = "0.2.0"
	own.Self = func() string { return own.Binary("0.2.0") }
	Watch("upkeep")()
	if _, err := os.Stat(Dir("0.2.0")); !os.IsNotExist(err) {
		t.Error("a version not on trial noted a run")
	}
}

// TestARunWithEveryMessageIsNotedOnlyWhereItFails: a hundred that end well, and one that is
// stopped, leave nothing and prove nothing; one that fails is noted, and fails the version.
// Where no version is on trial, that isn't noted either.
func TestARunWithEveryMessageIsNotedOnlyWhereItFails(t *testing.T) {
	setup(t)
	since := time.Now().UTC().Add(-2 * Week)
	record := own.Record{Version: "0.3.0", Previous: "0.2.0", OnTrial: &since}
	own.Write(record)
	release.Version = "0.3.0"
	own.Self = func() string { return own.Binary("0.3.0") }
	for range 100 {
		WatchFaults("tell")()
	}
	WatchFaults("tell") // stopped before it ended
	if _, err := os.Stat(Dir("0.3.0")); !os.IsNotExist(err) {
		t.Errorf("runs that ended well were noted: %v", err)
	}
	if v, why := Judge("0.3.0", since, time.Now()); v != Undecided {
		t.Errorf("messages alone, over two weeks: %v %s", v, why)
	}
	ended := WatchFaults("tell")
	Fault(errors.New("panic: something\nstack"))
	record.OnTrial = nil
	own.Write(record)
	ended()
	if _, err := os.Stat(Dir("0.3.0")); !os.IsNotExist(err) {
		t.Errorf("with no version on trial, a failure was noted: %v", err)
	}
	record.OnTrial = &since
	own.Write(record)
	ended()
	if v, why := Judge("0.3.0", since, time.Now()); v != Failed || !strings.Contains(why, "(tell) failed: panic: something") {
		t.Errorf("one that panicked: %v %s", v, why)
	}
}

func TestJudge(t *testing.T) {
	setup(t)
	now := time.Now()
	gone := proc.Process{PID: 1 << 22, Start: 1} // no such process
	alive := proc.Self()
	name := func(p proc.Process) string { return strings.ReplaceAll(p.String(), " ", "-") }
	oks := func(version string, n int) {
		for i := 0; i < n; i++ {
			put(t, version, name(proc.Process{PID: 100 + i, Start: 1})+".ok", note{Command: "handover"})
		}
	}
	long := now.Add(-time.Minute)

	oks("a", Runs)
	if v, _ := Judge("a", now.Add(-2*time.Hour), now); v != Undecided {
		t.Error("ten good runs within a day: proven too soon")
	}
	if v, _ := Judge("a", now.Add(-Day), now); v != Proven {
		t.Error("ten good runs over a day: not proven")
	}
	oks("b", 1)
	if v, _ := Judge("b", now.Add(-Day), now); v != Undecided {
		t.Error("one good run over a day: proven too soon")
	}
	if v, _ := Judge("b", now.Add(-Week), now); v != Proven {
		t.Error("one good run over a week: not proven")
	}
	oks("c", Runs)
	put(t, "c", name(gone)+".run", note{Command: "handover", Started: long})
	if v, why := Judge("c", now.Add(-Week), now); v != Failed || !strings.Contains(why, "never ended") {
		t.Errorf("a run whose process is gone: %v %s", v, why)
	}
	oks("d", Runs)
	put(t, "d", name(alive)+".run", note{Command: "handover", Started: long})
	put(t, "d", name(gone)+".run", note{Command: "restore prepare", Started: long})
	put(t, "d", "1-2.run", note{Command: "upkeep", Started: now})
	if v, why := Judge("d", now.Add(-Day), now); v != Proven {
		t.Errorf("a run still going, a render stopped with its session, a run just begun: %v %s", v, why)
	}
}
