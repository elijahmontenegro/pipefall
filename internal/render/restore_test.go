package render

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/parts"
)

// hooked is what Claude Code records when SessionStart hooks print added
// contexts: a hook_success record for each, with its command and what it
// printed, then the hooks' added context.
func hooked(uuid, parent string, commands, texts []string) []row {
	var rows []row
	var items []any
	for i, s := range texts {
		stdout, _ := json.Marshal(row{"hookSpecificOutput": row{"hookEventName": "SessionStart", "additionalContext": s}})
		rows = append(rows, row{"type": "attachment", "attachment": row{"type": "hook_success", "hookName": "SessionStart:compact",
			"hookEvent": "SessionStart", "toolUseID": "t1", "content": "", "stdout": string(stdout), "stderr": "", "exitCode": 0,
			"command": commands[i], "durationMs": 100}})
		items = append(items, s)
	}
	r := rec("user", uuid, parent, nil)
	delete(r, "message")
	r["type"] = "attachment"
	r["attachment"] = row{"type": "hook_additional_context", "hookEvent": "SessionStart", "hookName": "SessionStart", "content": items}
	return append(rows, r)
}

// restoreInsert is a restore's parts as Claude Code records them.
func restoreInsert(uuid, parent string, texts ...string) []row {
	var commands []string
	for k := range texts {
		commands = append(commands, fmt.Sprintf("C:/work/home/.claude/pipefall/bin/9.9.9/pipefall.exe restore --part %d --parts 40", k+1))
	}
	return hooked(uuid, parent, commands, texts)
}

const summaryOpening = "This session is being continued from a previous conversation that ran out of context." + nl + nl + "Summary: "

// restoredSession is a session that compacted and had its record restored
// in the parts given, then carried on: by a prompt, or by the model alone.
func restoredSession(prompted bool, restored ...string) []row {
	rows := []row{
		rec("user", "u1", "", "Count the apples."),
		rec("assistant", "a1", "u1", words("Seven apples.")),
		with(rec("user", "s1", "a1", summaryOpening+"apples were counted."), "isCompactSummary", true),
	}
	parent := "s1"
	if restored != nil {
		rows = append(rows, restoreInsert("h1", "s1", restored...)...)
		parent = "h1"
	}
	if prompted {
		rows = append(rows, rec("user", "u2", parent, "And the pears?"))
		parent = "u2"
	}
	return append(rows, rec("assistant", "a2", parent, words("Three pears.")))
}

// restoredParts are a restore of a rendering in total parts: joined as Claude
// Code joins them, a transcript ending with a line end.
func restoredParts(total int) []string {
	var texts []string
	for k := 1; k <= total; k++ {
		body := fmt.Sprintf("restored line %d, quince%d\nanother line", k, k)
		if k == 1 {
			body = logs.PreambleHeads[0] + nl + nl + "- session: `s`" + nl + body
		}
		if k == total {
			body += nl
		}
		texts = append(texts, body)
	}
	return texts
}

// TestARestoreIsOneLine: what a restore held is the session's own record, so
// one line stands for it, in every mode, and nothing of it is rendered.
func TestARestoreIsOneLine(t *testing.T) {
	verbose := Options{ShowTools: true, Keep: All, Ladder: true, Resuming: true}
	for _, o := range []Options{defaults, verbose} {
		out := renderWith(t, o, restoredSession(true, restoredParts(2)...)...)
		line := "\U000023BF [inserted by the SessionStart hook] [the session's own record up to this compaction, " +
			"restored here by pipefall in 2 parts, 7 lines, is not repeated]"
		if strings.Count(out, line) != 1 || strings.Contains(out, "quince") || strings.Contains(out, parts.RestorePrefix) ||
			strings.Count(out, logs.PreambleHeads[0]) != 0 {
			t.Errorf("%s", out)
		}
		if !strings.Contains(out, "And the pears?") || !strings.Contains(out, "Three pears.") {
			t.Errorf("what came after the restore: %s", out)
		}
	}
}

// TestAnAgentsRestoreIsItsOwn: the line in an agent's log says that the record was the
// agent's, for the log of the session that started it holds another.
func TestAnAgentsRestoreIsItsOwn(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	log := write(t, filepath.Join(t.TempDir(), "s1", "subagents", "agent-aaaa1111.jsonl"), restoredSession(true, restoredParts(2)...)...)
	if out := renderPath(t, log, defaults); !strings.Contains(out, "[inserted by the SessionStart hook] [the agent's record up to this compaction, restored here by pipefall in 2 parts, 7 lines, is not repeated]") {
		t.Errorf("%s", out)
	}
}

