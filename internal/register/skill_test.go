package register

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/release"
)

// status is what `pipefall status` says.
func status(t *testing.T) string {
	t.Helper()
	var out bytes.Buffer
	Status("", &out)
	return out.String()
}

// transcriptSkillIn checks that pipefall's transcript skill is whole in its
// folder, marked as pipefall's, with the binary's path filled in.
func transcriptSkillIn(t *testing.T) {
	t.Helper()
	text, err := os.ReadFile(filepath.Join(own.TranscriptSkills(), "SKILL.md"))
	if err != nil || !strings.Contains(string(text), "name: transcript") || strings.Contains(string(text), "${PIPEFALL") ||
		!strings.Contains(string(text), filepath.ToSlash(own.Stable())+`" transcript`) {
		t.Fatalf("the transcript skill: %v", err)
	}
	for _, f := range []string{"docs/transcript.md", own.Marker} {
		if _, err := os.Stat(filepath.Join(own.TranscriptSkills(), filepath.FromSlash(f))); err != nil {
			t.Errorf("the transcript skill's %s: %v", f, err)
		}
	}
	if !strings.Contains(status(t), "the transcript skill: in "+own.TranscriptSkills()) {
		t.Errorf("status:\n%s", status(t))
	}
}

// TestTheTranscriptSkillGoesInWhereItsNameIsFree: into a clean Claude home it
// goes in beside the charge skill, marked as pipefall's; uninstall takes it
// out, folder and all, and leaves the person's own skill.
func TestTheTranscriptSkillGoesInWhereItsNameIsFree(t *testing.T) {
	w := setup(t)
	if _, err := Install(binary(t, t.TempDir(), "0.3.0"), "0.3.0", Directly, false); err != nil {
		t.Fatal(err)
	}
	transcriptSkillIn(t)
	if _, err := os.Stat(filepath.Join(own.TranscriptSkillText(), "SKILL.md")); err != nil {
		t.Errorf("pipefall's own copy of the transcript skill: %v", err)
	}
	if err := Uninstall(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(own.TranscriptSkills()); !os.IsNotExist(err) {
		left, _ := filepath.Glob(filepath.Join(own.TranscriptSkills(), "*"))
		t.Errorf("the transcript skill is still there, holding %v", left)
	}
	if data, _ := os.ReadFile(filepath.Join(w.home, "skills", "theirs", "SKILL.md")); string(data) != "their skill" {
		t.Error("the person's own skill changed")
	}
}

// TestAnotherTranscriptSkillIsLeftAlone: where a skill of the person's holds
// the name, pipefall touches nothing in its folder, by install, upkeep or
// uninstall, and status says why in one line. Once the name is free, the
// upkeep puts pipefall's in, and uninstall takes it out.
func TestAnotherTranscriptSkillIsLeftAlone(t *testing.T) {
	setup(t)
	theirs := map[string]string{"SKILL.md": "---\nname: transcript\n---\ntheir own\n", "render.sh": "echo theirs\n"}
	for name, text := range theirs {
		os.MkdirAll(own.TranscriptSkills(), 0o755)
		os.WriteFile(filepath.Join(own.TranscriptSkills(), name), []byte(text), 0o644)
	}
	untouched := func(when string) {
		t.Helper()
		entries, _ := os.ReadDir(own.TranscriptSkills())
		if len(entries) != len(theirs) {
			t.Errorf("%s: their folder holds %d files, not %d", when, len(entries), len(theirs))
		}
		for name, text := range theirs {
			if data, err := os.ReadFile(filepath.Join(own.TranscriptSkills(), name)); err != nil || string(data) != text {
				t.Errorf("%s: their %s changed: %v", when, name, err)
			}
		}
	}

	if _, err := Install(binary(t, t.TempDir(), "0.3.0"), "0.3.0", ByPlugin, false); err != nil {
		t.Fatal(err)
	}
	untouched("after the install")
	if _, err := os.Stat(filepath.Join(own.TranscriptSkillText(), "SKILL.md")); err != nil {
		t.Errorf("pipefall's own copy of the transcript skill: %v", err)
	}
	var lines []string
	for _, l := range strings.Split(status(t), "\n") {
		if strings.Contains(l, "the transcript skill") {
			lines = append(lines, l)
		}
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "waits, as "+own.TranscriptSkills()+" is another skill's folder") ||
		!strings.Contains(lines[0], own.TranscriptSkillText()) {
		t.Errorf("status says of the transcript skill: %q", lines)
	}

	own.Self, release.Version = func() string { return own.Binary("0.3.0") }, "0.3.0"
	if out := upkeep(t, "s1"); out != "" {
		t.Errorf("upkeep said %q", out)
	}
	untouched("after the upkeep")

	// The name is free: the next upkeep puts pipefall's in.
	os.RemoveAll(own.TranscriptSkills())
	upkeep(t, "s2")
	transcriptSkillIn(t)
	if err := Uninstall(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(own.TranscriptSkills()); !os.IsNotExist(err) {
		t.Errorf("the transcript skill the upkeep put in is still there: %v", err)
	}
}

// TestAFolderWhoseMarkerWentIsThePersons: a person who deletes the marker
// takes the folder: pipefall leaves it, and its files, from then on.
func TestAFolderWhoseMarkerWentIsThePersons(t *testing.T) {
	setup(t)
	if _, err := Install(binary(t, t.TempDir(), "0.3.0"), "0.3.0", Directly, false); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(own.TranscriptSkills(), own.Marker))
	os.WriteFile(filepath.Join(own.TranscriptSkills(), "SKILL.md"), []byte("mine now"), 0o644)
	own.Self, release.Version = func() string { return own.Binary("0.3.0") }, "0.3.0"
	upkeep(t, "s1")
	if err := Uninstall(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(own.TranscriptSkills(), "SKILL.md")); err != nil || string(data) != "mine now" {
		t.Errorf("the person's folder: %q %v", data, err)
	}
}
