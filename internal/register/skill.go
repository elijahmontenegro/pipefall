package register

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/elijahmontenegro/pipefall"
	"github.com/elijahmontenegro/pipefall/internal/own"
)

// skill is a skill pipefall installs into the user's skills folder, with its
// own copy of the text in pipefall's folder, readable wherever the skills
// folder is locked.
type skill struct {
	source func() map[string][]byte // its files, by their paths in its folder
	folder func() string            // where it goes in the user's skills folder
	text   func() string            // pipefall's own copy
	// marked: the folder's name may be the person's own skill's, so the
	// folder is pipefall's only while pipefall's marker is in it. Another's
	// folder is never touched; the skill waits until the name is free.
	marked bool
}

var (
	// chargeSkill is /pipefall, the practice of a charge.
	chargeSkill = skill{source: pipefall.SkillFiles, folder: own.Skills, text: own.SkillText}
	// transcriptSkill is /transcript, pipefall's transcript command.
	transcriptSkill = skill{source: pipefall.TranscriptSkillFiles, folder: own.TranscriptSkills, text: own.TranscriptSkillText, marked: true}
	skills          = []skill{chargeSkill, transcriptSkill}
)

// files is the skill as it is installed: SKILL.md with the binary's and the
// state folder's paths filled in, and the marker where it takes one.
func (s skill) files() map[string][]byte {
	files := s.source()
	text := string(files["SKILL.md"])
	text = strings.ReplaceAll(text, "${PIPEFALL}", filepath.ToSlash(own.Stable()))
	text = strings.ReplaceAll(text, "${PIPEFALL_STATE}", filepath.ToSlash(own.State()))
	files["SKILL.md"] = []byte(text)
	if s.marked {
		files[own.Marker] = []byte(own.MarkerText)
	}
	return files
}

// write writes the skill's files into a folder, those that differ, and
// returns the folders it made.
func (s skill) write(folder string) ([]string, error) {
	var made []string
	for path, data := range s.files() {
		target := filepath.Join(folder, filepath.FromSlash(path))
		if old, err := os.ReadFile(target); err == nil && bytes.Equal(old, data) {
			continue
		}
		dirs, err := own.Mkdirs(filepath.Dir(target))
		made = append(made, dirs...)
		if err != nil {
			return made, err
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return made, err
		}
	}
	return made, nil
}

// waits reports whether the skill's folder is another's: there, and without
// pipefall's marker.
func (s skill) waits() bool {
	if !s.marked {
		return false
	}
	if _, err := os.Stat(s.folder()); err != nil {
		return false
	}
	_, err := os.Stat(filepath.Join(s.folder(), own.Marker))
	return err != nil
}

// install writes the skill into the skills folder, unless the folder is
// another's, and returns the folders it made.
func (s skill) install() ([]string, error) {
	if s.waits() {
		return nil, nil
	}
	return s.write(s.folder())
}

// missing reports whether any of the skill's files is missing from its folder
// or differs, where the folder isn't another's.
func (s skill) missing() bool {
	if s.waits() {
		return false
	}
	for path, data := range s.files() {
		old, err := os.ReadFile(filepath.Join(s.folder(), filepath.FromSlash(path)))
		if err != nil || !bytes.Equal(old, data) {
			return true
		}
	}
	return false
}

// remove takes the skill's files out of its folder, nothing else, and never
// out of another's folder. The marker goes last. The folders go with the rest
// of what pipefall made.
func (s skill) remove() error {
	if s.waits() {
		return nil
	}
	var errs []error
	for path := range s.source() {
		target := filepath.Join(s.folder(), filepath.FromSlash(path))
		if err := os.Remove(target); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	if s.marked && len(errs) == 0 {
		if err := os.Remove(filepath.Join(s.folder(), own.Marker)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
