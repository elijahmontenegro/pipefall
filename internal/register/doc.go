// Package register keeps pipefall registered twice, as the plugin and in the
// user's own settings. (Which one does the work is internal/standing's.)
//
// The plugin's first run installs pipefall's own copy: a versioned binary in
// pipefall's own folder, its hook entries in the user's settings.json, and
// its two skills in the user's skills folder: /pipefall, and /transcript
// where no other skill holds that name. From then on both registrations
// fire on every event; the first to claim an event does it, and the other's
// parts exit silently. The settings side reads Claude Code's own records and
// stands down wherever the plugin is turned off; when the plugin is
// uninstalled, and pipefall wasn't installed directly, it removes itself.
package register
