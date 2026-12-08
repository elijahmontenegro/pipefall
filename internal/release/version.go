package release

import (
	"strconv"
	"strings"
)

// Newer reports whether version a is newer than b. Versions are
// MAJOR.MINOR.PATCH, with or without a leading v, and an optional
// -prerelease, which comes before its release; anything else, such as "dev",
// is older than every release.
func Newer(a, b string) bool { return compare(a, b) > 0 }

// Valid reports whether s is a version Newer can rank.
func Valid(s string) bool {
	_, ok := parseVersion(s)
	return ok
}

// Platforms are the GOOS/GOARCH pairs a release has a binary for.
var Platforms = [][2]string{
	{"darwin", "amd64"}, {"darwin", "arm64"},
	{"linux", "amd64"}, {"linux", "arm64"},
	{"windows", "amd64"}, {"windows", "arm64"},
}

// Files are a release's binaries, by name, one for each of Platforms.
func Files() []string {
	var files []string
	for _, p := range Platforms {
		files = append(files, File(p[0], p[1]))
	}
	return files
}

// File is a release's binary for a platform, by name: as dist/ and the
// GitHub release hold it. Windows on amd64 has the bare name, so that a
// plugin hook naming dist/pipefall in exec form runs it.
func File(goos, goarch string) string {
	switch {
	case goos == "windows" && goarch == "amd64":
		return "pipefall.exe"
	case goos == "windows":
		return "pipefall-windows-" + goarch + ".exe"
	default:
		return "pipefall-" + goos + "-" + goarch
	}
}

func compare(a, b string) int {
	pa, oka := parseVersion(a)
	pb, okb := parseVersion(b)
	switch {
	case !oka && !okb:
		return 0
	case !oka:
		return -1
	case !okb:
		return 1
	}
	for i := 0; i < 3; i++ {
		if pa.n[i] != pb.n[i] {
			if pa.n[i] > pb.n[i] {
				return 1
			}
			return -1
		}
	}
	switch {
	case pa.pre == pb.pre:
		return 0
	case pa.pre == "":
		return 1
	case pb.pre == "":
		return -1
	case pa.pre > pb.pre:
		return 1
	}
	return -1
}

type version struct {
	n   [3]int
	pre string
}

func parseVersion(s string) (version, bool) {
	var v version
	core, pre, _ := strings.Cut(strings.TrimPrefix(s, "v"), "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, false
		}
		v.n[i] = n
	}
	v.pre = pre
	return v, true
}
