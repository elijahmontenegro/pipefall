// Package register installs pipefall's own copy and keeps its hook entries in
// the user's settings, which do pipefall's work. (Which registration does the
// work of an event, where more than one fires, is internal/standing's.)
//
// The plugin's one hook, the upkeep at a session's start, installs pipefall's
// own copy: a versioned binary in pipefall's own folder, its hook entries in
// the user's settings.json, and its two skills in the user's skills folder:
// /pipefall, and /transcript where no other skill holds that name. The
// entries fire at the start of an agent of a charge, named exactly, and at a
// compaction; the upkeep keeps the charges' names current (charges.go). The
// own copy reads Claude Code's own records and stands down wherever pipefall
// is turned off; when the plugin is uninstalled, and pipefall wasn't
// installed directly, it removes itself.
package register
