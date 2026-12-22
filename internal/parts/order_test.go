package parts

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/proc"
)

// ended is a process that has ended.
func ended(t *testing.T) proc.Process {
	t.Helper()
	self, _ := os.Executable()
	cmd := exec.Command(self, "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	// A start time no process has, so that another process given the id is
	// not taken for it.
	return proc.Process{PID: cmd.ProcessState.Pid(), Start: 1}
}

// shorten makes Wait shorter for one test.
func shorten(t *testing.T, wait time.Duration) {
	was := Wait
	Wait = wait
	t.Cleanup(func() { Wait = was })
}

// TestAMarkerIsTakenOnlyWhole: a part never follows a marker it reads half
// written. "54" of "54321 0" names another process, one long gone, and the
// part after it went in at once, out of order, with nothing logged.
func TestAMarkerIsTakenOnlyWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "k.part1.pid")
	got := make(chan proc.Process, 1)
	go func() {
		p, _ := entered(path, time.Now().Add(time.Hour))
		got <- p
	}()
	for _, partial := range []string{"", "54", "shut", "54321 0"} {
		if err := os.WriteFile(path, []byte(partial), 0o644); err != nil {
			t.Fatal(err)
		}
		time.Sleep(150 * time.Millisecond)
		select {
		case p := <-got:
			t.Fatalf("a marker holding %q was taken, as %+v", partial, p)
		default:
		}
	}
	self := proc.Self()
	os.WriteFile(path, []byte(self.String()+"\n"), 0o644)
	select {
	case p := <-got:
		if p != self {
			t.Errorf("the whole marker was taken as %+v, want %+v", p, self)
		}
	case <-time.After(5 * time.Second):
		t.Error("the whole marker was never taken")
	}
}

// TestAPartGoesInOnce: a part's place is taken once, whoever comes to it: a second
// part of its number finds that it has gone in, or, where the part after it gave
// up waiting, that it is shut out; and so it stays once every part is in and the
// markers are gone.
func TestAPartGoesInOnce(t *testing.T) {
	folder := t.TempDir()
	if err := Enter(folder, "k", 2); err != nil {
		t.Fatal(err)
	}
	if err := Enter(folder, "k", 2); err != ErrWentIn {
		t.Errorf("entering twice: %v, want ErrWentIn", err)
	}
	if err := Mark(marker(folder, "k", 2), shutOut); !errors.Is(err, fs.ErrExist) {
		t.Errorf("a part that entered was shut out: %v", err)
	}
	if p, out := entered(marker(folder, "k", 2), time.Now()); out || p != proc.Self() {
		t.Errorf("the part that entered first reads as %+v, shut out %v", p, out)
	}
	if err := Mark(marker(folder, "k", 1), shutOut); err != nil {
		t.Fatal(err)
	}
	if err := Enter(folder, "k", 1); err != ErrShutOut {
		t.Errorf("entering where the part after gave up: %v, want ErrShutOut", err)
	}
	Finish(folder, "k", 2)
	for part := range 3 {
		if err := Enter(folder, "k", part+1); err != ErrWentIn {
			t.Errorf("part %d, once every part is in: %v, want ErrWentIn", part+1, err)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(folder, "*")); len(left) != 1 || filepath.Base(left[0]) != "k.done" {
		t.Errorf("left behind: %v", left)
	}
	if err := Enter(folder, "another", 1); err != nil {
		t.Errorf("another event's part: %v", err)
	}
	Leave(folder, "another", 1)
	if err := Enter(folder, "another", 1); err != nil {
		t.Errorf("a place that was left is not free: %v", err)
	}
}

// TestAPartFollowsTheNearestThatSaidItsPiece: those between that ended without
// theirs, or never came, are missing, and waited for no longer than Wait in all.
func TestAPartFollowsTheNearestThatSaidItsPiece(t *testing.T) {
	folder := t.TempDir()
	shorten(t, time.Second)
	dead := ended(t).String()
	os.WriteFile(marker(folder, "k", 1), []byte(dead+"\nsaid\n"), 0o644)
	os.WriteFile(marker(folder, "k", 2), []byte(dead+"\nsaid\n"), 0o644)
	os.WriteFile(marker(folder, "k", 3), []byte(dead+"\n"), 0o644) // it died before its piece
	began := time.Now()
	if gone := Follow(folder, "k", 4); fmt.Sprint(gone) != "[3]" {
		t.Errorf("missing before part 4: %v, want [3]", gone)
	}
	if took := time.Since(began); took < AfterExit || took > 900*time.Millisecond {
		t.Errorf("a part that had taken its place and died was waited for: %s", took)
	}
	began = time.Now()
	if gone := Follow(folder, "k", 7); fmt.Sprint(gone) != "[6 5 4 3]" { // 4 to 6 never came
		t.Errorf("missing before part 7: %v, want [6 5 4 3]", gone)
	}
	if took := time.Since(began); took < time.Second || took > 3*time.Second {
		t.Errorf("three parts that never came were waited for %s, with a Wait of 1 s", took)
	}
	for _, part := range []int{4, 5, 6} {
		if err := Enter(folder, "k", part); err != ErrShutOut {
			t.Errorf("part %d, coming late: %v, want ErrShutOut", part, err)
		}
	}
	if gone := Follow(folder, "none", 3); fmt.Sprint(gone) != "[2 1]" {
		t.Errorf("with no part before it: %v, want [2 1]", gone)
	}
	if gone := Follow(folder, "none", 1); gone != nil {
		t.Errorf("the first part waits for %v", gone)
	}
}

// TestSaidIsReadWithTheMarker: a part's marker says when the part says its piece,
// and still names its process.
func TestSaidIsReadWithTheMarker(t *testing.T) {
	folder := t.TempDir()
	if err := Enter(folder, "k", 1); err != nil {
		t.Fatal(err)
	}
	Said(folder, "k", 1)
	lines, err := Marked(marker(folder, "k", 1))
	if err != nil || len(lines) != 2 || lines[0] != proc.Self().String() || lines[1] != said {
		t.Errorf("the marker: %q, %v", lines, err)
	}
	Said(folder, "k", 9) // a part with no place, as the last once it has finished
	if _, err := os.Stat(marker(folder, "k", 9)); err == nil {
		t.Error("saying a piece made a marker")
	}
}

// TestTheFirstMarkDecides: of many that would make one file, one does, and
// everyone reads what that one wrote, whole.
func TestTheFirstMarkDecides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x")
	const writers = 64
	results := make(chan error, writers)
	for n := range writers {
		go func() { results <- Mark(fmt.Sprintf("%s-%d", path, n%2), fmt.Sprintf("written by %02d", n)) }()
	}
	made := 0
	for range writers {
		switch err := <-results; {
		case err == nil:
			made++
		case !errors.Is(err, fs.ErrExist):
			t.Errorf("%v", err)
		}
	}
	if made != 2 {
		t.Errorf("two files were made %d times", made)
	}
	for n := range 2 {
		if lines, err := Marked(fmt.Sprintf("%s-%d", path, n)); err != nil || len(lines) != 1 || len(lines[0]) != len("written by 00") {
			t.Errorf("%q, %v", lines, err)
		}
	}
}

