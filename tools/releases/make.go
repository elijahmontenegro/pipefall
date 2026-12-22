package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/elijahmontenegro/pipefall/internal/release"
	"github.com/elijahmontenegro/pipefall/internal/update"
)

// The plugin's files that come from the source, as Claude Code loads them
// from the plugin's folder; dist/'s binaries and SHA256SUMS come from the
// build.
var pluginSource = []string{
	".claude-plugin/plugin.json",
	".claude-plugin/marketplace.json",
	"hooks/hooks.json",
	"dist/pipefall",
	"LICENSE",
}

// The GitHub release's files from the source, beside the binaries,
// SHA256SUMS and the index: what the one-line installs download.
var assetSource = []string{"install.sh", "install.ps1", "LICENSE"}

// executable reports whether a file of the plugin or the release runs as a
// program: the launcher and the binaries for macOS and Linux.
func executable(name string) bool {
	base := filepath.Base(name)
	return base == "pipefall" || strings.HasPrefix(base, "pipefall-") && !strings.HasSuffix(base, ".exe")
}

// makeRelease makes release o.version from the build in o.dist: o.out/assets,
// the files of the GitHub release, and o.out/plugin, the plugin as Claude
// Code installs it. It checks everything it can first, and writes nothing
// when a check fails.
func makeRelease(o *options, stdout io.Writer) error {
	for flag, v := range map[string]string{"-version": o.version, "-out": o.out, "-source": o.source,
		"-commit": o.commit} {
		if v == "" {
			return errors.New("make needs " + flag)
		}
	}
	if !release.Valid(o.version) || strings.Contains(o.version, "-") {
		return fmt.Errorf("%q is not a release's version", o.version)
	}
	root := o.root
	if root == "" {
		var err error
		if root, err = moduleRoot(); err != nil {
			return err
		}
	}
	if v, err := pluginVersion(root); err != nil {
		return err
	} else if v != o.version {
		return fmt.Errorf("the tag is v%s, but .claude-plugin/plugin.json says %s", o.version, v)
	}
	priv, err := privateKey(o.private)
	if err != nil {
		return err
	}
	if err := sameKey(root, priv); err != nil {
		return err
	}
	if err := checkPlugin(root); err != nil {
		return err
	}
	sums, err := checkBuild(o.dist)
	if err != nil {
		return err
	}
	if entries, err := os.ReadDir(o.out); err == nil && len(entries) > 0 {
		return errors.New(o.out + " isn't empty: make writes into an empty or new folder")
	}

	assets, plugin := filepath.Join(o.out, "assets"), filepath.Join(o.out, "plugin")
	for _, dir := range []string{assets, filepath.Join(plugin, ".claude-plugin"), filepath.Join(plugin, "hooks"), filepath.Join(plugin, "dist")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	// The index: the one so far, if any, with this release added and signed.
	from := o.index
	if from == "" {
		from = assets // empty: the first release
	}
	if err := sign(from, assets, priv, func(ix *update.Index) error {
		return add(ix, o.version, filepath.Join(o.dist, "SHA256SUMS"))
	}); err != nil {
		return err
	}
	names := append(release.Files(), "SHA256SUMS")
	for _, name := range names {
		if err := copyFile(filepath.Join(o.dist, name), filepath.Join(assets, name)); err != nil {
			return err
		}
		if err := copyFile(filepath.Join(o.dist, name), filepath.Join(plugin, "dist", name)); err != nil {
			return err
		}
	}
	for _, name := range assetSource {
		if err := copyFile(filepath.Join(root, name), filepath.Join(assets, name)); err != nil {
			return err
		}
	}
	for _, name := range pluginSource {
		if err := copyFile(filepath.Join(root, filepath.FromSlash(name)), filepath.Join(plugin, filepath.FromSlash(name))); err != nil {
			return err
		}
	}
	// Checked out on Windows with autocrlf, the launcher would gain carriage
	// returns; and nothing else here is text to convert.
	if err := os.WriteFile(filepath.Join(plugin, ".gitattributes"), []byte("* -text\n"), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(plugin, "README.md"), []byte(pluginReadme(o, sums)), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "pipefall %s, from %s at %s:\n  %s: the GitHub release's %d files\n  %s: the plugin\n",
		o.version, o.source, o.commit, assets, len(names)+len(assetSource)+2, plugin)
	return nil
}

// keyLines are the installers' lines that hold the release key, the key
// their first group.
var keyLines = map[string]*regexp.Regexp{
	"install.sh":  regexp.MustCompile(`(?m)^key='([^']*)'`),
	"install.ps1": regexp.MustCompile(`(?m)^\$key = '([^']*)'`),
}

// sameKey checks that the key signing the index is the one the release's
// binaries and installers check it with: otherwise none of them could take
// this release, or any after it.
func sameKey(root string, priv ed25519.PrivateKey) error {
	want := base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey))
	carried := map[string]string{"internal/update/key.go": update.PublicKey}
	for name, line := range keyLines {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			return err
		}
		m := line.FindSubmatch(data)
		if m == nil {
			return errors.New(name + " has no line holding the release key")
		}
		carried[name] = string(m[1])
	}
	var wrong []string
	for name, key := range carried {
		if key != want {
			wrong = append(wrong, name)
		}
	}
	if len(wrong) > 0 {
		sort.Strings(wrong)
		return fmt.Errorf("the release key's public half, %s, isn't the key %s carry: they must all hold it, or this release's binaries and installers could not check its index",
			want, strings.Join(wrong, ", "))
	}
	return nil
}

