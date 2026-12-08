// Command build writes pipefall's binaries into dist/, reproducibly:
//
//	go run ./tools/build [-targets all|host|GOOS/GOARCH,...] [-out DIR]
//	                     [-version V] [-commit C] [-tag vV]
//
// Each binary is built with CGO off, -trimpath, no VCS stamp, and -ldflags
// "-s -w" stamping the version (.claude-plugin/plugin.json's) and the commit
// (git's HEAD, "-dirty" when the tree has changes). The Go toolchain is the
// one go.mod's toolchain line names, which GOTOOLCHAIN enforces, and each
// binary's own build record is checked for it. SHA256SUMS lists the binaries
// built, in sha256sum's format.
//
// Every file is written by Go, never through a shell: Git Bash treats
// dist/pipefall and dist/pipefall.exe as one file.
package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/release"
)

// target is a platform pipefall is built for.
type target struct{ goos, goarch string }

// all is every platform a release has a binary for.
var all = func() []target {
	var ts []target
	for _, p := range release.Platforms {
		ts = append(ts, target{p[0], p[1]})
	}
	return ts
}()

func (t target) String() string { return t.goos + "/" + t.goarch }

// file is the binary's name in dist/, where the launcher (dist/pipefall)
// looks for it, and in a release.
func (t target) file() string { return release.File(t.goos, t.goarch) }

// options is one build.
type options struct {
	root      string // the module's folder
	module    string // its path
	out       string // where the binaries go
	toolchain string // the Go release that builds them, as go1.27.3
	version   string
	commit    string
	targets   []target
}

// stamp is the package whose variables the build stamps.
const stamp = "/internal/release"

// sumsFile lists the binaries' hashes.
const sumsFile = "SHA256SUMS"

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "build:", err)
		os.Exit(1)
	}
}

func run(args []string, w io.Writer) error {
	flags := flag.NewFlagSet("build", flag.ContinueOnError)
	out := flags.String("out", "", "the folder to write into (default: dist in the module)")
	which := flags.String("targets", "all", `"all", "host", or GOOS/GOARCH pairs separated by commas`)
	version := flags.String("version", "", "the version to stamp (default: .claude-plugin/plugin.json's)")
	commit := flags.String("commit", "", "the commit to stamp (default: git's HEAD, with -dirty when the tree has changes)")
	tag := flags.String("tag", "", "a release tag: the build fails unless it is v<version> and the tree is clean")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected arguments %q", flags.Args())
	}
	root, err := moduleRoot()
	if err != nil {
		return err
	}
	o := options{root: root, out: *out, version: *version, commit: *commit}
	if o.out == "" {
		o.out = filepath.Join(root, "dist")
	}
	if o.module, o.toolchain, err = readGoMod(filepath.Join(root, "go.mod")); err != nil {
		return err
	}
	if o.version == "" {
		if o.version, err = pluginVersion(filepath.Join(root, ".claude-plugin", "plugin.json")); err != nil {
			return err
		}
	}
	if o.commit == "" {
		if o.commit, err = gitCommit(root); err != nil {
			return fmt.Errorf("%v: pass -commit", err)
		}
	}
	for _, v := range []string{o.version, o.commit} {
		if !stampable.MatchString(v) {
			return fmt.Errorf("can't stamp %q: letters, digits and . + _ - only", v)
		}
	}
	if *tag != "" {
		if err := checkTag(*tag, o.version, o.commit); err != nil {
			return err
		}
	}
	if o.targets, err = parseTargets(*which); err != nil {
		return err
	}
	if err := os.MkdirAll(o.out, 0o755); err != nil {
		return err
	}

	started := time.Now()
	fmt.Fprintf(w, "pipefall %s, commit %s, %s\n", o.version, o.commit, o.toolchain)
	var built []artifact
	for _, t := range o.targets {
		a, err := buildOne(o, t)
		if err != nil {
			return fmt.Errorf("%s: %w", t, err)
		}
		built = append(built, a)
		fmt.Fprintf(w, "  %-28s %10d bytes  %5.2f MiB  %s\n", a.name, a.size, float64(a.size)/(1<<20), a.sum)
	}
	if err := writeFile(filepath.Join(o.out, sumsFile), sums(built), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(w, "%s: %d binaries in %s, %.1f s\n", sumsFile, len(built), o.out, time.Since(started).Seconds())
	return nil
}

