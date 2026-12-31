package carry

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Keep is how long what a start or a compaction leaves is kept: its transcript
// and the whole record, and pipefall's own records of it. An agent or a session is
// told where its whole record is, so nothing is moved or renamed before.
const Keep = 30 * 24 * time.Hour

// names are the names pipefall gives those files, this version and each before
// it. Up to 0.5 it kept a restore's in a folder of their own, restore/, and a
// handover's for good.
var names = regexp.MustCompile(`^(?:` + strings.Join([]string{
	// A whole record, and a transcript named for its session.
	`[0-9A-Za-z-]*_[0-9A-Za-z-]+(?:\+\d+)?_transcript(?:_[0-9a-z-]+)*\.md`,
	// A transcript named for its lineage, and one in the making up to 0.4.
	`[\w-]+-(?:parts|last)\d+(?:\.rendering)?\.md`,
	// The record of an event, how its render ended, and its verdict; up to 0.5 a
	// restore's end, and a start's lineage.
	`[\w.-]+\.(?:event|rendered|verdict|consumed|lineage)\.json`,
	`[\w.-]+\.(?:failed\.txt|late)`,
	// The parts' markers, and the mark they leave.
	`[\w.-]+\.(?:part\d+\.pid|done)`,
	`did-not-fit\.txt`,
	// That Claude was told of a session running twice (package tell).
	`[\w.-]+\.twice`,
	// A lock, and any of these while it is written.
	`[\w.+-]+\.(?:lock|making|tmp)`,
}, "|") + `)$`)

// others are the folders of the state folder that are no project's: what is in
// them has a lifetime of its own.
var others = []string{"claims", "missing", "printed", "trial", "unchecked", "update"}

// Prune takes away, in every project's place in the state folder at root, the
// files pipefall made that no one has written to for Keep: only regular files, by
// names pipefall gives, in real folders, never anything reached through a link.
// errors.log is none of them.
func Prune(root string, now time.Time) {
	for _, project := range folders(root) {
		if slices.Contains(others, filepath.Base(project)) {
			continue
		}
		sweep(project, now)
		for _, older := range folders(project) {
			if filepath.Base(older) != "restore" {
				continue
			}
			sweep(older, now)
			for _, session := range folders(older) {
				sweep(session, now)
				os.Remove(session) // only when it is empty
			}
		}
	}
}

// folders are the real folders in a folder: a link to one, or a junction, is not.
func folders(in string) (list []string) {
	entries, _ := os.ReadDir(in)
	for _, e := range entries {
		if e.IsDir() {
			list = append(list, filepath.Join(in, e.Name()))
		}
	}
	return list
}

// sweep takes away the files in one folder that are pipefall's and past Keep.
func sweep(folder string, now time.Time) {
	entries, _ := os.ReadDir(folder)
	for _, e := range entries {
		info, err := e.Info()
		if err == nil && info.Mode().IsRegular() && names.MatchString(e.Name()) && now.Sub(info.ModTime()) > Keep {
			os.Remove(filepath.Join(folder, e.Name()))
		}
	}
}
