package logs

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/parts"
)

// hookOut is one hook's run as Claude Code records it: its command, with the
// command's arguments, and the added context it printed.
type hookOut struct{ command, context string }

// The commands pipefall's hooks run, in the forms Claude Code records.
const (
	settingsHandover = "C:/work/home/.claude/pipefall/bin/0.4.0/pipefall.exe handover --part %d --parts 40"
	pluginHandover   = "${CLAUDE_PLUGIN_ROOT}/dist/pipefall handover --part %d --parts 40"
	pythonHandover   = `python "${CLAUDE_PLUGIN_ROOT}/hooks/handover.py" --part %d --parts 40`
	restoreCommand   = "/home/someone/.claude/pipefall/bin/0.4.0/pipefall restore --part %d --parts 40"
	otherHook        = "C:/work/hooks/remind.cmd"
)

// pieceOf is the hookOuts of texts from a command with a %d for the part.
func pieceOf(command string, texts ...string) []hookOut {
	var outs []hookOut
	for i, text := range texts {
		outs = append(outs, hookOut{fmt.Sprintf(command, i+1), text})
	}
	return outs
}

// added is a hooks' added context as Claude Code records it: a hook_success
// record for each hook that printed, in the order they finished, then the
// attachment with their texts in that order.
func added(event string, outs ...hookOut) []string {
	var lines, items []string
	for _, out := range outs {
		stdout, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": event, "additionalContext": out.context}})
		record, _ := json.Marshal(map[string]any{"type": "attachment", "attachment": map[string]any{
			"type": "hook_success", "hookName": event + ":builder", "toolUseID": "t1", "hookEvent": event,
			"content": "", "stdout": string(stdout), "stderr": "", "exitCode": 0, "command": out.command, "durationMs": 120}})
		lines = append(lines, string(record))
		items = append(items, out.context)
	}
	record, _ := json.Marshal(map[string]any{"type": "attachment", "uuid": "h1", "parentUuid": nil, "attachment": map[string]any{
		"type": "hook_additional_context", "content": items, "hookName": event, "toolUseID": event, "hookEvent": event}})
	return append(lines, string(record))
}

// readAll gives the insertions a Hooks finds in records.
func readAll(t *testing.T, records []string) []Insertion {
	t.Helper()
	var h Hooks
	var found []Insertion
	for _, r := range records {
		if in, ok := h.Read(decode(t, r)); ok {
			found = append(found, in)
		}
	}
	return found
}

// handedDoc is a transcript as a handover holds it, cut in three, ending on
// the last thing that happened.
var handedDoc = []string{
	"# Context for continuing this work\n\nmade up\n\n# Session: count fruit\n- session: `sess-1`",
	"\n\U0000276F count the apples\n\U000025CF Seven apples.\n",
	"\U0000276F and the pears?\n\U000025CF Three pears.\n",
}

// TestAnInsertionEndingWithTheResumeLineIsKnownAsBefore: transcripts once
// ended with a resume line, and the handovers and restores that went in
// unlabelled before it was dropped still hold it. They are known by their
// hooks as any is, and make the transcript, the line and all.
func TestAnInsertionEndingWithTheResumeLineIsKnownAsBefore(t *testing.T) {
	older := []string{handedDoc[0], handedDoc[1], "[Claude Resuming...]\n"}
	joined := parts.Join(older)
	for _, c := range []struct {
		event, command, kind string
	}{
		{"SubagentStart", settingsHandover, HandoverKind},
		{"SessionStart", restoreCommand, RestoreKind},
	} {
		found := readAll(t, added(c.event, pieceOf(c.command, older...)...))
		if len(found) != 1 || found[0].Kind != c.kind || fmt.Sprint(found[0].Parts) != "[1 2 3]" ||
			found[0].Text() != joined || found[0].Lines() != strings.Count(joined, "\n") {
			t.Errorf("%s: %+v", c.kind, found)
		}
	}
}