// stampable is what -ldflags -X can carry as one word.
var stampable = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_-]*$`)

// artifact is one binary written.
type artifact struct {
	name string
	size int64
	sum  string // SHA-256, hex
}

// buildOne builds one target into o.out, by way of a staging file, and checks
// the binary's build record.
func buildOne(o options, t target) (artifact, error) {
	final := filepath.Join(o.out, t.file())
	staging := filepath.Join(o.out, "."+t.file()+".building")
	defer os.Remove(staging)
	ldflags := fmt.Sprintf("-s -w -X %s%s.Version=%s -X %s%s.Commit=%s", o.module, stamp, o.version, o.module, stamp, o.commit)
	cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-ldflags", ldflags, "-o", staging, "./cmd/pipefall")
	cmd.Dir = o.root
	cmd.Env = buildEnv(o, t)
	if output, err := cmd.CombinedOutput(); err != nil {
		return artifact{}, fmt.Errorf("go build: %v\n%s", err, output)
	}
	if err := checkRecord(staging, o, t); err != nil {
		return artifact{}, err
	}
	if t.goos != "windows" {
		if err := os.Chmod(staging, 0o755); err != nil {
			return artifact{}, err
		}
	}
	if err := os.Rename(staging, final); err != nil {
		return artifact{}, err
	}
	data, err := os.ReadFile(final)
	if err != nil {
		return artifact{}, err
	}
	sum := sha256.Sum256(data)
	return artifact{name: t.file(), size: int64(len(data)), sum: hex.EncodeToString(sum[:])}, nil
}

// buildEnv is the environment of one target's build: this one, less
// everything that would make the binary depend on the machine that built it.
func buildEnv(o options, t target) []string {
	set := map[string]string{
		"GOOS": t.goos, "GOARCH": t.goarch, "CGO_ENABLED": "0", "GOTOOLCHAIN": o.toolchain,
		"GOFLAGS": "", "GOAMD64": "v1", "GOARM64": "v8.0", "GOEXPERIMENT": "", "GOWORK": "off",
	}
	var env []string
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if _, ours := set[strings.ToUpper(key)]; !ours {
			env = append(env, kv)
		}
	}
	for key, value := range set {
		env = append(env, key+"="+value)
	}
	return env
}

// checkRecord reads a binary's build record and checks that it was built as
// asked.
func checkRecord(path string, o options, t target) error {
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return err
	}
	if info.GoVersion != o.toolchain {
		return fmt.Errorf("built by %s, not %s", info.GoVersion, o.toolchain)
	}
	want := map[string]string{"GOOS": t.goos, "GOARCH": t.goarch, "CGO_ENABLED": "0", "-trimpath": "true"}
	for _, s := range info.Settings {
		if v, ok := want[s.Key]; ok {
			if s.Value != v {
				return fmt.Errorf("built with %s=%s, not %s", s.Key, s.Value, v)
			}
			delete(want, s.Key)
		}
	}
	if len(want) > 0 {
		return fmt.Errorf("its build record doesn't say %v", want)
	}
	return nil
}

// sums is SHA256SUMS: one line per binary, in name order, as sha256sum
// writes them.
func sums(built []artifact) []byte {
	sorted := append([]artifact(nil), built...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].name < sorted[j].name })
	var b bytes.Buffer
	for _, a := range sorted {
		fmt.Fprintf(&b, "%s  %s\n", a.sum, a.name)
	}
	return b.Bytes()
}

// writeFile writes a file whole, by way of a staging file.
func writeFile(path string, data []byte, mode os.FileMode) error {
	staging := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".writing")
	if err := os.WriteFile(staging, data, mode); err != nil {
		return err
	}
	if err := os.Rename(staging, path); err != nil {
		os.Remove(staging)
		return err
	}
	return nil
}

// parseTargets reads -targets.
func parseTargets(which string) ([]target, error) {
	switch which {
	case "all":
		return all, nil
	case "host":
		return []target{{runtime.GOOS, runtime.GOARCH}}, nil
	}
	var chosen []target
	for _, name := range strings.Split(which, ",") {
		found := false
		for _, t := range all {
			if t.String() == strings.TrimSpace(name) {
				chosen, found = append(chosen, t), true
			}
		}
		if !found {
			return nil, fmt.Errorf("no target %q: the targets are all, host, or some of %v", name, all)
		}
	}
	return chosen, nil
}

// readGoMod gives go.mod's module path and its toolchain line's release.
func readGoMod(path string) (module, toolchain string, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 2 && fields[0] == "module" {
			module = fields[1]
		}
		if len(fields) == 2 && fields[0] == "toolchain" {
			toolchain = fields[1]
		}
	}
	if module == "" {
		return "", "", fmt.Errorf("%s has no module line", path)
	}
	if !regexp.MustCompile(`^go1\.\d+\.\d+$`).MatchString(toolchain) {
		return "", "", fmt.Errorf("%s pins no Go release: it needs a line like `toolchain go1.27.3`", path)
	}
	return module, toolchain, nil
}

// pluginVersion is plugin.json's version.
func pluginVersion(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var manifest struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return "", fmt.Errorf("%s: %v", path, err)
	}
	if manifest.Version == "" {
		return "", fmt.Errorf("%s has no version", path)
	}
	return manifest.Version, nil
}

// gitCommit is HEAD's commit, with "-dirty" when the tree has changes.
func gitCommit(root string) (string, error) {
	head, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	if err != nil {
		return "", fmt.Errorf("git rev-parse HEAD: %v", err)
	}
	commit := strings.TrimSpace(string(head))
	status, err := exec.Command("git", "-C", root, "status", "--porcelain").Output()
	if err != nil {
		return "", fmt.Errorf("git status: %v", err)
	}
	if len(bytes.TrimSpace(status)) > 0 {
		commit += "-dirty"
	}
	return commit, nil
}

// checkTag holds a release to its tag: v<version>, from a clean tree.
func checkTag(tag, version, commit string) error {
	if tag != "v"+version {
		return fmt.Errorf("the tag %s isn't v%s, the version plugin.json gives", tag, version)
	}
	if strings.HasSuffix(commit, "-dirty") {
		return errors.New("a release is built from a clean tree")
	}
	return nil
}

// moduleRoot is the nearest folder at or above the working folder that holds
// go.mod.
func moduleRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("no go.mod at or above the working folder")
		}
		dir = parent
	}
}
