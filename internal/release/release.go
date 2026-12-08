// Package release says which build of pipefall is running. The build tool,
// `go run ./tools/build`, stamps Version and Commit with -ldflags -X; a plain
// `go build` leaves Version as "dev" and takes the commit from the build's
// own VCS record, when it has one.
package release

import (
	"fmt"
	"runtime"
	"runtime/debug"
)

// Stamped by the build tool.
var (
	// Version is the release, as .claude-plugin/plugin.json gives it.
	Version = "dev"

	// Commit is the commit the binary was built from, with "-dirty" after it
	// when the tree had changes.
	Commit = ""
)

// Revision is the commit this binary was built from, or "" when nothing
// says.
func Revision() string {
	if Commit != "" {
		return Commit
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	var revision, modified string
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			revision = s.Value
		case "vcs.modified":
			modified = s.Value
		}
	}
	if revision != "" && modified == "true" {
		revision += "-dirty"
	}
	return revision
}

// String is what `pipefall version` prints: the version, then the commit,
// the Go release and the platform.
func String() string {
	commit := Revision()
	if commit == "" {
		commit = "unknown"
	}
	return fmt.Sprintf("pipefall %s (commit %s, %s, %s/%s)", Version, commit, runtime.Version(), runtime.GOOS, runtime.GOARCH)
}
