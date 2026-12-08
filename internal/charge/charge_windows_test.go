package charge

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// holdUnshared opens path as Windows does mid-rename, or a scanner might,
// sharing it with no one, and lets go after d.
func holdUnshared(t *testing.T, path string, d time.Duration) {
	t.Helper()
	name, _ := syscall.UTF16PtrFromString(path)
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(d, func() { syscall.CloseHandle(h) })
}

// TestARenderingHeldForAMomentIsRead: the parts read the rendering the
// moment it is put in place, when Windows can refuse to open it for a moment
// ("being used by another process"). Parts that read it then once failed,
// and their pieces were missing.
func TestARenderingHeldForAMomentIsRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent-old-last3.md")
	if err := os.WriteFile(path, []byte("the rendering\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	holdUnshared(t, path, 300*time.Millisecond)
	if got, err := ReadPlaced(path); err != nil || got != "the rendering\n" {
		t.Errorf("ReadPlaced: %q, %v", got, err)
	}
	if _, err := ReadPlaced(path + ".none"); err == nil {
		t.Error("a rendering that isn't there was read")
	}
}
