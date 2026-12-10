package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/release"
	"github.com/elijahmontenegro/pipefall/internal/update"
)

// source is a scratch copy of the source's release files, carrying key as
// its release key, at version.
func source(t *testing.T, key, version string) string {
	t.Helper()
	root := t.TempDir()
	for _, name := range append(append([]string{}, pluginSource...), assetSource...) {
		data, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if line := keyLines[name]; line != nil {
			// The key goes where make reads it, in place of the one shipped.
			m := line.FindStringSubmatchIndex(text)
			if m == nil {
				t.Fatalf("%s has no line holding the release key", name)
			}
			text = text[:m[2]] + key + text[m[3]:]
		}
		write(t, filepath.Join(root, filepath.FromSlash(name)), text)
	}
	setVersion(t, root, version)
	return root
}

func setVersion(t *testing.T, root, version string) {
	t.Helper()
	p := filepath.Join(root, ".claude-plugin", "plugin.json")
	data, _ := os.ReadFile(p)
	old, _ := pluginVersion(root)
	write(t, p, strings.Replace(string(data), `"version": "`+old+`"`, `"version": "`+version+`"`, 1))
}

// build is a made-up build of version: a release's six binaries and their
// SHA256SUMS.
func build(t *testing.T, version string) string {
	t.Helper()
	dist := t.TempDir()
	var sums strings.Builder
	for _, name := range release.Files() {
		data := "a made-up " + name + " " + version + "\n"
		write(t, filepath.Join(dist, name), data)
		sum := sha256.Sum256([]byte(data))
		sums.WriteString(hex.EncodeToString(sum[:]) + "  " + name + "\n")
	}
	write(t, filepath.Join(dist, "SHA256SUMS"), sums.String())
	return dist
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// git runs git in dir, with this test's own configuration only.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestAReleaseAsTheWorkflowMakesIt(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git here")
	}
	gitConfig := filepath.Join(t.TempDir(), "gitconfig")
	write(t, gitConfig, "")
	for k, v := range map[string]string{"GIT_CONFIG_GLOBAL": gitConfig, "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME": "test", "GIT_AUTHOR_EMAIL": "test@example.com",
		"GIT_COMMITTER_NAME": "test", "GIT_COMMITTER_EMAIL": "test@example.com"} {
		t.Setenv(k, v)
	}
	pub, priv, _ := ed25519.GenerateKey(nil)
	public := base64.StdEncoding.EncodeToString(pub)
	keyWas := update.PublicKey
	update.PublicKey = public
	t.Cleanup(func() { update.PublicKey = keyWas })
	t.Setenv(keyEnv, base64.StdEncoding.EncodeToString(priv.Seed()))

	root := source(t, public, "0.3.0")
	dist := build(t, "0.3.0")
	index := t.TempDir() // the first release: no index yet
	// The repository: the source's own history on main, with its release
	// tag, beside which the plugin branch goes.
	repo := filepath.Join(t.TempDir(), "pipefall.git")
	nowhere := t.TempDir() // git commands that need no repository run here, outside any
	git(t, nowhere, "init", "-q", "--bare", repo)
	git(t, repo, "symbolic-ref", "HEAD", "refs/heads/main")
	src := t.TempDir()
	git(t, src, "init", "-q")
	write(t, filepath.Join(src, "README.md"), "the source\n")
	git(t, src, "add", "README.md")
	git(t, src, "commit", "-q", "-m", "the source")
	git(t, src, "tag", "v0.3.0")
	git(t, src, "push", "-q", repo, "HEAD:refs/heads/main", "v0.3.0")
	url := "file://" + filepath.ToSlash(repo)
	if !strings.HasPrefix(filepath.ToSlash(repo), "/") {
		url = "file:///" + filepath.ToSlash(repo) // a Windows drive
	}
	scratch := t.TempDir()
	makeArgs := func(version, dist, index, out string) []string {
		return []string{"make", "-version", version, "-dist", dist, "-index", index, "-out", out, "-root", root,
			"-source", "owner/pipefall", "-commit", "c0ffee"}
	}
	pushArgs := func(out string) []string {
		return []string{"push", "-tree", filepath.Join(out, "plugin"), "-repo", repo}
	}
	var out bytes.Buffer

	// Each check fails plainly, and writes nothing.
	refused := func(why string, args []string, want string) {
		t.Helper()
		err := run(args, &out)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want an error saying %q", why, err, want)
		}
	}
	t.Setenv(keyEnv, "")
	refused("no key", makeArgs("v0.3.0", dist, index, filepath.Join(scratch, "a")), "no release key")
	_, other, _ := ed25519.GenerateKey(nil)
	t.Setenv(keyEnv, base64.StdEncoding.EncodeToString(other.Seed()))
	refused("another key", makeArgs("v0.3.0", dist, index, filepath.Join(scratch, "a")), "install.ps1, install.sh, internal/update/key.go")
	t.Setenv(keyEnv, base64.StdEncoding.EncodeToString(priv.Seed()))
	refused("another version", makeArgs("v0.3.1", dist, index, filepath.Join(scratch, "a")), "plugin.json says 0.3.0")
	bad := build(t, "0.3.0")
	write(t, filepath.Join(bad, "pipefall-linux-arm64"), "changed")
	refused("a binary that isn't its sum", makeArgs("v0.3.0", bad, index, filepath.Join(scratch, "a")), "doesn't match")
	if _, err := os.Stat(filepath.Join(scratch, "a")); err == nil {
		t.Error("a refused release wrote its folder")
	}

	// The first release.
	out1 := filepath.Join(scratch, "v0.3.0")
	if err := run(makeArgs("v0.3.0", dist, index, out1), &out); err != nil {
		t.Fatal(err)
	}
	refused("into a folder made already", makeArgs("v0.3.0", dist, index, out1), "isn't empty")
	assets, _ := os.ReadDir(filepath.Join(out1, "assets"))
	var names []string
	for _, a := range assets {
		names = append(names, a.Name())
	}
	want := append(release.Files(), "SHA256SUMS", "RELEASES", "RELEASES.sig", "install.sh", "install.ps1", "LICENSE")
	sort.Strings(want)
	if strings.Join(names, " ") != strings.Join(want, " ") {
		t.Errorf("the GitHub release's files are %v, want %v", names, want)
	}
	ix, err := read(filepath.Join(out1, "assets"), public)
	if err != nil || ix.Sequence != 1 || len(ix.Releases) != 1 || len(ix.Releases[0].Files) != 6 {
		t.Fatalf("the first index: %+v, %v", ix, err)
	}
	installer, _ := os.ReadFile(filepath.Join(out1, "assets", "install.sh"))
	if !strings.Contains(string(installer), "key='"+public+"'") {
		t.Error("install.sh in the release doesn't carry the key")
	}

	if err := run(pushArgs(out1), &out); err != nil {
		t.Fatal(err)
	}
	// What git records, which is what a clone on macOS or Linux checks out.
	modes := map[string]string{}
	for _, line := range strings.Split(git(t, repo, "ls-tree", "-r", branch), "\n") {
		f := strings.Fields(line)
		modes[f[3]] = f[0]
	}
	wantFiles := []string{".claude-plugin/marketplace.json", ".claude-plugin/plugin.json", ".gitattributes",
		"LICENSE", "README.md", "dist/SHA256SUMS", "dist/pipefall", "hooks/hooks.json"}
	for _, name := range release.Files() {
		wantFiles = append(wantFiles, "dist/"+name)
	}
	if len(modes) != len(wantFiles) {
		t.Errorf("the plugin holds %d files, want %d: %v", len(modes), len(wantFiles), modes)
	}
	for _, name := range wantFiles {
		mode := "100644"
		if name == "dist/pipefall" || strings.HasPrefix(name, "dist/pipefall-darwin") || strings.HasPrefix(name, "dist/pipefall-linux") {
			mode = "100755"
		}
		if modes[name] != mode {
			t.Errorf("%s is recorded %q, want %s", name, modes[name], mode)
		}
	}
	if n := git(t, repo, "rev-list", "--count", branch); n != "1" {
		t.Errorf("the plugin branch has %s commits, want 1", n)
	}
	// The branch's README is a first contact, in plain words: no "charge",
	// which it has no room to define (the root package's docs tests).
	if readme := git(t, repo, "show", branch+":README.md"); strings.Contains(strings.ToLower(readme), "charge") ||
		!strings.Contains(readme, "/plugin install pipefall@pipefall") {
		t.Errorf("the plugin branch's README:\n%s", readme)
	}
	firstBinary := git(t, nowhere, "hash-object", filepath.Join(out1, "plugin", "dist", "pipefall-linux-amd64"))

	// The workflow run again: nothing to do. The same version with other
	// files: refused.
	out.Reset()
	if err := run(pushArgs(out1), &out); err != nil || !strings.Contains(out.String(), "nothing to push") {
		t.Errorf("pushed again: %v, %s", err, out.String())
	}
	write(t, filepath.Join(out1, "plugin", "LICENSE"), "changed\n")
	refused("other files for the same version", pushArgs(out1), "with other files")

	// The next release builds on the index, and replaces the branch.
	setVersion(t, root, "0.3.1")
	out2 := filepath.Join(scratch, "v0.3.1")
	if err := run(makeArgs("v0.3.1", build(t, "0.3.1"), filepath.Join(out1, "assets"), out2), &out); err != nil {
		t.Fatal(err)
	}
	if ix, err := read(filepath.Join(out2, "assets"), public); err != nil || ix.Sequence != 2 || len(ix.Releases) != 2 {
		t.Errorf("the second index: %+v, %v", ix, err)
	}
	first := git(t, repo, "rev-parse", branch)
	if err := run(pushArgs(out2), &out); err != nil {
		t.Fatal(err)
	}
	if n := git(t, repo, "rev-list", "--count", branch); n != "1" || git(t, repo, "rev-parse", branch) == first {
		t.Errorf("the second release left the plugin branch with %s commits, or didn't replace it", n)
	}
	refused("an older release", pushArgs(out1), "only with a newer one")

	// A full clone of the repository carries the source and one build: the
	// first build's binaries are gone from it.
	full := filepath.Join(t.TempDir(), "full")
	git(t, nowhere, "clone", "-q", "--no-local", "--", url, full)
	if n := git(t, full, "rev-list", "--all", "--count"); n != "2" {
		t.Errorf("a full clone holds %s commits, want the source's and the build's", n)
	}
	if err := exec.Command("git", "-C", full, "cat-file", "-e", firstBinary).Run(); err == nil {
		t.Error("a full clone holds the first build's binaries too")
	}

	// Installed as Claude Code installs the marketplace at #plugin.
	clone := filepath.Join(t.TempDir(), "clone")
	git(t, nowhere, "clone", "-q", "--no-local", "--depth", "1", "--branch", branch, "--", url, clone)
	launcher, _ := os.ReadFile(filepath.Join(clone, "dist", "pipefall"))
	original, _ := os.ReadFile(filepath.Join(root, "dist", "pipefall"))
	if !bytes.Equal(launcher, original) {
		t.Error("the launcher didn't arrive as it is")
	}
	if v, _ := pluginVersion(clone); v != "0.3.1" {
		t.Errorf("the plugin branch's plugin is %s", v)
	}
	if runtime.GOOS != "windows" {
		for _, name := range []string{"pipefall", "pipefall-linux-amd64", "pipefall-darwin-arm64"} {
			if info, err := os.Stat(filepath.Join(clone, "dist", name)); err != nil || info.Mode().Perm()&0o111 == 0 {
				t.Errorf("dist/%s arrived not executable: %v", name, err)
			}
		}
	}
}

