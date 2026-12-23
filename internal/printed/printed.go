// Package printed keeps pipefall's own record of what its hooks printed into
// each session: a fingerprint of every text a handover's or a restore's part
// gave Claude Code, with the agent or session it went to, the event and the
// part. What pipefall put into a session is then known by pipefall's record,
// whatever Claude Code records of the hook that printed it: some sessions
// record each hook's command, others only "command hook N".
package printed

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/own"
)

// Keep is how long a record is kept after its last text: longer than Claude
// Code keeps a session's log unless told otherwise (30 days). A transcript of
// an older log knows pipefall's texts by how they open instead.
const Keep = 90 * 24 * time.Hour

// Print is one text a part printed.
type Print struct {
	Kind  string    `json:"kind"`  // handover or restore
	Event string    `json:"event"` // the hook's event: SubagentStart or SessionStart
	Part  int       `json:"part"`
	Parts int       `json:"parts"` // the entries the hook has
	Hash  string    `json:"sha256"`
	At    time.Time `json:"at"`
}

// Folder is where the records are kept, one file for each agent or session.
func Folder() string { return filepath.Join(own.State(), "printed") }

// Hash is the fingerprint of a text: its SHA-256, in hex.
func Hash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// valid reports whether name can name a record's file: an agent's or a
// session's id, with nothing that could reach outside the folder.
func valid(name string) bool {
	if name == "" || len(name) > 200 {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// Note adds what a part printed to the record of name, the agent's id for a
// handover, the session's for a restore: one line, appended in one write, so
// that parts printing at once keep whole lines. The first part also takes
// away the records not written to for Keep.
func Note(name string, p Print, text string) error {
	if !valid(name) {
		return nil
	}
	p.Hash = Hash(text)
	if p.At.IsZero() {
		p.At = time.Now().UTC()
	}
	if err := os.MkdirAll(Folder(), 0o755); err != nil {
		return err
	}
	if p.Part == 1 {
		Prune(time.Now())
	}
	line, err := json.Marshal(p)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(Folder(), name+".jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// Prune takes away the records not written to for Keep.
func Prune(now time.Time) {
	entries, _ := os.ReadDir(Folder())
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && strings.HasSuffix(entry.Name(), ".jsonl") && now.Sub(info.ModTime()) > Keep {
			os.Remove(filepath.Join(Folder(), entry.Name()))
		}
	}
}

// Book is the records of the agents and sessions asked about, each read
// once, from the first question about it.
type Book struct {
	byName map[string]map[string][]Print // name, then hash
}

// Find is what pipefall noted of text, printed for event into the agent or
// session one of names names, and whether it noted it. One that was restored more
// than once was given much of the same text each time, and what was one part then is
// another now. So the note given is the one made nearest to when the text went in: a
// part notes what it printed seconds before Claude Code records it. With no time, it
// is the newest.
func (b *Book) Find(names []string, event, text string, when time.Time) (Print, bool) {
	if b.byName == nil {
		b.byName = map[string]map[string][]Print{}
	}
	hash := ""
	found, ok := Print{}, false
	for _, name := range names {
		if !valid(name) {
			continue
		}
		prints, read := b.byName[name]
		if !read {
			prints = load(name)
			b.byName[name] = prints
		}
		if len(prints) == 0 {
			continue
		}
		if hash == "" {
			hash = Hash(text)
		}
		for _, p := range prints[hash] {
			if p.Event == event && (!ok || nearer(p.At, found.At, when)) {
				found, ok = p, true
			}
		}
	}
	return found, ok
}

// nearer reports whether a is nearer than b to when, or, with no when, later.
func nearer(a, b, when time.Time) bool {
	if when.IsZero() {
		return a.After(b)
	}
	return a.Sub(when).Abs() < b.Sub(when).Abs()
}

// load reads name's record, by hash, passing over any line it can't read.
func load(name string) map[string][]Print {
	prints := map[string][]Print{}
	f, err := os.Open(filepath.Join(Folder(), name+".jsonl"))
	if err != nil {
		return prints
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 64<<10), 1<<20)
	for scan.Scan() {
		var p Print
		if json.Unmarshal(scan.Bytes(), &p) == nil && p.Hash != "" {
			prints[p.Hash] = append(prints[p.Hash], p)
		}
	}
	return prints
}
