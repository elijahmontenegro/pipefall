package restore

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/carry"
	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/cli"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/proc"
)

// prepare is the PreCompact hook: it records the event and renders the log as
// it stands, then prunes. It never prints: what PreCompact prints becomes
// instructions for the compaction's summary.
//
// A part that finds no event to wait for runs it too, on its own, with the
// event in its arguments: --session, --log, --size, --trigger and --id.
func (r *run) prepare(args []string, stdin io.Reader) {
	a, err := cli.Parse(args, "session", "log", "size", "trigger", "id")
	if err == nil && len(a.Positional) > 0 {
		err = fmt.Errorf("unexpected %q", a.Positional)
	}
	if err != nil {
		r.fail(fmt.Errorf("restore prepare %q: %v", args, err))
		return
	}
	var in input
	if a.Options["log"] != "" {
		r.detached = true
		in = input{Event: "PreCompact", Session: a.Options["session"], Transcript: a.Options["log"], Trigger: a.Options["trigger"]}
	} else if in, err = readInput(stdin); err != nil {
		r.fail(err)
		return
	}
	if !r.begin(in, "PreCompact") {
		return
	}
	var size int64
	if value := a.Options["size"]; value != "" {
		if size, err = strconv.ParseInt(value, 10, 64); err != nil || size < 0 {
			r.fail(fmt.Errorf("--size %q is not a size", value))
			return
		}
	} else {
		info, err := os.Stat(r.sessionLog)
		if err != nil {
			r.fail(err)
			return
		}
		size = info.Size()
	}
	id := a.Options["id"]
	if id == "" {
		id = newID()
	} else if !safeName(id) {
		r.fail(fmt.Errorf("--id %q cannot name a file", id))
		return
	}
	ev := Event{ID: id, Session: r.session, Trigger: in.Trigger, Log: r.sessionLog, Size: size,
		Owner: proc.Self().String(), Created: time.Now().UTC()}
	if err := writeJSON(r.place.event(), ev); err != nil {
		r.fail(err)
		return
	}
	if err := r.render(ev); err != nil {
		writeFile(r.place.of(id, "failed.txt"), []byte(err.Error()+"\n"))
		r.fail(err)
	}
	Prune(carry.DataRoot(""), time.Now())
}

// render renders the log as it stood when the event began, up to its size,
// into the session's folder as a person renders a session, and records the
// rendering. An earlier restore in the log is one line in the rendering, as
// the renderer never renders a restore.
func (r *run) render(ev Event) error {
	began := time.Now()
	stats, err := Measure(ev.Log, ev.Size)
	if err != nil {
		return err
	}
	out := r.place.output()
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	// A session goes on from its own log alone.
	lineage := charge.Lineage{Ended: []charge.Agent{{Upto: logs.Upto{Path: ev.Log, Size: ev.Size}}}}
	written, err := carry.Transcript(lineage, "--parts", strconv.Itoa(Count), "-o", out+string(filepath.Separator))
	if err != nil {
		return err
	}
	if written.Document == "" {
		return fmt.Errorf("the transcript wrote no document into %s", out)
	}
	if written.Whole == "" {
		written.Whole = written.Document
	}
	clearStale(out, began, written.Document, written.Whole)
	return writeJSON(r.place.of(ev.ID, "rendered.json"), Rendered{Document: written.Document, Whole: written.Whole,
		Restores: stats.Restores, Seconds: time.Since(began).Seconds()})
}

// clearStale takes away the documents an earlier render left in folder, as a
// session's title, and so its documents' names, can change.
func clearStale(folder string, since time.Time, keep ...string) {
	entries, _ := os.ReadDir(folder)
	for _, entry := range entries {
		path := filepath.Join(folder, entry.Name())
		info, err := entry.Info()
		if err != nil || info.IsDir() || !strings.HasSuffix(entry.Name(), ".md") || !info.ModTime().Before(since.Add(-2*time.Second)) {
			continue
		}
		kept := false
		for _, k := range keep {
			kept = kept || k == path
		}
		if !kept {
			os.Remove(path)
		}
	}
}

// Prune takes away, in every project's restore folder under root, what is
// older than Keep, and a copy of a log that a render of an earlier version,
// which rendered a copy, left when it died.
func Prune(root string, now time.Time) {
	projects, _ := os.ReadDir(root)
	for _, project := range projects {
		folder := filepath.Join(root, project.Name(), "restore")
		entries, err := os.ReadDir(folder)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			path := filepath.Join(folder, entry.Name())
			info, err := entry.Info()
			if err != nil {
				continue
			}
			switch {
			case entry.IsDir() && strings.Contains(entry.Name(), ".work-"):
				if now.Sub(info.ModTime()) > workKeep {
					os.RemoveAll(path)
				}
			case entry.IsDir():
				inner, _ := os.ReadDir(path)
				for _, file := range inner {
					if fi, err := file.Info(); err == nil && !fi.IsDir() && now.Sub(fi.ModTime()) > Keep {
						os.Remove(filepath.Join(path, file.Name()))
					}
				}
				os.Remove(path) // only when it is empty
			case now.Sub(info.ModTime()) > Keep:
				os.Remove(path)
			}
		}
	}
}