// TestTheSourceCarriesOneKey holds key.go and the installers to one release
// key, which make checks only when a release is made.
func TestTheSourceCarriesOneKey(t *testing.T) {
	if _, err := base64.StdEncoding.DecodeString(update.PublicKey); err != nil || len(update.PublicKey) != 44 {
		t.Fatalf("key.go's key %q isn't base64 of 32 bytes", update.PublicKey)
	}
	for name, line := range keyLines {
		data, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatal(err)
		}
		if m := line.FindAllSubmatch(data, -1); len(m) != 1 || string(m[0][1]) != update.PublicKey {
			t.Errorf("%s doesn't carry key.go's key, on one line", name)
		}
	}
}

// words splits a shell command into its words: spaces between them, and
// double quotes around a word that holds one.
func words(line string) []string {
	var ws []string
	var w strings.Builder
	quoted, in := false, false
	for _, r := range line {
		switch {
		case r == '"':
			quoted, in = !quoted, true
		case r == ' ' && !quoted:
			if in {
				ws, w, in = append(ws, w.String()), strings.Builder{}, false
			}
		default:
			w.WriteRune(r)
			in = true
		}
	}
	if in {
		ws = append(ws, w.String())
	}
	return ws
}

func TestTheWorkflowRunsTheToolAsItIs(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	workflow := string(data)
	ran := map[string]bool{}
	for _, line := range strings.Split(workflow, "\n") {
		// A command is a line of its own, or a step's one-line run.
		command, found := strings.CutPrefix(strings.TrimPrefix(strings.TrimSpace(line), "run: "), "go run ./tools/releases ")
		if !found {
			continue
		}
		ws := words(command)
		fs, _ := flags(ws[0])
		if err := fs.Parse(ws[1:]); err != nil || fs.NArg() > 0 {
			t.Errorf("the workflow runs %q: %v %v", command, err, fs.Args())
		}
		ran[ws[0]] = true
	}
	if !ran["make"] || !ran["push"] {
		t.Errorf("the workflow runs %v, not make and push", ran)
	}
	// The build keeps every binary a release has, and nothing else of dist/.
	_, keep, _ := strings.Cut(workflow, "name: Keep the binaries")
	keep, _, _ = strings.Cut(keep, "if-no-files-found")
	var globs []string
	for _, line := range strings.Split(keep, "\n") {
		if s := strings.TrimSpace(line); strings.HasPrefix(s, "dist/") {
			globs = append(globs, s)
		}
	}
	kept := func(name string) bool {
		for _, g := range globs {
			if ok, _ := path.Match(g, "dist/"+name); ok {
				return true
			}
		}
		return false
	}
	for _, name := range append(release.Files(), "SHA256SUMS") {
		if !kept(name) {
			t.Errorf("the workflow doesn't keep dist/%s", name)
		}
	}
	if kept("pipefall") {
		t.Error("the workflow keeps the launcher with the binaries: the plugin takes it from the source")
	}
	if !strings.Contains(workflow, "PIPEFALL_RELEASE_KEY: ${{ secrets."+keyEnv+" }}") {
		t.Errorf("the workflow doesn't pass the release key as %s", keyEnv)
	}
	// The plugin branch is the repository's own, pushed with the job's token.
	before, publish, _ := strings.Cut(workflow, "\n  publish:\n")
	if !strings.Contains(publish, "permissions:\n      contents: write\n") ||
		!strings.Contains(publish, `-repo "https://github.com/$GITHUB_REPOSITORY.git"`) || !strings.Contains(publish, "gh auth setup-git") {
		t.Error("the publish job doesn't push to its own repository with its own token")
	}
	// The release key is a secret of the environment release, which only v*
	// tags may deploy to; publish, the last job, runs there and alone reads it.
	if !strings.Contains(publish, "\n    environment: release\n") {
		t.Error("the publish job doesn't run in the environment release, which holds the release key")
	}
	if strings.Contains(before, "secrets.") {
		t.Error("a job before publish reads a secret")
	}
	for _, line := range strings.Split(publish, "\n") {
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") {
			t.Errorf("a job after publish, %q: these checks take publish to be the last", line)
		}
	}
}

