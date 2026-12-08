package claude

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// RealPath is the folder Claude Code takes a path to be when it names a
// project's folder of sessions: the path made absolute, with its links
// followed. On Windows that is symbolic links and junctions both, and every
// other part stays as written: an 8.3 short name stays short and a letter's
// case stays as it was typed, as Claude Code keeps them. On Mac and Linux it
// is the path with every symbolic link followed, as /tmp on a Mac is
// /private/tmp. A part that doesn't exist is kept as written.
//
// The hooks are given the folder this way, in their event's cwd and in
// CLAUDE_PROJECT_DIR; a command given a folder by a person, or run in one,
// must name it the same way to find the sessions Claude Code wrote there.
func RealPath(path string) string {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	if runtime.GOOS == "windows" {
		return followLinks(absolute)
	}
	if real, err := filepath.EvalSymlinks(absolute); err == nil {
		return real
	}
	// A part is missing: the parts before it that exist, with their links
	// followed, and the rest as written.
	missing := ""
	for dir := absolute; ; {
		parent := filepath.Dir(dir)
		if parent == dir {
			return absolute
		}
		missing = filepath.Join(filepath.Base(dir), missing)
		if real, err := filepath.EvalSymlinks(parent); err == nil {
			return filepath.Join(real, missing)
		}
		dir = parent
	}
}

// followLinks follows the symbolic links and junctions in an absolute
// Windows path, part by part from its volume, and keeps every other part as
// it is written. Go's own EvalSymlinks doesn't follow junctions, and it spells
// out short names and corrects case, which Claude Code doesn't.
func followLinks(absolute string) string {
	volume := filepath.VolumeName(absolute)
	done := volume + string(filepath.Separator)
	left := split(absolute[len(volume):])
	for hops := 0; len(left) > 0; {
		next := filepath.Join(done, left[0])
		left = left[1:]
		info, err := os.Lstat(next)
		if err != nil {
			return filepath.Join(append([]string{next}, left...)...)
		}
		if info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 && hops < 64 {
			// A junction shows as irregular; Readlink reads it as it reads a
			// symbolic link, and refuses any other kind of reparse point.
			if target, err := os.Readlink(next); err == nil {
				hops++
				switch {
				case filepath.IsAbs(target):
				case filepath.VolumeName(target) == "" && strings.HasPrefix(target, string(filepath.Separator)):
					target = filepath.VolumeName(next) + target // rooted on the link's own volume
				default:
					target = filepath.Join(filepath.Dir(next), target)
				}
				target = filepath.Clean(target)
				volume = filepath.VolumeName(target)
				done = volume + string(filepath.Separator)
				left = append(split(target[len(volume):]), left...)
				continue
			}
		}
		done = next
	}
	return done
}

// split is a path's parts without its volume, in order.
func split(path string) []string {
	var parts []string
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if part != "" {
			parts = append(parts, part)
		}
	}
	return parts
}
