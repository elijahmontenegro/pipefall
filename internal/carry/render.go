package carry

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/cli"
	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/own"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/proc"
	"github.com/elijahmontenegro/pipefall/internal/sent"
	"github.com/elijahmontenegro/pipefall/internal/transcript"
)

// Transcript renders a lineage as `pipefall transcript` does, in this process,
// and gives the files it wrote. A test puts a stand-in in its place.
var Transcript = transcript.Render

// prepare is the run that renders an event: the PreCompact hook's, with that
// hook's event on stdin, or one that a part started, with the event it recorded
// (--event). It never prints: what a PreCompact hook prints becomes instructions
// for the compaction's summary.
func (r *run) prepare(args []string, stdin io.Reader) {
	a, err := cli.Parse(args, "event")
	recorded := a.Options["event"]
	switch {
	case err != nil || len(a.Positional) > 0:
		r.fail(fmt.Errorf("prepare %q: takes nothing but --event FILE", args))
		return
	case recorded != "":
		if err := readJSON(recorded, &r.ev); err != nil {
			r.fail(err)
			return
		}
		r.Conversation, r.hook, r.place = r.ev.Conversation, r.ev.Hook, filepath.Dir(recorded)
	default:
		if !r.read(stdin) {
			return
		}
		if r.ev, err = r.create(parts.Count); err != nil {
			r.fail(err)
			return
		}
	}
	r.ev.Owner = proc.Self().String()
	if r.ev.Lineage == nil {
		l := r.ev.lineage()
		r.ev.Lineage = &l
	}
	if r.ev.Lineage.Any() {
		r.ev.Transcript = filepath.Join(r.place, Stem(*r.ev.Lineage, r.ev.Parts)+".md")
	}
	if !r.take(recorded == "") {
		return
	}
	done, err := r.render()
	if err != nil {
		r.fail(err)
	} else if err := r.finish(r.ev, done); err != nil {
		r.note(err)
	}
	Prune(own.State(), time.Now())
}

// take puts the event down as this run's to render, and reports whether it
// stands. A notice that comes when a part of its own compaction was faster finds
// the event that part recorded, the part still running, and leaves it: every part
// must be of one event. A run that a part started finds another event there only
// when the conversation has begun one since.
func (r *run) take(notice bool) bool {
	for wait := new(poll); time.Since(r.started) < 10*time.Second; wait.sleep() {
		release, err := hold(r.lock())
		if release != nil {
			defer release()
		}
		if release != nil || err != nil {
			break
		}
	}
	var there Event
	if readJSON(r.recorded(), &there) == nil && there.ID != "" && there.ID != r.ev.ID {
		if maker, ok := proc.Parse(there.Maker); !notice || ok && maker.Alive() {
			return false
		}
	}
	if err := r.put(r.ev); err != nil {
		r.note(err) // the parts will find none, and record their own
	}
	return true
}

// lineage is the work the event's conversation goes on from: where it carries a
// charge, what the charge's other agents have finished, in the order they ended;
// then its own, as far as its log had been written, once it holds a reply. So an
// agent that starts goes on from its charge, one that has compacted from its charge
// and itself, and any other agent or session from itself. It is found once for an
// event: an agent of the charge can end meanwhile, and all the parts must cut one
// transcript.
func (ev Event) lineage() (l charge.Lineage) {
	if ev.Charge != "" {
		l = lineageOf(ev.Folder, ev.Charge, ev.Name, time.Time{})
	}
	if replied, _ := claude.HasReplied(ev.Log); replied {
		l = l.With(logs.Upto{Path: ev.Log, Size: ev.Size}, ev.Created)
	}
	return l
}

// render renders the event's transcript, unless there is nothing to go on from,
// and holds it to what the parts do with it: cut for the join Claude Code was last
// seen to use, they make it again exactly, and there are entries for them all.
func (r *run) render() (Rendered, error) {
	began := time.Now()
	done := Rendered{Joiner: sent.Joiner()}
	if r.ev.Transcript == "" {
		return done, nil
	}
	path, err := Render(*r.ev.Lineage, r.ev.Parts, r.place)
	if err != nil {
		return done, err
	}
	content, err := ReadPlaced(path)
	if err != nil {
		return done, err
	}
	pieces := parts.CutWith(content, done.Joiner)
	if same := parts.JoinWith(pieces, done.Joiner) == content; !same || len(pieces) > r.ev.Parts {
		return done, fmt.Errorf("%s can't go in exactly: its %d parts, for %d entries, make it again: %v", path, len(pieces), r.ev.Parts, same)
	}
	done.Transcript, done.Parts, done.Seconds = path, len(pieces), time.Since(began).Seconds()
	return done, nil
}

