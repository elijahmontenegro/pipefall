// Command releases makes pipefall's releases. It keeps the release index,
// RELEASES, and its signature, RELEASES.sig (internal/update says what they
// hold), and turns a build into what a release puts out: the files of the
// GitHub release, and the plugin as Claude Code installs it, which goes on
// the repository's plugin branch, the marketplace people add. The release
// workflow (.github/workflows/release.yml) runs make and push; the private
// release key is kept out of every repository.
//
//	go run ./tools/releases keygen -private FILE
//	    make the release key: its private half into FILE, its public half
//	    printed, for internal/update/key.go, install.sh and install.ps1
//	go run ./tools/releases add -private FILE -dir DIR -version V -sums SHA256SUMS
//	    add a release, its binaries' checksums from the build's SHA256SUMS
//	go run ./tools/releases withdraw -private FILE -dir DIR -version V
//	    mark a release withdrawn: no updater or installer takes it again
//	go run ./tools/releases verify -key PUBLIC -dir DIR
//	    check DIR's index against the public key
//	go run ./tools/releases make -version vV -dist DIR -index DIR -out DIR
//	                         -source OWNER/REPO -commit C
//	    make release vV from the build in -dist: OUT/assets, the files of the
//	    GitHub release, and OUT/plugin, the plugin with its binaries
//	go run ./tools/releases push -tree DIR -repo URL [-message M]
//	    put the plugin in DIR on the repository's plugin branch, as one
//	    commit in place of the build there; nothing to do when the branch
//	    holds these files already
//
// add, withdraw and make read the index there is, if any, check its
// signature, raise its sequence by one, and write both files again. Publish
// them as assets of the newest release, a withdrawal included. Every command
// that signs takes the key from -private, or else from the environment
// variable PIPEFALL_RELEASE_KEY, as the release workflow passes it.
package main

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/release"
	"github.com/elijahmontenegro/pipefall/internal/update"
)

// keyEnv names the environment variable that holds the private release key,
// as -private's file does: base64 of the key's 32-byte seed.
const keyEnv = "PIPEFALL_RELEASE_KEY"

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "releases:", err)
		os.Exit(1)
	}
}

// options are every command's flags; each command reads its own.
type options struct {
	private, dir, version, sums, key string
	dist, index, out, root, source   string
	commit, tree, repo, message      string
}

// flags is the flag set of a command, which every command shares.
func flags(command string) (*flag.FlagSet, *options) {
	o := &options{}
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.StringVar(&o.private, "private", "", "the private key's file (default: $"+keyEnv+")")
	fs.StringVar(&o.dir, "dir", ".", "the folder of RELEASES and RELEASES.sig")
	fs.StringVar(&o.version, "version", "", "the release")
	fs.StringVar(&o.sums, "sums", "", "the build's SHA256SUMS")
	fs.StringVar(&o.key, "key", "", "the public key, base64")
	fs.StringVar(&o.dist, "dist", "dist", "the build: the binaries and SHA256SUMS")
	fs.StringVar(&o.index, "index", "", "the folder of the index so far; none for the first release")
	fs.StringVar(&o.out, "out", "", "the folder to make the release in")
	fs.StringVar(&o.root, "root", "", "the source (default: the module's folder)")
	fs.StringVar(&o.source, "source", "", "the source's repository on GitHub, owner/repo")
	fs.StringVar(&o.commit, "commit", "", "the commit the release is built from")
	fs.StringVar(&o.tree, "tree", "", "the plugin's folder, as make wrote it")
	fs.StringVar(&o.repo, "repo", "", "the repository whose plugin branch push writes, as git reaches it")
	fs.StringVar(&o.message, "message", "", "the commit's message (default: pipefall <version>)")
	return fs, o
}

