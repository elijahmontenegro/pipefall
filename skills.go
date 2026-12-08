// Package pipefall holds what the binary carries of the repository: its two
// skills, which pipefall installs into the user's skills folder. The charge
// skill comes with its template and its case study; the transcript skill
// with its design.
package pipefall

import "embed"

//go:embed skill/SKILL.md templates/charge.md docs/case-study.md skill/transcript/SKILL.md docs/transcript.md
var files embed.FS

// SkillFiles is the charge skill's files, by their paths in the skill's
// folder: SKILL.md, templates/charge.md and docs/case-study.md. SKILL.md's
// ${PIPEFALL} and ${PIPEFALL_STATE} are filled in as it is installed.
func SkillFiles() map[string][]byte {
	return read(map[string]string{
		"SKILL.md":            "skill/SKILL.md",
		"templates/charge.md": "templates/charge.md",
		"docs/case-study.md":  "docs/case-study.md",
	})
}

// TranscriptSkillFiles is the transcript skill's files, by their paths in
// the skill's folder: SKILL.md and docs/transcript.md. SKILL.md's
// ${PIPEFALL} is filled in as it is installed.
func TranscriptSkillFiles() map[string][]byte {
	return read(map[string]string{
		"SKILL.md":           "skill/transcript/SKILL.md",
		"docs/transcript.md": "docs/transcript.md",
	})
}

// read is the embedded files named, by the paths they take.
func read(sources map[string]string) map[string][]byte {
	out := map[string][]byte{}
	for path, source := range sources {
		data, err := files.ReadFile(source)
		if err != nil {
			panic(err) // embedded: never
		}
		out[path] = data
	}
	return out
}
