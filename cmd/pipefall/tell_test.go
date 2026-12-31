package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/fixture"
	"github.com/elijahmontenegro/pipefall/internal/made"
	"github.com/elijahmontenegro/pipefall/internal/proc"
)

// These tests run `pipefall tell` as Claude Code runs it: a process of its own, whose
// parent is the session's. Here that is the test.

// asHook runs a program as pipefall's hook with an event, and gives what it printed and how
// it ended.
func asHook(t *testing.T, p *fixture.Project, program, event string) (out string, status int) {
	t.Helper()
	cmd := exec.Command(program, "tell")
	cmd.Env = append(p.Environ(), "PIPEFALL_TEST_AS=pipefall")
	cmd.Stdin = strings.NewReader(event)
	data, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return string(data), cmd.ProcessState.ExitCode()
}

// copyOf is this test's program at a path of its own, as another registration runs it.
func copyOf(t *testing.T, path string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	from, err := os.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	defer from.Close()
	to, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(to, from); err != nil {
		t.Fatal(err)
	}
	if err := to.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestTellAsClaudeCodeRunsIt: it ends with the status 0 whatever it is given; it tells this
// copy of a session, which started it, from the other; and of two registrations that run
// at once, one speaks.
func TestTellAsClaudeCodeRunsIt(t *testing.T) {
	p := fixture.New(t, 0)
	p.Define("builder", "", "")
	message := func(n int) string {
		return fmt.Sprintf(`{"hook_event_name":"UserPromptSubmit","session_id":"s1","prompt_id":"p%d","cwd":"","prompt":"Go on."}`, n)
	}
	start := fmt.Sprintf(`{"hook_event_name":"PreToolUse","session_id":"s1","transcript_path":%q,"tool_name":"Agent","tool_input":{"subagent_type":"builder","prompt":"Build."},"tool_use_id":"toolu_1"}`,
		filepath.ToSlash(filepath.Join(p.Folder, "s1.jsonl")))
	person, organisation := copyOf(t, filepath.Join(t.TempDir(), "pipefall-person.exe")), copyOf(t, filepath.Join(t.TempDir(), "pipefall-organisation.exe"))
	p.Live("s1")
	for _, event := range []string{message(0), start, "", "{", "null", `{"hook_event_name":"PreToolUse","tool_name":"SendMessage","tool_input":[]}`} {
		if out, status := asHook(t, p, person, event); status != 0 || out != "" {
			t.Errorf("with nothing to say of %q, it exits with %d and prints %q", event, status, out)
		}
	}
	if _, err := os.Stat(p.Data); !os.IsNotExist(err) {
		t.Errorf("with nothing to say, it left something in the state folder: %v", err)
	}

	other, _ := fixture.Another(t)
	p.List("s1", other, nil)
	for n := range 4 {
		var said [2]string
		var both sync.WaitGroup
		for i, program := range []string{person, organisation} {
			both.Go(func() { said[i], _ = asHook(t, p, program, message(n+1)) })
		}
		both.Wait()
		if said[0] != "" && said[1] != "" || !strings.Contains(said[0]+said[1], fmt.Sprintf(": the other copy is process %d. It has", other.PID)) {
			t.Errorf("message %d: the one says\n%s\nand the other\n%s", n+1, said[0], said[1])
		}
	}
	if out, status := asHook(t, p, person, start); status != 0 || !strings.Contains(out, `"permissionDecision": "deny"`) || !strings.Contains(out, fmt.Sprintf("The other copy is process %d, which may", other.PID)) {
		t.Errorf("an agent's start: %d %s", status, out)
	}
	os.Remove(p.Entry(other))

	made.Agent(t, p.Folder, "s1", "a1b2c3", "builder", p.Real).Asked("Dig the well.").Said("Digging.")
	if out, status := asHook(t, p, person, start); status != 0 || strings.Contains(out, "permissionDecision") || !strings.Contains(out, "Another agent of this charge is at work: `a1b2c3`, which this session started.") {
		t.Errorf("with one at work: %d %s", status, out)
	}
	if proc.Self().PID == other.PID {
		t.Fatal("the test is its own other copy")
	}
}

// TestAFaultNothingRecoversFromBlocksNothing: where a goroutine panics, or the memory is
// full, Go ends a program with the status 2, which blocks the person's message. Here it is
// ended by a signal instead, wherever there are signals.
func TestAFaultNothingRecoversFromBlocksNothing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Go gives Windows the status 2, whatever it is asked")
	}
	self, _ := os.Executable()
	cmd := exec.Command(self, "tell")
	cmd.Env = append(os.Environ(), "PIPEFALL_TEST_AS=faulty", "CLAUDE_CONFIG_DIR="+t.TempDir())
	stdin, err := cmd.StdinPipe() // kept open: it waits for the event
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	var said bytes.Buffer
	cmd.Stderr = &said
	err = cmd.Run()
	if err == nil || cmd.ProcessState.ExitCode() == 2 || !strings.Contains(said.String(), "made to fail") {
		t.Errorf("it ends with %v, the status %d, saying %.300s", err, cmd.ProcessState.ExitCode(), said.String())
	}
}
