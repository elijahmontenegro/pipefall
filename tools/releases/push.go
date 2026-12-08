package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/elijahmontenegro/pipefall/internal/release"
)

// branch is where the plugin goes: a branch of pipefall's own repository,
// which is the marketplace people add, as owner/repo#plugin.
const branch = "plugin"

// push puts the plugin in o.tree on o.repo's plugin branch as one commit
// with no parent, in place of whatever the branch held. The branch keeps
// only the latest build, and no tag holds an older one, so a clone of the
// repository carries one build however many releases there have been. Old
// builds are never needed: the plugin's binaries only start pipefall's own
// copy, which updates itself from the GitHub releases. Where the branch
// holds these files already there is nothing to do, so a release workflow
// can run again; the same version with other files, or an older version, is
// refused. The launcher and the macOS and Linux binaries are recorded as
// programs (mode 100755) whatever the file system says, so they arrive
// executable.
func push(o *options, stdout io.Writer) error {
	for flag, v := range map[string]string{"-tree": o.tree, "-repo": o.repo} {
		if v == "" {
			return errors.New("push needs " + flag)
		}
	}
	version, err := pluginVersion(o.tree)
	if err != nil {
		return err
	}
	message := o.message
	if message == "" {
		message = "pipefall " + version
	}
	work, err := os.MkdirTemp("", "pipefall-push-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	g := gitIn(work)
	if _, err := g("init", "-q"); err != nil {
		return err
	}
	if _, err := g("remote", "add", "origin", o.repo); err != nil {
		return err
	}
	ref := "refs/heads/" + branch
	refs, err := g("ls-remote", "origin", ref)
	if err != nil {
		return err
	}
	old := "" // the branch's commit, or none yet
	for _, line := range strings.Split(refs, "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[1] == ref {
			old = f[0]
		}
	}

	// The tree to publish, staged as git records it.
	var files, programs, others []string
	err = filepath.WalkDir(o.tree, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(o.tree, path)
		rel = filepath.ToSlash(rel)
		files = append(files, rel)
		if executable(rel) {
			programs = append(programs, rel)
		} else {
			others = append(others, rel)
		}
		return copyInto(path, filepath.Join(work, filepath.FromSlash(rel)))
	})
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return errors.New(o.tree + " holds no files")
	}
	if _, err := g(append([]string{"add", "--"}, files...)...); err != nil {
		return err
	}
	for chmod, names := range map[string][]string{"--chmod=+x": programs, "--chmod=-x": others} {
		if len(names) > 0 {
			if _, err := g(append([]string{"update-index", chmod, "--"}, names...)...); err != nil {
				return err
			}
		}
	}
	tree, err := g("write-tree")
	if err != nil {
		return err
	}

	if old != "" {
		if _, err := g("fetch", "-q", "--depth", "1", "origin", ref); err != nil {
			return err
		}
		theirs, err := g("rev-parse", "FETCH_HEAD^{tree}")
		if err != nil {
			return err
		}
		if theirs == tree {
			fmt.Fprintf(stdout, "the %s branch holds pipefall %s already, with these files: nothing to push\n", branch, version)
			return nil
		}
		manifest, err := g("show", "FETCH_HEAD:.claude-plugin/plugin.json")
		if err != nil {
			return err
		}
		var held struct {
			Version string `json:"version"`
		}
		json.Unmarshal([]byte(manifest), &held)
		if !release.Newer(version, held.Version) {
			return fmt.Errorf("the %s branch holds pipefall %s, with other files: a release replaces it only with a newer one, not %s",
				branch, held.Version, version)
		}
	}
	commit, err := g("commit-tree", tree, "-m", message)
	if err != nil {
		return err
	}
	// Forced, but only over the commit read above: two runs can't overwrite
	// each other unseen.
	if _, err := g("push", "-q", "--force-with-lease="+ref+":"+old, "origin", commit+":"+ref); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "the %s branch is %s: pipefall %s, %d files\n", branch, commit[:12], version, len(files))
	return nil
}

// gitIn runs git in dir, with no conversion of line endings, and gives its
// output trimmed.
func gitIn(dir string) func(args ...string) (string, error) {
	return func(args ...string) (string, error) {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "core.autocrlf=false"}, args...)...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("git %s: %v: %s", args[0], err, strings.TrimSpace(stderr.String()))
		}
		return strings.TrimSpace(string(out)), nil
	}
}

// copyInto copies a file, making its folder.
func copyInto(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, data, 0o644)
}
