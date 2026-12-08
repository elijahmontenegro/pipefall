package logs

import (
	"strings"

	"github.com/elijahmontenegro/pipefall/internal/ordered"
	"github.com/elijahmontenegro/pipefall/internal/parts"
)

// Restore is what a restore says of itself: pipefall's insertion, after a
// session compacts, of the session's own record up to the compaction. It is
// known by its parts' labels, never by what they hold, so a handover or a
// paste that quotes one is not taken for one.
type Restore struct {
	// Hook is the hook event that inserted it.
	Hook string
	// Parts went in, of the Total the record was cut into: fewer when the
	// oldest did not fit.
	Parts, Total int
	// Lines are the lines of record the parts hold, their labels aside.
	Lines int
	// Late and Failed mark the one line said instead of the record: it was
	// not ready in time, or could not be made.
	Late, Failed bool
}

// RestoreOf reads the restore a record holds: a hook's added context with
// texts under a restore's labels. ok is false for any other record. The
// record may be normalised: when another hook's transcript went in beside a
// restore, the record is a user message for it, its attachment kept.
func RestoreOf(d ordered.Value) (Restore, bool) {
	a := d.Get("attachment")
	if d.Kind != ordered.Object || a.Kind != ordered.Object || a.Get("type").Str() != "hook_additional_context" {
		return Restore{}, false
	}
	var r Restore
	found := false
	for _, item := range contextTexts(a.Get("content")) {
		said, ok := parts.ReadRestore(item)
		if !ok {
			continue
		}
		found = true
		switch {
		case said.Late:
			r.Late = true
		case said.Failed:
			r.Failed = true
		default:
			r.Parts++
			r.Total = max(r.Total, said.Total)
			if _, body, ok := strings.Cut(item, "\n"); ok && body != "" {
				r.Lines += strings.Count(body, "\n")
				if !strings.HasSuffix(body, "\n") {
					r.Lines++
				}
			}
		}
	}
	if !found {
		return Restore{}, false
	}
	r.Hook = a.Get("hookEvent").Str()
	if r.Hook == "" {
		r.Hook = "SessionStart"
	}
	return r, true
}

// insertedTexts are the texts of a hook's added context, a list of them or
// one, without a restore's: those are never a transcript to stand in for.
func insertedTexts(content ordered.Value) []string {
	var out []string
	for _, item := range contextTexts(content) {
		if _, restore := parts.ReadRestore(item); !restore {
			out = append(out, item)
		}
	}
	return out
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
