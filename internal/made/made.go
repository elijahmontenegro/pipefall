// Package made is for tests: the logs of made-up sessions and agents, written
// record by record as Claude Code writes them, with the time each record was
// made and the ways an agent's work ends. The shapes are those Claude Code
// 2.1.354 wrote; the words are the test's own.
package made

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Start is when a made-up log's clock starts, unless a test sets it.
var Start = time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)

// Log is a log in the making. Each call that writes to it moves its clock on by
// a second first, and links the record to the one before.
type Log struct {
	t       *testing.T
	Path    string
	ID      string // the session's, or the agent's, bare
	session string
	cwd     string
	agent   bool
	now     time.Time
	records int
	calls   int
	parent  string
	held    []byte // records not in the file yet, while many are written at once
	holding bool
}

// Session starts the log of a session, in its project's folder of sessions.
func Session(t *testing.T, folder, id, cwd string) *Log {
	t.Helper()
	l := &Log{t: t, Path: filepath.Join(folder, id+".jsonl"), ID: id, session: id, cwd: cwd, now: Start}
	l.create()
	return l
}

// Agent starts the log of an agent of a type that a session started, in the
// session's own folder, with the meta file that says its type.
func Agent(t *testing.T, folder, session, id, agentType, cwd string) *Log {
	t.Helper()
	return agent(t, filepath.Join(folder, session, "subagents"), session, id, agentType, cwd)
}

// WorkflowAgent is an agent that a workflow of a session's started: its log is in the
// folder of that run. The run's journal says that it started.
func WorkflowAgent(t *testing.T, folder, session, run, id, agentType, cwd string) *Log {
	t.Helper()
	l := agent(t, filepath.Join(folder, session, "subagents", "workflows", run), session, id, agentType, cwd)
	l.journal(map[string]any{"type": "started", "key": "v2:" + id, "agentId": id})
	return l
}

func agent(t *testing.T, in, session, id, agentType, cwd string) *Log {
	t.Helper()
	l := &Log{t: t, Path: filepath.Join(in, "agent-"+id+".jsonl"), ID: id, session: session, cwd: cwd, agent: true, now: Start}
	l.create()
	meta, _ := json.Marshal(map[string]string{"agentType": agentType, "description": "a step", "toolUseId": "toolu_start_" + id})
	l.must(os.WriteFile(filepath.Join(filepath.Dir(l.Path), "agent-"+id+".meta.json"), meta, 0o644))
	return l
}

