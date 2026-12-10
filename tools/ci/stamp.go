package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// epoch is the day every stamped time is counted from: long past, so that Go
// never takes a stamped file for one just written, which it won't cache.
var epoch = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// timeOf is the time a git object id gives a file or a folder: epoch, and as
// many seconds after it as the id's first seven hex digits make (up to about
// eight and a half years). The same content always gets the same time, and
// other content, with all but certainty, another.
func timeOf(oid string) (time.Time, error) {
	if len(oid) < 7 {
		return time.Time{}, fmt.Errorf("%q is no object id", oid)
	}
	n, err := strconv.ParseUint(oid[:7], 16, 32)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is no object id", oid)
	}
	return epoch.Add(time.Duration(n) * time.Second), nil
}

// stamp sets the time of every file and folder HEAD tracks in the work tree
// that holds dir, and of its root, from their object ids. Go's test cache
// knows a file a test opens by its size and its time, and a folder by its
// entries' names, sizes and times; a checkout makes them all new.
func stamp(dir string) error {
	top, err := command("git", "-C", dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return fmt.Errorf("not in a git work tree: %v", err)
	}
	root := filepath.FromSlash(strings.TrimSpace(top))
	tree, err := command("git", "-C", root, "rev-parse", "HEAD^{tree}")
	if err != nil {
		return err
	}
	listing, err := command("git", "-C", root, "ls-tree", "-r", "-t", "-z", "--full-tree", "HEAD")
	if err != nil {
		return err
	}
	set := func(path, oid string, folder bool) error {
		info, err := os.Lstat(path)
		if err != nil || info.IsDir() != folder || info.Mode()&os.ModeSymlink != 0 {
			return nil // not there as HEAD has it: left as it is
		}
		at, err := timeOf(oid)
		if err != nil {
			return err
		}
		return os.Chtimes(path, at, at)
	}
	for _, entry := range strings.Split(listing, "\x00") {
		meta, path, ok := strings.Cut(entry, "\t")
		if !ok {
			continue
		}
		fields := strings.Fields(meta) // mode, type, object id
		if len(fields) != 3 || fields[0] == "120000" || fields[1] == "commit" {
			continue
		}
		if err := set(filepath.Join(root, filepath.FromSlash(path)), fields[2], fields[1] == "tree"); err != nil {
			return err
		}
	}
	return set(root, strings.TrimSpace(tree), true)
}
