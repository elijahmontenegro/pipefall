package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/update"
)

func TestKeepingTheIndex(t *testing.T) {
	dir := t.TempDir()
	private := filepath.Join(t.TempDir(), "release.key")
	var out bytes.Buffer
	if err := run([]string{"keygen", "-private", private}, &out); err != nil {
		t.Fatal(err)
	}
	public := strings.TrimSpace(out.String())
	if err := run([]string{"keygen", "-private", private}, &out); err == nil {
		t.Error("keygen wrote over a key")
	}
	sums := filepath.Join(dir, "SHA256SUMS")
	os.WriteFile(sums, []byte(strings.Repeat("a", 64)+"  pipefall.exe\n"+strings.Repeat("b", 64)+"  pipefall-linux-amd64\n"), 0o644)
	for _, args := range [][]string{
		{"add", "-private", private, "-dir", dir, "-version", "0.2.0", "-sums", sums},
		{"add", "-private", private, "-dir", dir, "-version", "v0.3.0", "-sums", sums},
		{"withdraw", "-private", private, "-dir", dir, "-version", "0.2.0"},
	} {
		if err := run(args, &out); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	if err := run([]string{"add", "-private", private, "-dir", dir, "-version", "0.3.0", "-sums", sums}, &out); err == nil {
		t.Error("a release was added twice")
	}
	out.Reset()
	if err := run([]string{"verify", "-key", public, "-dir", dir}, &out); err != nil || !strings.Contains(out.String(), "number 3, with 2 releases") {
		t.Errorf("verify: %v %s", err, out.String())
	}
	data, _ := os.ReadFile(filepath.Join(dir, "RELEASES"))
	sig, _ := os.ReadFile(filepath.Join(dir, "RELEASES.sig"))
	if err := update.Verify(data, sig, public); err != nil {
		t.Fatal(err)
	}
	ix, _ := update.Parse(data)
	if r := ix.Choose("latest", "pipefall.exe", ix.Releases[0].Published, nil); r == nil || r.Version != "0.3.0" {
		t.Errorf("the index chooses %+v", r)
	}
	for _, r := range ix.Releases {
		if r.Withdrawn != (r.Version == "0.2.0") || r.Files["pipefall-linux-amd64"] != strings.Repeat("b", 64) {
			t.Errorf("release %+v", r)
		}
	}
	// An index altered by hand is refused, not built on.
	os.WriteFile(filepath.Join(dir, "RELEASES"), append(data, '\n'), 0o644)
	if err := run([]string{"withdraw", "-private", private, "-dir", dir, "-version", "0.3.0"}, &out); err == nil {
		t.Error("an altered index was built on")
	}
}
