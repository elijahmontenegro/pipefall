package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/claude"
)

func write(t *testing.T, dir, name, text string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSpreadTakesEverySize(t *testing.T) {
	dir := t.TempDir()
	var files []string
	for i := 1; i <= 10; i++ {
		files = append(files, write(t, dir, string(rune('a'+i))+".jsonl", strings.Repeat("x", i*100)))
	}
	got := spread(files, 3, 0)
	if len(got) != 3 || got[0] != files[0] || got[2] != files[9] {
		t.Errorf("spread = %v", got)
	}
	if got := spread(files, 3, 0.0005); len(got) != 3 || got[2] != files[4] {
		t.Errorf("with a limit of 500 bytes: %v", got)
	}
}

func TestPrivate(t *testing.T) {
	home, _ := os.UserHomeDir()
	for _, p := range []string{
		filepath.Join(claude.Home(), "projects", "x", "y.jsonl"),
		filepath.Join(home, "Downloads", "conversation.json"),
	} {
		if !private(p) {
			t.Errorf("%s is not taken as private", p)
		}
	}
	if private(filepath.Join(t.TempDir(), "made-up.jsonl")) {
		t.Error("a test's own file is taken as private")
	}
}

func TestBatchesAreDisjointAndCoverEveryFile(t *testing.T) {
	dir := t.TempDir()
	var files []string
	for i := range 23 {
		files = append(files, write(t, dir, "f"+string(rune('a'+i))+".jsonl", strings.Repeat("x", (i*37)%101+1)))
	}
	seen := map[string]int{}
	for k := 1; k <= 4; k++ {
		part, err := batch(files, fmt.Sprintf("%d/4", k))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range part {
			seen[f]++
		}
	}
	if len(seen) != len(files) {
		t.Errorf("the batches hold %d of %d files", len(seen), len(files))
	}
	for f, n := range seen {
		if n != 1 {
			t.Errorf("%s is in %d batches", filepath.Base(f), n)
		}
	}
	if _, err := batch(files, "5/4"); err == nil {
		t.Error("batch 5 of 4 was taken")
	}
	// A live log grows between one batch's run and the next, and stays in
	// its batch.
	before, _ := batch(files, "2/4")
	os.WriteFile(files[0], []byte(strings.Repeat("y", 5000)), 0o644)
	if after, _ := batch(files, "2/4"); !slices.Equal(before, after) {
		t.Error("a log that grew moved to another batch")
	}
}

func TestALongListLeavesTheRenderersFlagsAlone(t *testing.T) {
	dir := t.TempDir()
	list := write(t, dir, "list.txt", "one.jsonl\ntwo.jsonl\nthree.jsonl\n")
	var o options
	files, flags, err := o.parse(flag.NewFlagSet("render", flag.ContinueOnError),
		[]string{"-a", list, "-scratch", filepath.Join(dir, "s"), "-list", list, "--", "--verbose", "--no-tools"})
	if err != nil || len(files) != 3 || !slices.Equal(flags, []string{"--verbose", "--no-tools"}) {
		t.Errorf("files %q, flags %q, %v", files, flags, err)
	}
}

func TestANotesSizeIsReadWhateverTheLogIsCalled(t *testing.T) {
	dir := t.TempDir()
	doc := filepath.Join(dir, "a-title_2026-01-01-x_transcript.md")
	// The document names its own folder, in the note on the whole record;
	// its size is counted as if it named OUT/.
	content := "# Context\n\nThe whole record is at " + filepath.Join(dir, "a_all.md") + "\n\n# Session: a title\nbody\n"
	os.WriteFile(doc, []byte(content), 0o644)
	notes := fmt.Sprintf("transcript: wrote %s (%d chars) from 2026-01-01-x (2).jsonl\n", doc, len([]rune(content)))
	os.WriteFile(filepath.Join(dir, notesFile), []byte(notes), 0o644)
	got, err := notesOf(dir, map[string]string{"document": doc})
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("transcript: wrote OUT/a-title_2026-01-01-x_transcript.md (%d chars) from 2026-01-01-x (2).jsonl",
		len([]rune(strings.ReplaceAll(content, dir+string(filepath.Separator), "OUT/"))))
	if len(got) != 1 || got[0] != want {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestAWholeDocumentIsEveryLineWithItsFolderWrittenOUT(t *testing.T) {
	dir := t.TempDir()
	at := filepath.Join(dir, "a_all.md")
	doc := "# A made-up title\n\n**The whole record is at `" + at + "`**\n\n# Session: one\nsaid\r\nthis\n"
	lines, err := whole(write(t, dir, "a.md", doc))
	want := []string{"# A made-up title", "", "**The whole record is at `OUT/a_all.md`**", "", "# Session: one", "said\r", "this"}
	if err != nil || !slices.Equal(lines, want) {
		t.Errorf("%q, %v", lines, err)
	}
}