func TestEachKindOfRestoreHasItsLine(t *testing.T) {
	for _, c := range []struct {
		texts []string
		line  string
	}{
		{restoredParts(1), "restored here by pipefall in 1 part, 5 lines, is not repeated]"},
		{restoredParts(5), "restored here by pipefall in 5 parts, 13 lines, is not repeated]"},
		{[]string{parts.Late + " It is still being written."}, "was to be restored here by pipefall, but was not ready in time]"},
		{[]string{parts.Failed + " The reason is in errors.log."}, "was to be restored here by pipefall, but could not be made]"},
		{[]string{parts.RestorePrefix + ": not ready in time.] It is still being rendered."}, "was to be restored here by pipefall, but was not ready in time]"},
		{[]string{parts.RestorePrefix + ": it could not be made.] The reason is in errors.log."}, "was to be restored here by pipefall, but could not be made]"},
	} {
		out := render(t, restoredSession(true, c.texts...)...)
		if !strings.Contains(out, "[inserted by the SessionStart hook] [the session's own record up to this compaction") ||
			!strings.Contains(out, c.line) || strings.Contains(out, "It is still") || strings.Contains(out, "errors.log") {
			t.Errorf("%s", out)
		}
	}
}

// TestAHandoverThatNamesNothingHasALine: a handover stands as a line that names the
// sessions it held, from its own first part. The line said in place of one names
// none, nor does one whose first part never went in: each still stands as a line,
// never whole.
func TestAHandoverThatNamesNothingHasALine(t *testing.T) {
	texts := restoredParts(3)
	for _, c := range []struct {
		first int
		texts []string
		line  string
	}{
		{1, []string{parts.Late + " It is still being written."}, "was to be handed on here by pipefall, but was not ready in time]"},
		{1, []string{parts.Failed + " The reason is in errors.log."}, "was to be handed on here by pipefall, but could not be made]"},
		{2, texts[1:], "handed on here by pipefall in 2 parts, 4 lines, is not repeated]"},
	} {
		var commands []string
		for k := range c.texts {
			commands = append(commands, handoverCommand(c.first+k))
		}
		rows := hooked("h1", "u1", commands, c.texts)
		for _, r := range rows {
			if a, ok := r["attachment"].(row); ok {
				a["hookEvent"], a["hookName"] = "SubagentStart", "SubagentStart:builder"
				if out, ok := a["stdout"].(string); ok {
					a["stdout"] = strings.Replace(out, "SessionStart", "SubagentStart", 1)
				}
			}
		}
		rows = append(append([]row{rec("user", "u1", "", "Count the apples.")}, rows...), rec("assistant", "a1", "h1", words("Seven apples.")))
		out := render(t, rows...)
		if !strings.Contains(out, "[inserted by the SubagentStart hook] [the transcript of the charge's work before this agent") ||
			!strings.Contains(out, c.line) || strings.Contains(out, "quince") || strings.Contains(out, "errors.log") || !strings.Contains(out, "Seven apples.") {
			t.Errorf("%s", out)
		}
	}
}

// TestARestoreLeavesTheRestAsItWas: the session renders as it would without
// the restore, its one line aside, also where the model carried on after the
// compaction with no one asking.
func TestARestoreLeavesTheRestAsItWas(t *testing.T) {
	verbose := Options{ShowTools: true, Keep: All, Ladder: true, Resuming: true}
	for _, o := range []Options{defaults, verbose} {
		for _, prompted := range []bool{true, false} {
			without := renderWith(t, o, restoredSession(prompted)...)
			with := renderWith(t, o, restoredSession(prompted, restoredParts(2)...)...)
			var kept []string
			for _, block := range strings.Split(with, nl+nl) {
				if !strings.Contains(block, "[inserted by the SessionStart hook]") {
					kept = append(kept, block)
				}
			}
			if strings.Join(kept, nl+nl) != without {
				t.Errorf("prompted %v:\n%s\n----\n%s", prompted, with, without)
			}
		}
	}
}

// TestAnotherHooksTextBesideARestoreIsNotRendered: a restore and another
// hook's text in one added context: the restore is its line, and the other
// hook's text, a transcript or not, is left out as any hook's added context
// is. Only what pipefall's hooks put in is known for a transcript.
func TestAnotherHooksTextBesideARestoreIsNotRendered(t *testing.T) {
	other := logs.PreambleHeads[0] + nl + nl + "made up" + nl + nl + "# Session: elsewhere" + nl + "- session: `gone-0000`" + nl + nl +
		"\U0000276F far away" + nl + nl + "[Claude Resuming...]"
	rows := restoredSession(true)
	texts := append(restoredParts(2), other)
	commands := []string{"C:/work/home/.claude/pipefall/bin/9.9.9/pipefall.exe restore --part 1 --parts 40",
		"C:/work/home/.claude/pipefall/bin/9.9.9/pipefall.exe restore --part 2 --parts 40", "C:/work/hooks/remind.cmd"}
	inserted := append(rows[:3:3], hooked("h1", "s1", commands, texts)...)
	inserted = append(inserted, rec("user", "u2", "h1", "And the pears?"), rec("assistant", "a2", "u2", words("Three pears.")))
	out := render(t, inserted...)
	if !strings.Contains(out, "restored here by pipefall in 2 parts") || strings.Contains(out, "far away") || strings.Contains(out, "quince") {
		t.Errorf("%s", out)
	}
}