func TestPipefallsInsertionIsKnownByTheHookThatMadeIt(t *testing.T) {
	joined := parts.Join(handedDoc)
	for _, c := range []struct {
		name   string
		event  string
		outs   []hookOut
		kind   string
		items  int
		parts  string
		others int
	}{
		{"a handover by the settings' entries", "SubagentStart", pieceOf(settingsHandover, handedDoc...), HandoverKind, 3, "[1 2 3]", 0},
		{"a handover by the plugin's launcher", "SubagentStart", pieceOf(pluginHandover, handedDoc...), HandoverKind, 3, "[1 2 3]", 0},
		{"a handover by an earlier pipefall in Python", "SubagentStart", pieceOf(pythonHandover, handedDoc...), HandoverKind, 3, "[1 2 3]", 0},
		{"a restore", "SessionStart", pieceOf(restoreCommand, handedDoc...), RestoreKind, 3, "[1 2 3]", 0},
		{"out of order", "SubagentStart", []hookOut{{fmt.Sprintf(settingsHandover, 2), handedDoc[1]}, {fmt.Sprintf(settingsHandover, 1), handedDoc[0]}}, HandoverKind, 2, "[2 1]", 0},
		{"another hook's text among them", "SubagentStart", append([]hookOut{{otherHook, "Remember the tests."}}, pieceOf(settingsHandover, handedDoc...)...), HandoverKind, 3, "[1 2 3]", 1},
	} {
		found := readAll(t, added(c.event, c.outs...))
		if len(found) != 1 {
			t.Errorf("%s: %d insertions", c.name, len(found))
			continue
		}
		in := found[0]
		if in.Kind != c.kind || len(in.Items) != c.items || fmt.Sprint(in.Parts) != c.parts || in.Others != c.others || in.Hook != c.event {
			t.Errorf("%s: %+v", c.name, in)
		}
		if c.parts == "[1 2 3]" && in.Text() != joined {
			t.Errorf("%s: the text is not the transcript joined", c.name)
		}
	}
	// The same texts from hooks that aren't pipefall's are no insertion: a
	// transcript says nothing about itself.
	if found := readAll(t, added("SubagentStart", pieceOf(otherHook+" %d", handedDoc...)...)); len(found) != 0 {
		t.Errorf("another hook's transcript was taken for pipefall's: %+v", found)
	}
	// With no record of the hooks that printed, it is known by how it opens:
	// the transcript's preamble, the items after continuing it.
	records := added("SubagentStart", pieceOf(settingsHandover, handedDoc...)...)
	if found := readAll(t, records[len(records)-1:]); len(found) != 1 || fmt.Sprint(found[0].Parts) != "[1 2 3]" || found[0].Text() != joined {
		t.Errorf("an added context with no hook records, opening as a transcript: %+v", found)
	}
	// A hook of another event is not one of this event's.
	other := added("SessionStart", pieceOf(restoreCommand, handedDoc...)...)
	mixed := append(other[:len(other)-1:len(other)-1], added("SubagentStart", hookOut{otherHook, handedDoc[0]})...)
	if found := readAll(t, mixed); len(found) != 0 {
		t.Errorf("a SessionStart hook's record matched a SubagentStart text: %+v", found)
	}
}

// TestALineSaidInsteadIsKnown: the one line said in place of a transcript, for an
// agent's start or a session's restore, by this version and those before it, where
// Claude Code recorded the hook's command and where it did not. Another hook that
// says the same is another hook.
func TestALineSaidInsteadIsKnown(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	for _, c := range []struct {
		event, command, kind, line string
		late                       bool
	}{
		{"SubagentStart", settingsHandover, HandoverKind, parts.Late + " It is still being written, to X.", true},
		{"SubagentStart", settingsHandover, HandoverKind, parts.Failed + " The reason is in X.", false},
		{"SessionStart", restoreCommand, RestoreKind, parts.Late + " It is still being written, to X.", true},
		{"SessionStart", restoreCommand, RestoreKind, parts.Failed + " The reason is in X.", false},
		{"SessionStart", restoreCommand, RestoreKind, parts.RestorePrefix + ": not ready in time.] It is still being rendered into X.", true},
		{"SessionStart", restoreCommand, RestoreKind, parts.RestorePrefix + ": it could not be made.] The reason is in X.", false},
		{"SubagentStart", settingsHandover, HandoverKind, "[pipefall: your charge's handover could not be made; the reason is in pipefall's " +
			"errors.log. Tell the session that started you.]", false},
	} {
		records := added(c.event, hookOut{fmt.Sprintf(c.command, 1), c.line})
		for how, records := range map[string][]string{"by its command": records, "by its words": labelled(t, records, "a1", "s1")} {
			found := readAll(t, records)
			if len(found) != 1 || found[0].Kind != c.kind || found[0].Late != c.late || found[0].Failed == c.late || len(found[0].Items) != 0 {
				t.Errorf("%s: %q: %+v", how, c.line, found)
			}
		}
		if found := readAll(t, added(c.event, hookOut{otherHook, c.line})); len(found) != 0 {
			t.Errorf("another hook saying %q was taken for pipefall: %+v", c.line, found)
		}
	}
}

