package own

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// homeLink makes link lead to target: a symbolic link where this machine
// can make one, else on Windows a junction.
func homeLink(t *testing.T, link, target string) {
	t.Helper()
	if err := os.Symlink(target, link); err == nil {
		return
	}
	if runtime.GOOS != "windows" {
		t.Skip("no symbolic link can be made here")
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v %s", err, out)
	}
}

// TestOneFileThroughALinkedHome: Claude's home reached through a link, as a
// person who keeps ~/.claude in a dotfiles folder has it. The running binary
// names itself with the link followed, and is still pipefall's own copy, and
// one file is one however it is reached.
func TestOneFileThroughALinkedHome(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "dotfiles", "claude")
	binary := filepath.Join(real, "pipefall", "bin", "0.3.0", "pipefall")
	if err := os.MkdirAll(filepath.Dir(binary), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binary, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, ".claude")
	homeLink(t, link, real)
	t.Setenv("CLAUDE_CONFIG_DIR", link)

	viaLink := filepath.Join(link, "pipefall", "bin", "0.3.0", "pipefall")
	for _, c := range []struct {
		what string
		got  bool
		want bool
	}{
		{"Mine(the binary by its real path)", Mine(binary), true},
		{"Mine(the binary through the link)", Mine(viaLink), true},
		{"Same(the two)", Same(binary, viaLink), true},
		{"Same(the binary, a binary not yet made beside it)", Same(binary, filepath.Join(real, "pipefall", "bin", "0.3.1", "pipefall")), false},
		{"Within(a folder not yet made, through the link)", Within(filepath.Join(real, "skills", "new"), link), true},
		{"Within(the home, itself)", Within(real, link), false},
		{"Mine(a binary in another home)", Mine(filepath.Join(base, "other", "pipefall", "bin", "0.3.0", "pipefall")), false},
		{"Same(a relative path, the binary)", Same("pipefall", binary), false},
		{"Mine(a command that isn't a path)", Mine("pipefall upkeep"), false},
	} {
		if c.got != c.want {
			t.Errorf("%s = %v, want %v", c.what, c.got, c.want)
		}
	}
}

// TestAProjectsPlaceIsInTheSharedStateFolder: every registration keeps a project's
// files in one folder of the state folder, whatever CLAUDE_PLUGIN_DATA says, named
// after Claude Code's folder of the project's sessions; a tool's --data still wins.
func TestAProjectsPlaceIsInTheSharedStateFolder(t *testing.T) {
	config := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	t.Setenv("CLAUDE_PLUGIN_DATA", filepath.Join(config, "plugins", "data", "pipefall-pipefall"))
	sessions := filepath.Join(config, "projects", "-work-app")
	if got, want := Place("", sessions), filepath.Join(config, "pipefall", "state", "-work-app"); got != want {
		t.Errorf("the place is %q, want %q", got, want)
	}
	if got, want := Place(filepath.Join(config, "given"), sessions), filepath.Join(config, "given", "-work-app"); got != want {
		t.Errorf("in a folder given: %q, want %q", got, want)
	}
}