// journal adds a line to the journal of the run that started the agent.
func (l *Log) journal(r map[string]any) {
	l.t.Helper()
	line, err := json.Marshal(r)
	l.must(err)
	f, err := os.OpenFile(filepath.Join(filepath.Dir(l.Path), "journal.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	l.must(err)
	_, err = f.Write(append(line, '\n'))
	l.must(err)
	l.must(f.Close())
}

func (l *Log) must(err error) {
	l.t.Helper()
	if err != nil {
		l.t.Fatal(err)
	}
}

func (l *Log) create() {
	l.t.Helper()
	l.must(os.MkdirAll(filepath.Dir(l.Path), 0o755))
	l.must(os.WriteFile(l.Path, nil, 0o644))
}

// At sets the log's clock: the next record is written at that time.
func (l *Log) At(at time.Time) *Log {
	l.now = at.Add(-time.Second)
	return l
}

// Now is the time of the log's last record.
func (l *Log) Now() time.Time { return l.now }

// Parent is the log's last record, and After links the next to another than that: to where
// a run of its own left off, as where two processes write one log.
func (l *Log) Parent() string { return l.parent }

func (l *Log) After(record string) *Log {
	l.parent = record
	return l
}

// Add writes a record of a kind, with the fields every record has and those
// given.
func (l *Log) Add(kind string, fields map[string]any) *Log {
	l.t.Helper()
	l.records++
	l.now = l.now.Add(time.Second)
	// Unique across logs: a document's claims go by it.
	uuid := fmt.Sprintf("%08x-0000-4000-8000-%012d", crc32.ChecksumIEEE([]byte(l.Path)), l.records)
	r := map[string]any{"type": kind, "uuid": uuid, "parentUuid": nil, "timestamp": l.now.UTC().Format("2006-01-02T15:04:05.000Z"),
		"sessionId": l.session, "cwd": l.cwd, "entrypoint": "cli", "isSidechain": l.agent, "userType": "external", "version": "2.1.354"}
	if l.agent {
		r["agentId"] = l.ID
	}
	if l.parent != "" {
		r["parentUuid"] = l.parent
	}
	for k, v := range fields {
		r[k] = v
	}
	l.parent = uuid
	// Claude Code writes < and > as they are, where Go would escape them.
	var line bytes.Buffer
	encoder := json.NewEncoder(&line)
	encoder.SetEscapeHTML(false)
	l.must(encoder.Encode(r))
	l.held = append(l.held, line.Bytes()...)
	if !l.holding {
		l.flush()
	}
	return l
}

// flush puts the records held into the file.
func (l *Log) flush() {
	l.t.Helper()
	f, err := os.OpenFile(l.Path, os.O_APPEND|os.O_WRONLY, 0o644)
	l.must(err)
	_, err = f.Write(l.held)
	l.must(err)
	l.must(f.Close())
	l.held = nil
}

// Many writes n runs of records at once: a file opened for each record of a
// long log is slow.
func (l *Log) Many(n int, write func(k int)) *Log {
	l.t.Helper()
	l.holding = true
	for k := range n {
		write(k)
	}
	l.holding = false
	l.flush()
	return l
}

// Asked is what the session or the agent was asked: a prompt, a step, a
// message sent to it later.
func (l *Log) Asked(words string) *Log {
	l.t.Helper()
	return l.Add("user", map[string]any{"message": map[string]any{"role": "user", "content": words}})
}

// Messaged is a message that the session sent the agent, while it worked or after its
// end: what it was told since its first step, and by whom.
func (l *Log) Messaged(words string) *Log {
	l.t.Helper()
	return l.Add("user", map[string]any{"isMeta": true, "origin": map[string]any{"kind": "coordinator"},
		"message": map[string]any{"role": "user", "content": words}})
}

// Told is what Claude Code opens a new agent's log with, from 2.1.347 on, before
// the agent's first step: a copy of what the person had told the session that
// started it, with the time it was said. The log's clock stays as it was.
func (l *Log) Told(at time.Time, words string) *Log {
	l.t.Helper()
	now := l.now
	l.now = at.Add(-time.Second)
	l.Add("attachment", map[string]any{"attachment": map[string]any{"type": "queued_command", "prompt": words, "isMeta": true,
		"source_uuid": fmt.Sprintf("%08x-0000-4000-8000-000000000000", crc32.ChecksumIEEE([]byte(words))), "origin": map[string]any{"kind": "unclassified"},
		"timestamp": at.UTC().Format("2006-01-02T15:04:05.000Z"), "forwardedIntent": map[string]any{"lineage": l.session, "source": "typed"}, "reminderId": "made"},
		"rendered": []any{map[string]any{"content": "What the person told the session, copied in: " + words}}, "renderedRole": "user"})
	l.now = now
	return l
}

// message writes a record of an assistant's message of one block.
func (l *Log) message(id, stop string, block map[string]any, more map[string]any) *Log {
	l.t.Helper()
	fields := map[string]any{"message": map[string]any{"id": id, "role": "assistant", "model": "made-model",
		"content": []any{block}, "stop_reason": stop, "usage": map[string]any{"input_tokens": 10, "output_tokens": 90}}}
	for k, v := range more {
		fields[k] = v
	}
	return l.Add("assistant", fields)
}

func (l *Log) id(kind string) string {
	l.calls++
	return fmt.Sprintf("%s_%s_%d", kind, l.ID, l.calls)
}

// Said is words of the assistant's, in the middle of its turn.
func (l *Log) Said(words string) *Log {
	l.t.Helper()
	return l.message(l.id("msg"), "tool_use", map[string]any{"type": "text", "text": words}, nil)
}

// call writes a call and what it returned, the two as one message and its
// result.
func (l *Log) call(tool string, input map[string]any, returned string) *Log {
	l.t.Helper()
	id := l.id("toolu")
	l.message("msg_"+id, "tool_use", map[string]any{"type": "tool_use", "id": id, "name": tool, "input": input}, nil)
	return l.Add("user", map[string]any{"message": map[string]any{"role": "user",
		"content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": returned}}}})
}

// Ran is a shell command the assistant ran, and what it printed.
func (l *Log) Ran(command, returned string) *Log {
	l.t.Helper()
	return l.RanFor("Run it", command, returned)
}

// RanFor is one, described as the assistant describes what a command is for.
func (l *Log) RanFor(why, command, returned string) *Log {
	l.t.Helper()
	return l.call("Bash", map[string]any{"command": command, "description": why}, returned)
}

// Beside is what Claude Code puts beside a call's result, as a user's words: an
// image it opened, a skill's text.
func (l *Log) Beside(words string) *Log {
	l.t.Helper()
	return l.Add("user", map[string]any{"isMeta": true, "turnCompanion": true, "message": map[string]any{"role": "user",
		"content": []any{map[string]any{"type": "text", "text": words}}}})
}

// hook writes what Claude Code records of a hook that ran.
func (l *Log) hook(event string) *Log {
	l.t.Helper()
	return l.Add("attachment", map[string]any{"attachment": map[string]any{"type": "hook_success", "hookName": event, "hookEvent": event,
		"toolUseID": "toolu_hook", "content": "", "stdout": "", "stderr": "", "exitCode": 0, "command": "made-hook"}})
}