// job is a workflow's job's lines, as far as they are indented under it.
func job(workflow, name string) string {
	_, rest, ok := strings.Cut(workflow, "\n  "+name+":\n")
	if !ok {
		return ""
	}
	var lines []string
	for _, line := range strings.Split(rest, "\n") {
		if strings.TrimSpace(line) != "" && !strings.HasPrefix(line, "   ") {
			break
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// TestAReleaseWaitsForTheTestsFresh: nothing is built, signed or published
// unless the test workflow, called on the tagged commit from scratch, passes
// on all six platforms; otherwise a job says so and fails.
func TestAReleaseWaitsForTheTestsFresh(t *testing.T) {
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(data), "\r\n", "\n")
	}
	release, tests := read("release.yml"), read("test.yml")
	_, jobs, _ := strings.Cut(release, "\njobs:\n")
	jobs = "\n" + jobs
	for name, want := range map[string][]string{
		"test":    {"uses: ./.github/workflows/test.yml\n", "with:\n      fresh: true\n", "actions: read\n"},
		"refuse":  {"needs: test\n", "if: ${{ always() && needs.test.result != 'success' }}\n", "::error::", "exit 1"},
		"build":   {"needs: test\n"},
		"agree":   {"needs: build\n"},
		"publish": {"needs: agree\n"},
	} {
		j := job(jobs, name)
		if j == "" {
			t.Errorf("release.yml has no job %s", name)
		}
		for _, w := range want {
			if !strings.Contains(j, w) {
				t.Errorf("release.yml's job %s has no %q", name, w)
			}
		}
	}
	// What it calls is the test workflow on every platform, fresh when asked.
	if !strings.Contains(tests, "  workflow_call:\n    inputs:\n      fresh:\n") || !strings.Contains(tests, "FRESH: ${{ inputs.fresh }}") {
		t.Error("test.yml can't be called to test fresh")
	}
}
