package own

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestOneFileByItsShortName: Claude's home named by an 8.3 short name, as a
// GitHub runner's TEMP is, while the running binary names itself by the
// long one: the binary is pipefall's own, and the two are one file.
func TestOneFileByItsShortName(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "a long home name")
	binary := filepath.Join(home, "pipefall", "bin", "0.3.0", "pipefall.exe")
	if err := os.MkdirAll(filepath.Dir(binary), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binary, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	long, _ := syscall.UTF16PtrFromString(home)
	buf := make([]uint16, syscall.MAX_PATH)
	n, err := syscall.GetShortPathName(long, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) > len(buf) {
		t.Fatalf("GetShortPathName: %v", err)
	}
	short := filepath.Join(base, filepath.Base(syscall.UTF16ToString(buf[:n])))
	if strings.EqualFold(short, home) {
		t.Skip("this volume makes no 8.3 names")
	}
	t.Setenv("CLAUDE_CONFIG_DIR", short)
	if !Mine(binary) {
		t.Errorf("Mine(%q) with the home at %q: false", binary, short)
	}
	if !Same(binary, filepath.Join(short, "pipefall", "bin", "0.3.0", "pipefall.exe")) {
		t.Error("a binary by its long name and by its short name are two")
	}
	if !Same(strings.ToUpper(binary), binary) {
		t.Error("case made two files of one")
	}
}