func run(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: releases keygen|add|withdraw|verify|make|push [flags]")
	}
	fs, o := flags(args[0])
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments %q", fs.Args())
	}
	o.version = strings.TrimPrefix(o.version, "v")
	switch args[0] {
	case "keygen":
		if o.private == "" {
			return errors.New("keygen needs -private FILE")
		}
		pub, priv, err := ed25519.GenerateKey(nil)
		if err != nil {
			return err
		}
		f, err := os.OpenFile(o.private, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err // never over a key there already
		}
		fmt.Fprintln(f, base64.StdEncoding.EncodeToString(priv.Seed()))
		if err := f.Close(); err != nil {
			return err
		}
		fmt.Fprintln(stdout, base64.StdEncoding.EncodeToString(pub))
		return nil
	case "verify":
		ix, err := read(o.dir, o.key)
		if err != nil {
			return err
		}
		if ix == nil {
			return errors.New("there is no index in " + o.dir)
		}
		fmt.Fprintf(stdout, "the index is signed, number %d, with %d releases\n", ix.Sequence, len(ix.Releases))
		return nil
	case "add", "withdraw":
		priv, err := privateKey(o.private)
		if err != nil {
			return err
		}
		if !release.Valid(o.version) {
			return fmt.Errorf("%q is not a version", o.version)
		}
		return sign(o.dir, o.dir, priv, func(ix *update.Index) error {
			if args[0] == "add" {
				return add(ix, o.version, o.sums)
			}
			return withdraw(ix, o.version)
		})
	case "make":
		return makeRelease(o, stdout)
	case "push":
		return push(o, stdout)
	}
	return fmt.Errorf("unknown command %q", args[0])
}

// sign reads the index in from, checked against priv's public half, changes
// it, raises its sequence and writes it, signed, into to.
func sign(from, to string, priv ed25519.PrivateKey, change func(*update.Index) error) error {
	ix, err := read(from, base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey)))
	if err != nil {
		return err
	}
	if ix == nil {
		ix = &update.Index{}
	}
	if err := change(ix); err != nil {
		return err
	}
	ix.Sequence++
	data := ix.Format()
	if err := os.WriteFile(filepath.Join(to, "RELEASES"), data, 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(to, "RELEASES.sig"), ed25519.Sign(priv, data), 0o644)
}

// read is the index in dir, checked against key, or nil when there is none.
func read(dir, key string) (*update.Index, error) {
	data, err := os.ReadFile(filepath.Join(dir, "RELEASES"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	sig, err := os.ReadFile(filepath.Join(dir, "RELEASES.sig"))
	if err != nil {
		return nil, err
	}
	if err := update.Verify(data, sig, key); err != nil {
		return nil, err
	}
	return update.Parse(data)
}

// privateKey reads the release key from path, or, with no path, from
// $PIPEFALL_RELEASE_KEY.
func privateKey(path string) (ed25519.PrivateKey, error) {
	text, from := os.Getenv(keyEnv), "$"+keyEnv
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		text, from = string(data), path
	} else if strings.TrimSpace(text) == "" {
		return nil, errors.New("no release key: pass -private FILE, or set " + keyEnv +
			" (the release workflow takes it from the secret of that name in the repository's environment release;" +
			" `go run ./tools/releases keygen` makes a key)")
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New(from + " is not a release key: it should be base64 of 32 bytes, as keygen writes it")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// readSums reads a SHA256SUMS: file name -> SHA-256, hex.
func readSums(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	files := map[string]string{}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		f := strings.Fields(scanner.Text())
		if len(f) == 2 {
			files[strings.TrimPrefix(f[1], "*")] = strings.ToLower(f[0])
		}
	}
	if len(files) == 0 {
		return nil, errors.New(path + " lists no files")
	}
	return files, nil
}

// add adds a release published now, its files from a SHA256SUMS.
func add(ix *update.Index, version, sums string) error {
	for _, r := range ix.Releases {
		if r.Version == version {
			return errors.New(version + " is in the index already")
		}
	}
	files, err := readSums(sums)
	if err != nil {
		return err
	}
	ix.Releases = append(ix.Releases, update.Release{Version: version, Published: time.Now().UTC(), Files: files})
	return nil
}

func withdraw(ix *update.Index, version string) error {
	for i := range ix.Releases {
		if ix.Releases[i].Version == version {
			ix.Releases[i].Withdrawn = true
			return nil
		}
	}
	return errors.New(version + " isn't in the index")
}
