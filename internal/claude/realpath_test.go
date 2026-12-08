package claude

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// links makes, in base, a link of each kind this machine can make to
// target: a symbolic link, absolute and relative, and on Windows a junction.
func links(t *testing.T, base, target string) map[string]string {
	t.Helper()
	made := map[string]string{}
	if err := os.Symlink(target, filepath.Join(base, "symbolic link")); err == nil {
		made["a symbolic link"] = filepath.Join(base, "symbolic link")
	} else {
		t.Logf("no symbolic link here: %v", err)
	}
	if rel, err := filepath.Rel(base, target); err == nil && os.Symlink(rel, filepath.Join(base, "relative link")) == nil {
		made["a relative symbolic link"] = filepath.Join(base, "relative link")
	}
	if runtime.GOOS == "windows" {
		made["a junction"] = junction(t, filepath.Join(base, "junction"), target)
	}
	if len(made) == 0 {
		t.Skip("no links can be made here")
	}
	return made
}

// TestRealPathFollowsLinks: a folder reached through a link is the folder
// it leads to, as Claude Code takes the folder it starts in, and so is a
// path below it, even a part that doesn't exist yet.
func TestRealPathFollowsLinks(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "the project")
	if err := os.MkdirAll(filepath.Join(target, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	want := RealPath(target)
	if !filepath.IsAbs(want) || filepath.Base(want) != "the project" {
		t.Fatalf("RealPath(%q) = %q", target, want)
	}
	for kind, link := range links(t, base, target) {
		for _, c := range []struct{ in, want string }{
			{link, want},
			{filepath.Join(link, "sub"), filepath.Join(want, "sub")},
			{filepath.Join(link, "not yet", "made"), filepath.Join(want, "not yet", "made")},
		} {
			if got := RealPath(c.in); got != c.want {
				t.Errorf("through %s: RealPath(%q) = %q, want %q", kind, c.in, got, c.want)
			}
		}
		if got := ProjectDir(link); got != want {
			t.Errorf("through %s: ProjectDir(%q) = %q, want %q", kind, link, got, want)
		}
	}
}

// junction makes link a Windows junction to target, as `mklink /J` does.
func junction(t *testing.T, link, target string) string {
	t.Helper()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v %s", err, out)
	}
	return link
}

// TestRealPathMakesARelativePathAbsolute: a relative path is taken from the
// folder the program runs in.
func TestRealPathMakesARelativePathAbsolute(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.Mkdir("here", 0o755); err != nil {
		t.Fatal(err)
	}
	if got, want := RealPath("here"), filepath.Join(RealPath(dir), "here"); got != want {
		t.Errorf("RealPath(here) = %q, want %q", got, want)
	}
}
