package claude

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/proc"
)

// listed writes a session into Claude Code's list, as it writes one, with a
// process and its start.
func listed(t *testing.T, session string, pid int, start any) {
	t.Helper()
	if err := os.MkdirAll(SessionsList(), 0o700); err != nil {
		t.Fatal(err)
	}
	record := map[string]any{"pid": pid, "sessionId": session, "cwd": "/work/repo", "startedAt": 1796083200000,
		"version": "2.1.354", "kind": "interactive", "entrypoint": "cli", "status": "idle"}
	if start != nil {
		record["procStart"] = start
	}
	data, _ := json.Marshal(record)
	if err := os.WriteFile(filepath.Join(SessionsList(), fmt.Sprintf("%d.json", pid)), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// started is this process's start as Claude Code records one here: the
// system's own units, or, where they aren't known, as ps prints it.
func started(t *testing.T) string {
	t.Helper()
	if start := proc.Self().Start; start != 0 {
		return strconv.FormatUint(start, 10)
	}
	cmd := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(os.Getpid()))
	cmd.Env = append(os.Environ(), "LC_ALL=C", "TZ=UTC")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("ps on %s: %v", runtime.GOOS, err)
	}
	return strings.TrimSpace(string(out))
}

// TestASessionIsLiveWhileItsProcessRuns: a session is live while the process
// Claude Code lists it with runs. One whose process was killed, its file left
// behind and its id maybe another process's now, is not; nor is one with no
// file, or a file that says nothing to compare. A .key file is never read.
func TestASessionIsLiveWhileItsProcessRuns(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	if Live("one") {
		t.Error("with no list, a session is live")
	}
	listed(t, "one", os.Getpid(), started(t))
	if !Live("one") {
		t.Error("a session whose process runs is not live")
	}
	if Live("two") || Live("") {
		t.Error("a session not listed is live")
	}
	listed(t, "one", os.Getpid(), "1")
	if runtime.GOOS == "windows" || runtime.GOOS == "linux" {
		if Live("one") {
			t.Error("another process that was given the id is taken for the session's")
		}
	}
	listed(t, "one", os.Getpid(), nil)
	if Live("one") {
		t.Error("a session whose process's start isn't known is live")
	}
	listed(t, "one", 1<<30, started(t))
	if Live("one") {
		t.Error("a session whose process is gone is live")
	}
	os.WriteFile(filepath.Join(SessionsList(), "7.json"), []byte("{"), 0o600)
	os.WriteFile(filepath.Join(SessionsList(), "8.key"), []byte(`{"sessionId":"three","procStart":"1"}`), 0o600)
	if Live("three") {
		t.Error("a .key file was read")
	}
}
