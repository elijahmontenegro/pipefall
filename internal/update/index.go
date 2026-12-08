package update

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/release"
)

// The index of pipefall's releases, RELEASES, is published with every
// release, beside RELEASES.sig, the 64 bytes of its Ed25519 signature by
// pipefall's release key. The updater fetches the newest release's copy, so
// one small signed file says everything it needs: which releases there are,
// when each was published, which are withdrawn, and each binary's SHA-256.
// It is lines of words, which install.sh reads with awk:
//
//	pipefall releases 1
//	sequence 7
//	release 0.3.0 1767225600
//	release 0.2.1 1766620800 withdrawn
//	file 0.3.0 pipefall-linux-amd64 <64 hex digits>
//
// The sequence goes up by one with every index published, a withdrawal
// included, and the updater refuses one lower than it has seen, so an old
// index can't be passed off as the latest. A release's time is when it was
// published, in Unix seconds. Kinds of line it doesn't know are passed
// over, for later versions of the format.
const header = "pipefall releases 1"

// Stable is how old a release must be for the stable channel.
const Stable = 7 * 24 * time.Hour

// Release is one release in the index.
type Release struct {
	Version   string
	Published time.Time
	Withdrawn bool
	Files     map[string]string // binary name -> SHA-256, hex
}

// Index is the index of releases.
type Index struct {
	Sequence int64
	Releases []Release
}

// Parse reads an index.
func Parse(data []byte) (*Index, error) {
	lines := strings.Split(string(data), "\n")
	if lines[0] != header {
		return nil, errors.New("not an index of pipefall's releases")
	}
	ix := &Index{}
	byVersion := map[string]*Release{}
	type file struct{ version, name, sum string }
	var files []file
	for i, line := range lines[1:] {
		f := strings.Fields(line)
		bad := func(why string) error { return fmt.Errorf("line %d of the index: %s", i+2, why) }
		if len(f) == 0 {
			continue
		}
		switch f[0] {
		case "sequence":
			n, err := strconv.ParseInt(f[len(f)-1], 10, 64)
			if len(f) != 2 || err != nil || n < 1 || ix.Sequence != 0 {
				return nil, bad("a bad sequence")
			}
			ix.Sequence = n
		case "release":
			if len(f) != 3 && !(len(f) == 4 && f[3] == "withdrawn") || !release.Valid(f[1]) || byVersion[f[1]] != nil {
				return nil, bad("a bad release")
			}
			secs, err := strconv.ParseInt(f[2], 10, 64)
			if err != nil || secs < 0 {
				return nil, bad("a bad time")
			}
			ix.Releases = append(ix.Releases, Release{Version: f[1], Published: time.Unix(secs, 0).UTC(),
				Withdrawn: len(f) == 4, Files: map[string]string{}})
			byVersion[f[1]] = &ix.Releases[len(ix.Releases)-1]
		case "file":
			if len(f) != 4 || strings.ContainsAny(f[2], `/\`) || len(f[3]) != 64 || strings.ToLower(f[3]) != f[3] {
				return nil, bad("a bad file")
			}
			if _, err := hex.DecodeString(f[3]); err != nil {
				return nil, bad("a bad checksum")
			}
			files = append(files, file{f[1], f[2], f[3]})
		}
	}
	if ix.Sequence == 0 {
		return nil, errors.New("the index has no sequence")
	}
	for i := range ix.Releases {
		byVersion[ix.Releases[i].Version] = &ix.Releases[i]
	}
	for _, f := range files {
		r := byVersion[f.version]
		if r == nil {
			return nil, fmt.Errorf("the index lists a file of %s, which it doesn't list", f.version)
		}
		r.Files[f.name] = f.sum
	}
	return ix, nil
}

// Format writes an index: the releases newest first, each one's files by
// name.
func (ix *Index) Format() []byte {
	releases := append([]Release{}, ix.Releases...)
	sort.SliceStable(releases, func(i, j int) bool { return release.Newer(releases[i].Version, releases[j].Version) })
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s\nsequence %d\n", header, ix.Sequence)
	for _, r := range releases {
		fmt.Fprintf(&b, "release %s %d", r.Version, r.Published.Unix())
		if r.Withdrawn {
			b.WriteString(" withdrawn")
		}
		b.WriteString("\n")
	}
	for _, r := range releases {
		var names []string
		for name := range r.Files {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			fmt.Fprintf(&b, "file %s %s %s\n", r.Version, name, r.Files[name])
		}
	}
	return b.Bytes()
}

// ErrNoKey is why a build with no release key installs nothing.
var ErrNoKey = errors.New("this build of pipefall carries no release key, so it can't check a release's signature and installs none")

// Verify checks that sig is the release key's signature of data.
func Verify(data, sig []byte, key string) error {
	if key == "" {
		return ErrNoKey
	}
	pub, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return errors.New("the release key this build carries is malformed")
	}
	if len(sig) != ed25519.SignatureSize || !ed25519.Verify(ed25519.PublicKey(pub), data, sig) {
		return errors.New("the index isn't signed with pipefall's release key")
	}
	return nil
}

// Choose is the newest release the channel takes that has a binary named
// file: on "stable", only those published at least a week before now.
// Withdrawn releases, and those skip names, are never taken.
func (ix *Index) Choose(channel, file string, now time.Time, skip func(version string) bool) *Release {
	var best *Release
	for i := range ix.Releases {
		r := &ix.Releases[i]
		switch {
		case r.Withdrawn, r.Files[file] == "", skip != nil && skip(r.Version):
			continue
		case channel == "stable" && now.Sub(r.Published) < Stable:
			continue
		}
		if best == nil || release.Newer(r.Version, best.Version) {
			best = r
		}
	}
	return best
}