// TestAnEarlierPipefallsLabelledPartsMakeTheTranscript: pipefall 0.3 and
// before labelled each part on its first line, cut between lines, and joined
// nothing between them; its parts still make the transcript.
func TestAnEarlierPipefallsLabelledPartsMakeTheTranscript(t *testing.T) {
	doc := "# Context for continuing this work\n\n- session: `sess-1`\n\U0000276F hi\n[Claude Resuming...]\n"
	cut := strings.Index(doc, "\U0000276F")
	label := "[The transcript of the agent of your charge before you, part %d of 2]"
	outs := []hookOut{
		{fmt.Sprintf(pluginHandover, 1), fmt.Sprintf(label, 1) + " [Parts 2 to 5, the oldest, did not fit.]\n" + doc[:cut]},
		{fmt.Sprintf(pluginHandover, 2), fmt.Sprintf(label, 2) + "\n" + doc[cut:]},
	}
	found := readAll(t, added("SubagentStart", outs...))
	if len(found) != 1 || found[0].Text() != doc {
		t.Errorf("%+v", found)
	}
	restored := readAll(t, added("SessionStart",
		hookOut{fmt.Sprintf(restoreCommand, 1), parts.RestorePrefix + ": part 1 of 2]\n" + doc[:cut]},
		hookOut{fmt.Sprintf(restoreCommand, 2), parts.RestorePrefix + ": part 2 of 2]\n" + doc[cut:]}))
	if len(restored) != 1 || restored[0].Text() != doc || restored[0].Lines() != strings.Count(doc, "\n") {
		t.Errorf("restore: %+v", restored)
	}
}

func TestTheHookAndThePartFromTheCommand(t *testing.T) {
	for command, want := range map[string]string{
		"C:/Program Files/pipefall/pipefall.exe handover --part 3 --parts 40":            "handover 3",
		`"C:\work\.claude\pipefall\bin\0.4.0\pipefall.exe" restore --part=12 --parts 40`: "restore 12",
		"/opt/pipefall/pipefall-linux-amd64 restore --part 1 --parts 40":                 "restore 1",
		"${CLAUDE_PLUGIN_ROOT}/dist/pipefall upkeep":                                     " 0",
		`python "${CLAUDE_PLUGIN_ROOT}/hooks/handover.py" --part 2 --parts 40`:           "handover 2",
		"python C:/elsewhere/handover.py --part 2":                                       " 2",
		"C:/work/notpipefall.exe handover --part 1":                                      " 1",
		"pipefall prepare --session s":                                                   " 0",
		otherHook:                                                                        " 0",
	} {
		if got := HookKind(command) + " " + fmt.Sprint(HookPart(command)); got != want {
			t.Errorf("%s: %q, want %q", command, got, want)
		}
	}
}

