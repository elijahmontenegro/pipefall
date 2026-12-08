// Command hooksjson writes the plugin's hooks/hooks.json from the binary's
// constants (internal/hooks):
//
//	go run ./tools/hooksjson
//
// A test fails while the committed file differs from what it writes.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/elijahmontenegro/pipefall/internal/hooks"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "hooksjson:", err)
		os.Exit(1)
	}
}

func run() error {
	root, err := moduleRoot()
	if err != nil {
		return err
	}
	path := filepath.Join(root, "hooks", "hooks.json")
	data := hooks.Plugin()
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		fmt.Println(path, "is up to date")
		return nil
	}
	staging := path + ".new"
	if err := os.WriteFile(staging, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(staging, path); err != nil {
		return err
	}
	fmt.Println("wrote", path)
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