// HandedBack ends an agent's work with its report: the call that hands it
// back, what that returned, and what Claude Code records of the hooks around
// it.
func (l *Log) HandedBack(report string) *Log {
	l.t.Helper()
	return l.call("SubagentHandback", map[string]any{"message": report}, "Delivered.").hook("PostToolUse").hook("SubagentStop")
}

// Answered ends the work of an agent that a workflow started, with what the workflow
// asked it for. Claude Code records that in its log and in the run's journal, and
// nothing of it in the session's.
func (l *Log) Answered(answer map[string]any) *Log {
	l.t.Helper()
	l.call("StructuredOutput", answer, "Structured output provided successfully")
	l.journal(map[string]any{"type": "result", "key": "v2:" + l.ID, "agentId": l.ID, "result": answer})
	return l
}

// Finished is the assistant's last words of a turn, which end it.
func (l *Log) Finished(words string) *Log {
	l.t.Helper()
	return l.message(l.id("msg"), "end_turn", map[string]any{"type": "text", "text": words}, nil)
}

// Failed is an API failure that ended the turn, as a full context, a usage
// limit or a safeguard does: written as the assistant's message.
func (l *Log) Failed(words string) *Log {
	l.t.Helper()
	return l.Add("assistant", map[string]any{"isApiErrorMessage": true, "error": "made", "message": map[string]any{"id": l.id("msg"),
		"role": "assistant", "model": "<synthetic>", "content": []any{map[string]any{"type": "text", "text": words}}, "stop_reason": "stop_sequence"}})
}

// Interrupted is a turn the person stopped.
func (l *Log) Interrupted() *Log {
	l.t.Helper()
	return l.Asked("[Request interrupted by user]")
}

// Compacted is a compaction: its boundary, which starts a new root, and the
// summary Claude Code goes on from.
func (l *Log) Compacted(summary string) *Log {
	l.t.Helper()
	logical := l.parent
	l.parent = ""
	l.Add("system", map[string]any{"subtype": "compact_boundary", "content": "Conversation compacted", "level": "info",
		"logicalParentUuid": logical, "compactMetadata": map[string]any{"trigger": "auto", "preTokens": 150100}})
	return l.Add("user", map[string]any{"isCompactSummary": true, "isVisibleInTranscriptOnly": true, "message": map[string]any{"role": "user",
		"content": "This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation.\n\nSummary:\n" + summary}})
}

// Launched is what a session's log records when it starts an agent in the
// background.
func (l *Log) Launched(agent string) *Log {
	l.t.Helper()
	return l.Add("user", map[string]any{"toolUseResult": map[string]any{"isAsync": true, "status": "async_launched", "agentId": agent},
		"message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": "toolu_start_" + agent, "content": "Launched."}}}})
}

// Notified is what a session's log records when an agent it ran in the
// background ends, or when the session is opened again after its own end cut
// the agent off.
func (l *Log) Notified(agent, status string) *Log {
	l.t.Helper()
	return l.Add("queue-operation", map[string]any{"operation": "enqueue", "content": "<task-notification>\n<task-id>" + agent +
		"</task-id>\n<status>" + status + "</status>\n<summary>A step " + status + "</summary>\n</task-notification>"})
}

// Returned is what a session's log records when an agent it waited for ends:
// the result of the call that started it.
func (l *Log) Returned(agent string) *Log {
	l.t.Helper()
	return l.Add("user", map[string]any{"toolUseResult": map[string]any{"status": "completed", "agentId": agent, "content": []any{}},
		"message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": "toolu_start_" + agent, "content": "Done."}}}})
}

// Inserted is what a log records of an event's hooks that added contexts: what
// each printed, with its command, then the block they made. The kind is
// pipefall's hook, "handover" or "restore".
func (l *Log) Inserted(event, kind string, texts ...string) *Log {
	l.t.Helper()
	var items []any
	for i, text := range texts {
		stdout, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": event, "additionalContext": text}})
		l.Add("attachment", map[string]any{"attachment": map[string]any{"type": "hook_success", "hookName": event + ":made", "hookEvent": event,
			"toolUseID": event, "content": "", "stdout": string(stdout), "stderr": "", "exitCode": 0,
			"command": fmt.Sprintf("C:/work/home/.claude/pipefall/bin/9.9.9/pipefall.exe %s --part %d --parts 40", kind, i+1)}})
		items = append(items, text)
	}
	return l.Add("attachment", map[string]any{"attachment": map[string]any{"type": "hook_additional_context", "hookName": event,
		"hookEvent": event, "toolUseID": event, "content": items}})
}

// Turns writes n exchanges, each a prompt and a reply of a line, naming what
// they are about, so a test can find each.
func (l *Log) Turns(n int, about string) *Log {
	l.t.Helper()
	return l.Many(n, func(k int) {
		l.Asked(fmt.Sprintf("Count %s %d.", about, k+1)).Said(fmt.Sprintf("Counted %s %d.", about, k+1))
	})
}