// TestInsteadKnowsEveryVersionsLine: the line said in place of a transcript, by
// this version and by each before it, and nothing that quotes one.
func TestInsteadKnowsEveryVersionsLine(t *testing.T) {
	for text, want := range map[string][2]bool{
		Late + " It is still being written, to X.": {true, false},
		Failed + " The reason is in X.":            {false, true},
		"[Your own record up to this compaction, restored by pipefall: not ready in time.] It is still being rendered into X.":             {true, false},
		"[Your own record up to this compaction, restored by pipefall: it could not be made.] The reason is in X.":                         {false, true},
		"[pipefall: your charge's handover could not be made; the reason is in pipefall's errors.log. Tell the session that started you.]": {false, true},
		"[pipefall: your charge's handover could not be made: the transcript tool is not at X. Tell the session that started you.]":        {false, true},
		"[Your own record up to this compaction, restored by pipefall: part 1 of 9]\n# Context":                                            {false, false},
		"It said: " + Late: {false, false},
		"":                 {false, false},
	} {
		if late, failed := Instead(text); [2]bool{late, failed} != want {
			t.Errorf("%q: late %v, failed %v", text, late, failed)
		}
	}
}

// TestAFileBeingTakenAwayIsStillThere: Windows keeps the name of a file that is
// deleted while someone reads it until they are done, and refuses to open it. For a
// mark, that file is there.
func TestAFileBeingTakenAwayIsStillThere(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x")
	for range 200 {
		if err := Mark(path, "one"); err != nil {
			t.Fatal(err)
		}
		over := make(chan error)
		go func() {
			_, err := Marked(path)
			over <- err
		}()
		Unmark(path)
		for range 50 { // free again in a moment, and never an error of another kind
			err := Mark(path, "two")
			if err == nil {
				break
			}
			if !errors.Is(err, fs.ErrExist) {
				t.Fatalf("a mark where a file is being taken away: %v", err)
			}
			time.Sleep(time.Millisecond)
		}
		<-over
		Unmark(path)
	}
	if err := Mark(filepath.Join(t.TempDir(), "no", "such", "folder"), "x"); err == nil || errors.Is(err, fs.ErrExist) {
		t.Errorf("a mark in a folder that isn't there: %v", err)
	}
}
