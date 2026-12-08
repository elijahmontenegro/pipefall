package claude

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// shortName is the 8.3 short name Windows gives path, or path itself when
// its volume makes none.
func shortName(t *testing.T, path string) string {
	t.Helper()
	long, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, syscall.MAX_PATH)
	n, err := syscall.GetShortPathName(long, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) > len(buf) {
		t.Fatalf("GetShortPathName(%q): %v", path, err)
	}
	return syscall.UTF16ToString(buf[:n])
}

// TestRealPathKeepsShortNamesAndCase: on Windows, Claude Code (2.1.339,
// started in each spelling of one folder) follows links and junctions but
// keeps an 8.3 short name short and a letter's case as typed, and names the
// project's folder after that. A GitHub runner's TEMP is such a short name.
func TestRealPathKeepsShortNamesAndCase(t *testing.T) {
	base := t.TempDir()
	long := filepath.Join(base, "a long project name")
	if err := os.Mkdir(long, 0o755); err != nil {
		t.Fatal(err)
	}
	upper := filepath.Join(base, "A LONG PROJECT NAME")
	if got := RealPath(upper); filepath.Base(got) != "A LONG PROJECT NAME" {
		t.Errorf("RealPath(%q) = %q: the case changed", upper, got)
	}
	short := filepath.Join(base, filepath.Base(shortName(t, long)))
	if strings.EqualFold(short, long) {
		t.Log("this volume makes no 8.3 names; the short name isn't tested")
		return
	}
	got := RealPath(short)
	if filepath.Base(got) != filepath.Base(short) {
		t.Errorf("RealPath(%q) = %q: the short name was spelt out", short, got)
	}
	if ProjectKey(got) == ProjectKey(RealPath(long)) {
		t.Errorf("a short name and its long name gave one key, %s", ProjectKey(got))
	}
	// Through a junction, the junction's target as it is written.
	j := junction(t, filepath.Join(base, "j"), short)
	if got := RealPath(j); got != RealPath(short) {
		t.Errorf("RealPath(%q) = %q, want the junction's target %q", j, got, RealPath(short))
	}
}
