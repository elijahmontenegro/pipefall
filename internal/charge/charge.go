// Package charge knows a charge: an agent type whose definition takes one,
// the latest earlier agent of it in a project, and that agent's log rendered
// as a transcript, in this process, once however many parts ask.
//
// A charge is a kind of agent (a builder, a front-end engineer) whose work runs
// longer than one agent's context. When one agent of it fills its context and
// stops, the next starts with its predecessors' transcript inserted before its
// first word. An agent's definition takes the charge with one line in its
// frontmatter, `pipefall: true`; Claude Code ignores a key it does not know.
package charge

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/targs"
	"github.com/elijahmontenegro/pipefall/internal/text"
	"github.com/elijahmontenegro/pipefall/internal/transcript"
)

// Sessions is how many sessions of the previous agent's log go in when its
// definition does not say: one more than a person usually renders, since an
// agent stopped partway says little. The transcript tool follows the chain
// through the handover each agent was given, so the sessions can be the
// previous agent's and the ones before it.
const Sessions = 3

// Share is how much of what the previous agent held when it stopped, or of
// parts.Floor if it held less, its handover may take, when the definition does
// not say: a quarter, as a restore takes of what a session held before it
// compacted.
const Share = 0.25

// Lines is the cap on a handover's lines: the renderer's own default, about
// 3,000, as a restore has it. Transcripts much longer fill a context window
// fast. The budget may then leave out more, never add.
const Lines = targs.DefaultAround

// Wait is how long a part waits for the rendering, or for the part before it.
const Wait = 240 * time.Second

// Charge is an agent type that carries a charge, as its definition declares it.
type Charge struct {
	Name       string
	Definition string
	Sessions   int
	// Share is how much of what the previous agent held its handover may
	// take: the definition's pipefall-share, else Share.
	Share float64
	// ShareSet says the definition gave Share.
	ShareSet bool
	// ShareError says what is wrong with the definition's pipefall-share
	// when it is not a share, above 0 and at most 1: Share is then the
	// default.
	ShareError string
	Memory     string
}

// Frontmatter is the simple `key: value` lines of a Markdown file's
// frontmatter.
func Frontmatter(path string) map[string]string {
	fields := map[string]string{}
	content, err := text.ReadFile(path)
	if err != nil || !strings.HasPrefix(content, "---") {
		return fields
	}
	lines := text.SplitLines(content, false)
	for _, line := range lines[1:] {
		if text.TrimSpace(line) == "---" {
			break
		}
		key, value, colon := strings.Cut(line, ":")
		if colon && text.TrimSpace(key) != "" && !strings.HasPrefix(key, " ") && !strings.HasPrefix(key, "\t") {
			fields[text.TrimSpace(key)] = strings.Trim(text.TrimSpace(value), `"'`)
		}
	}
	return fields
}

// ProjectDefinitions is a project's folder of agent definitions.
func ProjectDefinitions(project string) string { return filepath.Join(project, ".claude", "agents") }

// PersonsDefinitions is the person's folder of agent definitions, for every
// project.
func PersonsDefinitions() string { return filepath.Join(claude.Home(), "agents") }

// DefinitionFolders are where agent definitions live, the project's before the
// person's.
func DefinitionFolders(project string) []string {
	return []string{ProjectDefinitions(project), PersonsDefinitions()}
}

// definitions are the Markdown files of a folder, in SortPaths' order.
func definitions(folder string) []string {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil
	}
	var paths []string
	for _, entry := range entries {
		if claude.MatchName(entry.Name(), "", ".md") {
			paths = append(paths, filepath.Join(folder, entry.Name()))
		}
	}
	claude.SortPaths(paths)
	return paths
}

// marks reports whether a definition's frontmatter takes a charge.
func marks(fields map[string]string) bool {
	switch strings.ToLower(fields["pipefall"]) {
	case "true", "yes", "on", "1":
		return true
	}
	return false
}