// Stem names one transcript: by the newest log it renders, or by an agent at work where
// there is none; by every log of the lineage as far as it is taken, those of the agents
// at work as far as they had been written, whether the last is its reader's own, the
// join its parts are cut for, and this build of pipefall, so that it is made again when
// any of them has changed; and by the parts it is kept within. So what `pipefall next`
// rendered is what an agent started then is given, and never what the agent before it
// was given back.
func Stem(lineage charge.Lineage, count int) string {
	h := sha256.New()
	newest := ""
	for _, a := range lineage.Running {
		fmt.Fprintf(h, "at work: %s\n%d\n", a.Path, a.Size)
		newest = claude.Stem(a.Path)
	}
	for _, a := range lineage.Ended {
		fmt.Fprintf(h, "%s\n%d\n", a.Path, a.Size)
		newest = claude.Stem(a.Path)
	}
	fmt.Fprintf(h, "%v %q\n", lineage.Own, sent.Joiner())
	h.Write(build())
	return fmt.Sprintf("%s-%s-parts%d", newest, hex.EncodeToString(h.Sum(nil)[:8]), count)
}

// build tells this build of pipefall from another, by what its program's file
// holds: the hooks run one copy of it, and a person another.
var build = sync.OnceValue(func() []byte {
	path, _ := os.Executable()
	content, _ := os.ReadFile(path)
	sum := sha256.Sum256(content)
	return sum[:]
})

// beforeLock runs between a run's look for a transcript and its try for the
// lock: a test puts another run's finishing there.
var beforeLock = func() {}

// Render is the file that holds the lineage's transcript, within count parts, in
// the project's place; its whole record is beside it. It is made once however many
// ask: two agents that start together go on from the same work, and `pipefall
// next` may have rendered it already.
func Render(lineage charge.Lineage, count int, place string) (string, error) {
	path := filepath.Join(place, Stem(lineage, count)+".md")
	for !claude.Exists(path) {
		beforeLock()
		release, err := hold(path + ".lock")
		if err != nil {
			return "", err
		}
		if release == nil {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		if err := write(lineage, count, path, release); err != nil {
			return "", err
		}
	}
	return path, nil
}

// write makes the transcript at path, whole, under the lock that release lets go,
// however it ends.
func write(lineage charge.Lineage, count int, path string, release func()) error {
	defer release()
	// The run that held the lock before may have finished since this one looked:
	// it puts the transcript in place before it lets the lock go.
	if claude.Exists(path) {
		return nil
	}
	staging := fmt.Sprintf("%s.%d.making", path, os.Getpid())
	if _, err := Transcript(lineage, "--parts", strconv.Itoa(count), "-o", staging); err != nil {
		return err
	}
	// Linked there, as a rename takes Windows a tenth of a second (put); renamed
	// where the file system has no hard links.
	if os.Link(staging, path) == nil {
		parts.Unmark(staging)
		return nil
	}
	return os.Rename(staging, path)
}

// ReadPlaced reads a transcript exactly as written, as its parts must make it
// again byte for byte. An event's parts all read it the moment it appears, when
// Windows can refuse to open it ("being used by another process"), while its
// rename finishes or a scanner looks at it: so it tries again for a while, and
// only a file that isn't there fails at once.
func ReadPlaced(path string) (string, error) {
	deadline := time.Now().Add(10 * time.Second)
	for {
		data, err := os.ReadFile(path)
		var opening *fs.PathError
		if err == nil || !errors.As(err, &opening) || errors.Is(err, fs.ErrNotExist) || time.Now().After(deadline) {
			if err == nil && !utf8.Valid(data) {
				return "", fmt.Errorf("%s is not UTF-8", path)
			}
			return string(data), err
		}
		time.Sleep(20 * time.Millisecond)
	}
}
