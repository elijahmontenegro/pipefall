package own

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// TestMain lets the test binary run as a program that waits until its input
// closes: a copy of pipefall's program that runs while it is installed again. The
// tests have a Claude home of their own for as long as they run, whatever one leaves
// running: without it, what outlived a test wrote over the record of the pipefall
// installed on this machine.
func TestMain(m *testing.M) {
	if os.Getenv("PIPEFALL_TEST_ROLE") == "run" {
		os.Stdout.WriteString("running\n")
		bufio.NewReader(os.Stdin).ReadString('\n')
		os.Exit(0)
	}
	home, err := os.MkdirTemp("", "pipefall-own-")
	if err != nil {
		panic(err)
	}
	os.Setenv("CLAUDE_CONFIG_DIR", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

// TestAProgramThatRunsIsReplaced: the same version installed again over a
// copy that runs, as from a plugin of that version, goes in; Windows refuses
// to replace a running program, so it goes aside, and once it no longer runs
// it is taken away.
func TestAProgramThatRunsIsReplaced(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "pipefall.exe")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(dst)
	cmd.Env = append(os.Environ(), "PIPEFALL_TEST_ROLE=run")
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { stdin.Close(); cmd.Wait() }()
	if line, _ := bufio.NewReader(stdout).ReadString('\n'); line != "running\n" {
		t.Fatalf("the copy didn't start: %q", line)
	}

	staging := dst + ".installing-1"
	os.WriteFile(staging, []byte("the new program"), 0o755)
	if runtime.GOOS == "windows" {
		if err := os.Rename(staging, dst); err == nil {
			t.Fatal("Windows replaced a running program: this test shows nothing here")
		}
	}
	if err := Replace(staging, dst); err != nil {
		t.Fatalf("a running program was not replaced: %v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "the new program" {
		t.Errorf("in its place: %q", got)
	}
	asides, _ := filepath.Glob(filepath.Join(dir, "pipefall.exe.old-*"))
	if runtime.GOOS == "windows" && len(asides) != 1 {
		t.Fatalf("asides: %v", asides)
	}
	ClearAsides(dir)
	if left, _ := filepath.Glob(filepath.Join(dir, "pipefall.exe.old-*")); runtime.GOOS == "windows" && len(left) != 1 {
		t.Error("an aside that still runs was taken away, or could be")
	}
	stdin.Close()
	cmd.Wait()
	ClearAsides(dir)
	if left, _ := filepath.Glob(filepath.Join(dir, "*.old-*")); len(left) > 0 {
		t.Errorf("asides left once nothing runs them: %v", left)
	}
	// Where nothing runs it, the program is replaced in place, nothing aside.
	os.WriteFile(staging, []byte("a newer one"), 0o755)
	if err := Replace(staging, dst); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.old-*")); len(left) > 0 {
		t.Errorf("an aside where none was needed: %v", left)
	}
}