// TestEachGivesAHandoverAsAMessageAndARestoreAsItself: a handover becomes a
// user message marked with its hook, holding the transcript, so that it
// meets every rule a pasted one meets; a restore stays an attachment that
// RestoreOf reads; a person's paste of a transcript stays a person's message.
func TestEachGivesAHandoverAsAMessageAndARestoreAsItself(t *testing.T) {
	paste := `{"type":"user","uuid":"u1","message":{"role":"user","content":` + quote(parts.Join(handedDoc)) + `}}`
	records := append(added("SubagentStart", pieceOf(settingsHandover, handedDoc...)...), paste)
	records = append(records, added("SessionStart", pieceOf(restoreCommand, handedDoc...)...)...)
	log := filepath.Join(t.TempDir(), "s.jsonl")
	os.WriteFile(log, []byte(strings.Join(records, "\n")+"\n"), 0o644)
	var got []string
	Each(log, func(r Record) error {
		d := r.Value
		switch {
		case d.Get("hookContext").Str() != "":
			text := d.Get("message").Get("content").Arr[0].Get("text").Str()
			got = append(got, fmt.Sprintf("handover by %s, the transcript %v", d.Get("hookContext").Str(), text == parts.Join(handedDoc)))
		case d.Get("type").Str() == "user":
			got = append(got, "a person's message")
		default:
			if r, ok := RestoreOf(d); ok {
				got = append(got, fmt.Sprintf("restore %+v", r))
			}
		}
		return nil
	})
	want := []string{
		"handover by SubagentStart, the transcript true",
		"a person's message",
		fmt.Sprintf("restore %+v", Restore{Hook: "SessionStart", Parts: 3, Lines: strings.Count(parts.Join(handedDoc), "\n")}),
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
	// A record read alone, as Normalize reads it, is never taken for one.
	attachment := decode(t, records[len(records)-1])
	if _, ok := RestoreOf(Normalize(attachment)); ok || Normalize(attachment).Has("hookContext") {
		t.Error("a record alone was read as pipefall's")
	}
}

// TestTwoRestoresInOneLogAreEachKnown: a session restored, compacted again
// and restored again holds two restores, each known by its own hooks.
func TestTwoRestoresInOneLogAreEachKnown(t *testing.T) {
	records := added("SessionStart", pieceOf(restoreCommand, handedDoc...)...)
	records = append(records, `{"type":"assistant","message":{"role":"assistant","content":"ok"}}`)
	records = append(records, added("SessionStart", pieceOf(restoreCommand, handedDoc[0], handedDoc[1])...)...)
	found := readAll(t, records)
	if len(found) != 2 || len(found[0].Items) != 3 || len(found[1].Items) != 2 {
		t.Errorf("%+v", found)
	}
}

// TestOnlyAHandoverIsTakenForOne: a restore, a person's paste and another
// hook's transcript are no handover; one whose hooks the log doesn't record, or
// records under a label, is one all the same.
func TestOnlyAHandoverIsTakenForOne(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	paste := `{"type":"user","message":{"role":"user","content":` + quote(parts.Join(handedDoc)) + `}}`
	for name, records := range map[string][]string{
		"a restore":                 added("SessionStart", pieceOf(restoreCommand, handedDoc...)...),
		"a person's paste":          {paste},
		"another hook's transcript": added("SubagentStart", hookOut{otherHook, parts.Join(handedDoc)}),
	} {
		for _, in := range readAll(t, records) {
			if in.Kind == HandoverKind {
				t.Errorf("%s was taken for a handover", name)
			}
		}
	}
	for name, records := range map[string][]string{
		"a handover":                          added("SubagentStart", pieceOf(settingsHandover, handedDoc...)...),
		"a handover with no hook run":         added("SubagentStart", pieceOf(settingsHandover, handedDoc...)...)[3:],
		"a handover whose hooks are labelled": labelled(t, added("SubagentStart", pieceOf(settingsHandover, handedDoc...)...), "agent-x", "s-x"),
	} {
		found := readAll(t, records)
		if len(found) != 1 || found[0].Kind != HandoverKind || found[0].Text() != parts.Join(handedDoc) {
			t.Errorf("%s: %+v", name, found)
		}
	}
}

// olderLabelled is a handover's parts as hooks labelled them before pipefall
// dropped labels, made-up wording of the same shape: each part opens with
// "[The transcript of ... before you, part K of N]".
func olderLabelled(pieces ...string) []string {
	var items []string
	for k, piece := range pieces {
		items = append(items, fmt.Sprintf("[The transcript of the planner before you, part %d of %d]\n%s", k+1, len(pieces), piece))
	}
	return items
}

// TestAnOlderLabelledHandoverIsStillKnown: a handover made before labels
// were dropped is known by its parts' labels, whatever hook printed them, and
// whether or not the log records the hooks; its parts make the transcript,
// labels out, as they were cut.
func TestAnOlderLabelledHandoverIsStillKnown(t *testing.T) {
	doc := "# Context for continuing this work\n\n- session: `sess-1`\n\U0000276F hi\n[Claude Resuming...]\n"
	cut := strings.Index(doc, "\U0000276F")
	for name, items := range map[string][]string{
		"pieces that end their lines": olderLabelled(doc[:cut], doc[cut:]),
		"pieces joined by a line end": olderLabelled(doc[:cut-1], doc[cut:]),
	} {
		var outs []hookOut
		for k, item := range items {
			outs = append(outs, hookOut{fmt.Sprintf(`python "C:/work/hooks/carry.py" --part %d --parts 40`, k+1), item})
		}
		records := added("SubagentStart", outs...)
		for _, which := range [][]string{records, records[len(records)-1:]} {
			found := readAll(t, which)
			if len(found) != 1 || found[0].Kind != HandoverKind || fmt.Sprint(found[0].Parts) != "[1 2]" || found[0].Text() != doc {
				t.Errorf("%s, %d records: %+v", name, len(which), found)
			}
		}
	}
	nonsense := []string{"[The transcript of the planner before you, part 3 of 2]\n" + doc}
	if found := readAll(t, added("SubagentStart", hookOut{otherHook, nonsense[0]})); len(found) != 0 {
		t.Errorf("a label whose numbers make no sense was taken for one: %+v", found)
	}
}