// Marked is the names of the charges a folder of definitions declares, sorted:
// for each name, the first definition that names it decides, as for Find.
func Marked(folder string) []string {
	seen := map[string]bool{}
	var names []string
	for _, path := range definitions(folder) {
		fields := Frontmatter(path)
		name, ok := fields["name"]
		if !ok || name == "" || seen[name] {
			continue
		}
		seen[name] = true
		if marks(fields) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// Find is the charge an agent type carries, or nil when its definition does
// not take one (or it has no definition here, as Claude Code's own agents do
// not). The first definition that names the type decides.
func Find(agentType, project string) *Charge {
	for _, folder := range DefinitionFolders(project) {
		if info, err := os.Stat(folder); err != nil || !info.IsDir() {
			continue
		}
		for _, path := range definitions(folder) {
			fields := Frontmatter(path)
			if name, ok := fields["name"]; !ok || name != agentType {
				continue
			}
			if !marks(fields) {
				return nil
			}
			sessions := Sessions
			if value, ok := fields["pipefall-sessions"]; ok {
				if n, ok := text.ParseInt(value); ok {
					sessions = n
				}
			}
			c := &Charge{Name: agentType, Definition: path, Sessions: max(1, sessions), Share: Share, Memory: fields["memory"]}
			if value, ok := fields["pipefall-share"]; ok {
				if share, err := strconv.ParseFloat(text.TrimSpace(value), 64); err == nil && share > 0 && share <= 1 {
					c.Share, c.ShareSet = share, true
				} else {
					c.ShareError = fmt.Sprintf("pipefall-share %q is not above 0 and at most 1", value)
				}
			}
			return c
		}
	}
	return nil
}

// Budget is how much of the next agent's context a handover may take: a share
// of what the previous agent held when it stopped, or of parts.Floor if it
// held less. A log that records no usage counts as holding less: the floor is
// the smallest context window, so its share fits any agent.
type Budget struct {
	Held  int64   // the tokens the previous agent held when it stopped; 0 when its log does not say
	Share float64 // how much of them the handover may take
}

// Budget is the handover's budget when the previous agent's log is log, as it
// stood at size bytes: what its last reply was given (claude.Held).
func (c *Charge) Budget(log string, size int64) Budget {
	return Budget{Held: claude.Held(log, size), Share: c.Share}
}

// Tokens is the budget in tokens: the share of what the agent held, or of
// parts.Floor if it held less or its log does not say.
func (b Budget) Tokens() int64 {
	return int64(float64(max(b.Held, parts.Floor)) * b.Share)
}

// Count is how many parts of these pieces go in, with count hook entries: the
// first and as many of the newest as fit in the budget (parts.Fit). where is
// the rendering the first part's note names.
func (b Budget) Count(pieces []string, count int, where string) int {
	return parts.Fit(pieces, count, int(b.Tokens())*parts.CharsPerToken, parts.Label, where)
}

// Says is the budget in words, and where it comes from: for `pipefall next`
// and `pipefall check`, log being the previous agent's.
func (b Budget) Says(c *Charge, log string) string {
	share := "a quarter"
	if b.Share != Share {
		share = strconv.FormatFloat(b.Share, 'f', -1, 64)
	}
	switch {
	case c.ShareError != "":
		share += ", the default (in " + c.Definition + ", " + c.ShareError + ")"
	case c.ShareSet:
		share += " (pipefall-share in " + c.Definition + ")"
	}
	floor := text.Commas(parts.Floor)
	switch {
	case b.Held <= 0:
		return fmt.Sprintf("about %s tokens, %s of %s tokens, since no reply in %s records its usage",
			text.Commas(b.Tokens()), share, floor, filepath.Base(log))
	case b.Held < parts.Floor:
		return fmt.Sprintf("about %s tokens, %s of %s tokens, since %s held %s when it stopped, as its last reply's usage says",
			text.Commas(b.Tokens()), share, floor, filepath.Base(log), text.Commas(b.Held))
	}
	return fmt.Sprintf("about %s tokens, %s of the %s tokens %s held when it stopped, as its last reply's usage says",
		text.Commas(b.Tokens()), share, text.Commas(b.Held), filepath.Base(log))
}

// MemoryIndex is the index of the memory Claude Code keeps for the charge,
// where its definition asks for one, or "".
func (c *Charge) MemoryIndex(project string) string {
	var folder string
	switch strings.ToLower(c.Memory) {
	case "local":
		folder = filepath.Join(project, ".claude", "agent-memory-local")
	case "project":
		folder = filepath.Join(project, ".claude", "agent-memory")
	case "user":
		folder = filepath.Join(claude.Home(), "agent-memory")
	default:
		return ""
	}
	return filepath.Join(folder, c.Name, "MEMORY.md")
}

// OfType reports whether an agent is of this type: as its meta file says, or,
// when that file cannot be read, as the SubagentStart hook its log records
// near its start says. A restart once left an agent's meta file as nothing but
// null bytes, and the agent was passed over for an older one.
func OfType(meta, log, agentType string) bool {
	if recorded, readable := claude.AgentType(meta); readable {
		return recorded == agentType
	}
	return claude.HookMark(log, agentType)
}

// mtime is a file's modification time in seconds, as a float that keeps its
// nanoseconds: the form in which logs' times are compared.
func mtime(info fs.FileInfo) float64 {
	t := info.ModTime()
	return float64(t.Unix()) + float64(t.Nanosecond())*1e-9
}

// PreviousLog is the log of the latest earlier agent of this type in the
// project, across all its sessions, by its log's time, or "". startingID is
// the agent starting, which is never its own predecessor; "" when none is.
func PreviousLog(projectFolder, agentType, startingID string) string {
	return PreviousLogBefore(projectFolder, agentType, startingID, time.Time{})
}

// PreviousLogBefore is PreviousLog among the logs last written before a time,
// when one is given: the previous agent as it stood then.
func PreviousLogBefore(projectFolder, agentType, startingID string, before time.Time) string {
	latest, latestTime := "", 0.0
	sessions, _ := os.ReadDir(projectFolder)
	for _, session := range sessions {
		folder := filepath.Join(projectFolder, session.Name(), "subagents")
		entries, err := os.ReadDir(folder)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !claude.MatchName(entry.Name(), "agent-", ".meta.json") {
				continue
			}
			name := strings.TrimSuffix(entry.Name(), ".meta.json")
			log := filepath.Join(folder, name+".jsonl")
			if startingID != "" && name == "agent-"+startingID {
				continue
			}
			info, err := os.Stat(log)
			if err != nil || (!before.IsZero() && !info.ModTime().Before(before)) {
				continue
			}
			if !OfType(filepath.Join(folder, entry.Name()), log, agentType) {
				continue
			}
			if t := mtime(info); latest == "" || t > latestTime {
				latest, latestTime = log, t
			}
		}
	}
	return latest
}

// Transcript renders as `pipefall transcript` does, in this process, and gives
// the files it wrote. A test puts a stand-in in its place.
var Transcript = transcript.Render

// DataRoot is pipefall's state folder: the one given (a tool's --data), else
// the own copy's, which every registration shares whatever
// CLAUDE_PLUGIN_DATA says, so that they can agree on who claimed an event.
func DataRoot(given string) string {
	if given != "" {
		return filepath.Clean(given)
	}
	return own.State()
}

// Renderings is the folder of one project's renderings and part markers.
func Renderings(projectFolder, data string) (string, error) {
	folder := filepath.Join(data, filepath.Base(projectFolder))
	return folder, os.MkdirAll(folder, 0o755)
}

// RenderingStem names one rendering of the log, as the log and pipefall stand
// now, so a rendering is made once and reused until either changes: the
// renderer is this program, known by its file's time.
func RenderingStem(log string, sessions int) (string, error) {
	info, err := os.Stat(log)
	if err != nil {
		return "", err
	}
	return StemOf(log, info, sessions), nil
}

// StemOf is RenderingStem for the log as info found it, so that a start names
// its rendering and reads its budget from one look at the log.
func StemOf(log string, info fs.FileInfo, sessions int) string {
	return fmt.Sprintf("%s-%d-%d-%d-last%d", claude.Stem(log), info.Size(),
		info.ModTime().UnixNano(), built(), sessions)
}

// built is when this program's file was written, in Unix nanoseconds, or 0.
func built() int64 {
	exe, err := os.Executable()
	if err != nil {
		return 0
	}
	info, err := os.Stat(exe)
	if err != nil {
		return 0
	}
	return info.ModTime().UnixNano()
}

// beforeLock runs between a part's look for the rendering and its try for the
// lock: a test puts another part's finishing there.
var beforeLock = func() {}

// Render is the log's transcript, rendered once however many parts ask for it:
// the first to take the lock renders, and the rest wait for its rendering.
func Render(log string, sessions int, folder string) (string, error) {
	stem, err := RenderingStem(log, sessions)
	if err != nil {
		return "", err
	}
	done := filepath.Join(folder, stem+".md")
	lock := filepath.Join(folder, stem+".lock")
	deadline := time.Now().Add(Wait)
	for !claude.Exists(done) {
		beforeLock()
		f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			// On Windows a lock being deleted refuses access for a moment:
			// that is the lock being busy too.
			if !errors.Is(err, fs.ErrExist) && !errors.Is(err, fs.ErrPermission) {
				return "", err
			}
			info, err := os.Stat(lock)
			if err != nil {
				continue
			}
			if time.Since(info.ModTime()) > Wait {
				os.Remove(lock)
			} else if time.Now().After(deadline) {
				return "", fmt.Errorf("no transcript of %s after %s", filepath.Base(log), Wait)
			}
			time.Sleep(200 * time.Millisecond)
			continue
		}
		f.Close()
		// The part that held the lock may have finished since this one
		// looked: it puts its rendering in place before it lets the lock go,
		// so the rendering is there now, and is not made again.
		if claude.Exists(done) {
			os.Remove(lock)
			break
		}
		err = renderInto(log, sessions, filepath.Join(folder, stem+".rendering.md"), done)
		os.Remove(lock)
		if err != nil {
			return "", err
		}
	}
	return ReadPlaced(done)
}

// ReadPlaced reads a file another process puts in place whole, by renaming
// it there. Windows refuses to open such a file for a moment, while the
// rename finishes or a scanner looks at it ("being used by another process"),
// so it tries again for a while; only a file that isn't there fails at once.
// An event's parts all read the rendering the moment it appears.
func ReadPlaced(path string) (string, error) {
	deadline := time.Now().Add(10 * time.Second)
	for {
		s, err := text.ReadFile(path)
		var opening *fs.PathError
		if err == nil || !errors.As(err, &opening) || errors.Is(err, fs.ErrNotExist) || time.Now().After(deadline) {
			return s, err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// renderInto renders the log with the renderer's cap (Lines), and puts the
// rendering in place once it is whole. The budget then fits what goes in
// (Budget.Count): a handover is the smaller of the two.
func renderInto(log string, sessions int, rendering, done string) error {
	if _, err := Transcript(log, "--last", fmt.Sprint(sessions), "--cap", fmt.Sprint(Lines), "-o", rendering); err != nil {
		return err
	}
	return os.Rename(rendering, done)
}
