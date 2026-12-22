package logs

import (
	"github.com/elijahmontenegro/pipefall/internal/ordered"
)

// Restore is what a restore was: pipefall's insertion, after a session or an
// agent compacted, of its own record up to the compaction, with its charge's
// before it where it carries one; or a handover that can't name what it holds
// (Each). It is known by the hook that put it in (Hooks), never by what it
// holds, so a handover or a paste that holds one is not taken for one.
type Restore struct {
	// Hook is the hook event that inserted it: SessionStart for a restore,
	// SubagentStart for a handover.
	Hook string
	// Parts is how many parts went in, and Lines the lines of record they
	// hold.
	Parts, Lines int
	// Late and Failed mark the one line said instead of the record: it was
	// not ready in time, or could not be made.
	Late, Failed bool
}

// restoredKey is where Each's normalising puts what a record's restore was.
const restoredKey = "pipefallRestore"

// restoreValue is a restore as a normalised record carries it.
func restoreValue(r Restore) ordered.Value {
	v := ordered.Value{Kind: ordered.Object}
	v.Set("hook", ordered.Str(r.Hook))
	v.Set("parts", ordered.Int(int64(r.Parts)))
	v.Set("lines", ordered.Int(int64(r.Lines)))
	v.Set("late", ordered.Value{Kind: ordered.Bool, Bool: r.Late})
	v.Set("failed", ordered.Value{Kind: ordered.Bool, Bool: r.Failed})
	return v
}

// RestoreOf reads the restore a record holds, as Each gives the record. ok is
// false for any other record.
func RestoreOf(d ordered.Value) (Restore, bool) {
	if d.Kind != ordered.Object {
		return Restore{}, false
	}
	v := d.Get(restoredKey)
	if v.Kind != ordered.Object {
		return Restore{}, false
	}
	parts, _ := v.Get("parts").Int()
	lines, _ := v.Get("lines").Int()
	return Restore{
		Hook:   v.Get("hook").Str(),
		Parts:  int(parts),
		Lines:  int(lines),
		Late:   v.Get("late").Bool,
		Failed: v.Get("failed").Bool,
	}, true
}

// AsRestore is a restore's insertion as a Restore.
func (in Insertion) AsRestore() Restore {
	return Restore{Hook: in.Hook, Parts: len(in.Items), Lines: in.Lines(), Late: in.Late, Failed: in.Failed}
}

// contextTexts are the strings of an added context: a list's, or the
// value itself.
func contextTexts(content ordered.Value) []string {
	items := []ordered.Value{content}
	if content.Kind == ordered.Array {
		items = content.Arr
	}
	var out []string
	for _, x := range items {
		if x.Kind == ordered.String {
			out = append(out, x.Text)
		}
	}
	return out
}