// checkPlugin checks the source's plugin files: all there, the launcher a
// POSIX script with no carriage return, and the marketplace's plugin the
// folder it is in, so that the plugin's repository installs itself.
func checkPlugin(root string) error {
	for _, name := range pluginSource {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(name))); err != nil {
			return err
		}
	}
	launcher, err := os.ReadFile(filepath.Join(root, "dist", "pipefall"))
	if err != nil {
		return err
	}
	if !strings.HasPrefix(string(launcher), "#!/bin/sh\n") || strings.Contains(string(launcher), "\r") {
		return errors.New("dist/pipefall should be a POSIX shell script with plain line feeds")
	}
	data, err := os.ReadFile(filepath.Join(root, ".claude-plugin", "marketplace.json"))
	if err != nil {
		return err
	}
	var m struct {
		Plugins []struct {
			Name   string          `json:"name"`
			Source json.RawMessage `json:"source"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return fmt.Errorf(".claude-plugin/marketplace.json: %v", err)
	}
	if len(m.Plugins) != 1 || m.Plugins[0].Name != "pipefall" || string(m.Plugins[0].Source) != `"./"` {
		return errors.New(`.claude-plugin/marketplace.json should list one plugin, pipefall, with the source "./", the folder it is in`)
	}
	return nil
}

// checkBuild checks that the build's SHA256SUMS lists exactly a release's
// binaries, and that each matches it. It returns the sums.
func checkBuild(dist string) (map[string]string, error) {
	sums, err := readSums(filepath.Join(dist, "SHA256SUMS"))
	if err != nil {
		return nil, err
	}
	want := release.Files()
	if len(sums) != len(want) {
		return nil, fmt.Errorf("%s lists %d files, not a release's %d binaries", filepath.Join(dist, "SHA256SUMS"), len(sums), len(want))
	}
	for _, name := range want {
		data, err := os.ReadFile(filepath.Join(dist, name))
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(data)
		if sums[name] != hex.EncodeToString(sum[:]) {
			return nil, fmt.Errorf("%s doesn't match SHA256SUMS", name)
		}
	}
	return sums, nil
}

// pluginReadme is the plugin branch's README.
func pluginReadme(o *options, sums map[string]string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# pipefall %s, the plugin\n\n", o.version)
	fmt.Fprintf(&b, "Pipefall keeps Claude Code work going when a context runs out.\n")
	fmt.Fprintf(&b, "It gives each new subagent its predecessors' transcript, and puts a session's or subagent's own record back after it compacts.\n")
	fmt.Fprintf(&b, "This branch is its plugin as Claude Code installs it, with its binaries.\n")
	fmt.Fprintf(&b, "What it does and how to use it: https://github.com/%s.\n\n", o.source)
	fmt.Fprintf(&b, "To install it, in Claude Code:\n\n")
	fmt.Fprintf(&b, "```\n/plugin marketplace add %s#%s\n/plugin install pipefall@pipefall\n```\n\n", o.source, branch)
	fmt.Fprintf(&b, "Each release replaces this branch with one commit, and nothing here is written by hand.\n")
	fmt.Fprintf(&b, "This is release %s, built from commit `%s`.\n", o.version, o.commit)
	fmt.Fprintf(&b, "The binaries' checksums, as the release's signed index, `RELEASES`, lists them:\n\n")
	names := make([]string, 0, len(sums))
	for name := range sums {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Fprintf(&b, "    %s  %s\n", sums[name], name)
	}
	return b.String()
}

// copyFile copies a file, as a program where executable says it is one.
func copyFile(from, to string) error {
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if executable(to) {
		mode = 0o755
	}
	if err := os.WriteFile(to, data, mode); err != nil {
		return err
	}
	return os.Chmod(to, mode) // over the umask
}

// pluginVersion is .claude-plugin/plugin.json's version.
func pluginVersion(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, ".claude-plugin", "plugin.json"))
	if err != nil {
		return "", err
	}
	var manifest struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return "", fmt.Errorf(".claude-plugin/plugin.json: %v", err)
	}
	return manifest.Version, nil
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
