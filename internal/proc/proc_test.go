package proc

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMain lets the test binary run as a process to wait for: it records
// itself and lives for a while.
func TestMain(m *testing.M) {
	if out := os.Getenv("PIPEFALL_TEST_RECORD"); out != "" {
		os.WriteFile(out+".tmp", []byte(Self().String()), 0o644)
		os.Rename(out+".tmp", out)
		time.Sleep(1500 * time.Millisecond)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestParseReadsBothForms(t *testing.T) {
	if p, ok := Parse("123 456"); !ok || p != (Process{123, 456}) {
		t.Errorf("Parse: %v %v", p, ok)
	}
	if p, ok := Parse("123"); !ok || p != (Process{123, 0}) {
		t.Errorf("Parse of a bare id: %v %v", p, ok)
	}
	for _, s := range []string{"", "x", "1 2 3", "-4", "5 x"} {
		if _, ok := Parse(s); ok {
			t.Errorf("Parse(%q) took it", s)
		}
	}
	if p, _ := Parse(Self().String()); p != Self() {
		t.Error("Self does not read back")
	}
}

func TestWaitWaitsForTheProcessToEnd(t *testing.T) {
	self, _ := os.Executable()
	record := filepath.Join(t.TempDir(), "child")
	cmd := exec.Command(self)
	cmd.Env = append(os.Environ(), "PIPEFALL_TEST_RECORD="+record)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan time.Time, 1)
	go func() { cmd.Wait(); ended <- time.Now() }()
	var child Process
	for deadline := time.Now().Add(30 * time.Second); ; {
		if data, err := os.ReadFile(record); err == nil {
			child, _ = Parse(string(data))
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the child never recorded itself")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "linux" {
		if child.Start == 0 {
			t.Error("no start time recorded")
		}
	}
	child.Wait(30 * time.Second)
	waited := time.Now()
	select {
	case at := <-ended:
		if at.After(waited.Add(500 * time.Millisecond)) {
			t.Error("Wait returned before the process ended")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the process did not end")
	}
}

// TestWaitPassesOverAReusedID: a live process with the recorded id but another
// start time is not the process recorded, and is not waited on.
func TestWaitPassesOverAReusedID(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("start times are not known here")
	}
	me := Self()
	someoneElse := Process{PID: me.PID, Start: me.Start + 1}
	began := time.Now()
	someoneElse.Wait(5 * time.Second)
	if took := time.Since(began); took > time.Second {
		t.Errorf("waited %s on a process that is not the one recorded", took)
	}
	if someoneElse.Alive() {
		t.Error("a process with the id and another start time is taken for the one recorded")
	}
}

// TestRecordedKnowsTheProcessByItsStart: a session Claude Code lists is alive
// while the process it names runs, and that process is the one that started
// when the list says: a new process given the same id is not it, and a start
// that can't be compared is no match.
func TestRecordedKnowsTheProcessByItsStart(t *testing.T) {
	me := Self()
	if me.Start != 0 {
		start := strconv.FormatUint(me.Start, 10)
		if !Recorded(me.PID, start) {
			t.Errorf("this process, by the start the system gives it (%s), is not running", start)
		}
		if other := strconv.FormatUint(me.Start+1, 10); Recorded(me.PID, other) {
			t.Error("another process with this id is taken for this one")
		}
	}
	if runtime.GOOS != "windows" {
		cmd := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(me.PID))
		cmd.Env = append(os.Environ(), "LC_ALL=C", "TZ=UTC")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("ps: %v", err)
		}
		start := strings.TrimSpace(string(out))
		if !Recorded(me.PID, start) {
			t.Errorf("this process, by the start ps gives it (%q), is not running", start)
		}
		at, err := time.Parse(psLayout, start)
		if err != nil {
			t.Fatalf("ps gives %q: %v", start, err)
		}
		if Recorded(me.PID, at.Add(-time.Hour).Format(psLayout)) {
			t.Error("a process that started an hour before is taken for this one")
		}
	}
	for _, start := range []string{"", "0", "yesterday", "-5"} {
		if Recorded(me.PID, start) {
			t.Errorf("a start of %q is taken for this process's", start)
		}
	}
	if Recorded(0, "1") || Recorded(-1, "1") {
		t.Error("no process has the id 0 or -1")
	}
}

// psLayout is how ps prints a start in the C locale.
const psLayout = "Mon Jan _2 15:04:05 2006"

func TestAliveUntilTheProcessEnds(t *testing.T) {
	if !Self().Alive() {
		t.Fatal("this process is not alive")
	}
	self, _ := os.Executable()
	record := filepath.Join(t.TempDir(), "child")
	cmd := exec.Command(self)
	cmd.Env = append(os.Environ(), "PIPEFALL_TEST_RECORD="+record)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var child Process
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if data, err := os.ReadFile(record); err == nil {
			child, _ = Parse(string(data))
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the child never recorded itself")
		}
	}
	if !child.Alive() {
		t.Error("a running child is not alive")
	}
	cmd.Wait()
	if child.Alive() {
		t.Error("a child that has ended is alive")
	}
}
