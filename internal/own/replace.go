package own

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Replace puts the file at staging in dst's place. Windows refuses to replace
// a program while it runs ("Access is denied"), as pipefall's installed
// program can be when the same version is installed again, but it lets one be
// renamed: so where the rename fails and dst is there, dst is moved aside
// first, as dst.old-N, and the new file goes in. ClearAsides takes the old one
// away once nothing runs it.
func Replace(staging, dst string) error {
	err := os.Rename(staging, dst)
	if err == nil {
		return nil
	}
	if _, statErr := os.Lstat(dst); statErr != nil {
		return err
	}
	aside := fmt.Sprintf("%s.old-%d", dst, time.Now().UnixNano())
	if os.Rename(dst, aside) != nil {
		return err
	}
	if err := os.Rename(staging, dst); err != nil {
		os.Rename(aside, dst)
		return err
	}
	return nil
}

// ClearAsides takes away, in each folder, the files Replace moved aside that
// nothing runs any more: Windows refuses to delete one that runs, which stays
// for a later run.
func ClearAsides(dirs ...string) {
	for _, dir := range dirs {
		found, _ := filepath.Glob(filepath.Join(dir, "*.old-*"))
		for _, path := range found {
			os.Remove(path)
		}
	}
}

// Asides are the folders Replace may leave a file aside in: pipefall's own
// folder, where the stable copy is, and each version's.
func Asides() []string {
	versions, _ := filepath.Glob(filepath.Join(Dir(), "bin", "*"))
	return append([]string{Dir()}, versions...)
}
