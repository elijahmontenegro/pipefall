package check

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/charge"
	"github.com/elijahmontenegro/pipefall/internal/claude"
	"github.com/elijahmontenegro/pipefall/internal/parts"
	"github.com/elijahmontenegro/pipefall/internal/restore"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// checkRestore is `pipefall check --restore [SESSION_ID]`: after a session
// compacted, did its record go back in as it should? With no session, it is
// the one pipefall restored last in the project. From the session's log and
// pipefall's files, it checks the newest restore inserted:
//   - its parts whole and in order, and joined, equal to the restore's
//     rendering, ending at the line the transcript tool ends with; or the
//     one line said instead, when the rendering came too late or could not
//     be made;
//   - the hook failures recorded around it, by their records, and pipefall's
//     own, from its errors.log.
func checkRestore(stdout, stderr io.Writer, session, projectDir, data string) int {
	project := claude.ProjectDir(projectDir)
	projectFolder := claude.SessionsFolder(project)
	folder := filepath.Join(charge.DataRoot(data), filepath.Base(projectFolder))
	restores := filepath.Join(folder, "restore")
	if session == "" {
		if session = newestRestore(restores); session == "" {
			fmt.Fprintf(stderr, "pipefall has restored no session in %s yet: name one with --restore SESSION_ID\n", project)
			return 1
		}
		fmt.Fprintf(stdout, "the session pipefall restored last here: %s\n", session)
	}
	log := filepath.Join(projectFolder, session+".jsonl")
	if !claude.Exists(log) {
		fmt.Fprintf(stderr, "no log of session %s in %s\n", session, projectFolder)
		return 1
	}
	found, err := scanRestore(log)
	if err != nil {
		fmt.Fprintf(stderr, "pipefall check: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "session %s: compactions in its log: %d\n", session, found.compactions)
	switch {
	case found.parts == nil:
		fmt.Fprintln(stdout, "restore: NONE was inserted")
	case len(found.parts) == 1 && !labelled.MatchString(firstLine(found.parts[0])):
		said, _, _ := strings.Cut(found.parts[0], "]")
		fmt.Fprintf(stdout, "restore inserted at %s: one line instead of the record: %s]\n", found.at, said)
	default:
		fmt.Fprintf(stdout, "restore inserted at %s\n", found.at)
		count := len(found.parts)
		consumed, ok := lastConsumed(restores, session)
		if ok && consumed.Parts > 0 {
			count = consumed.Parts
		}
		report(stdout, found.parts, documents(filepath.Join(restores, session)), "the restore's transcript",
			func(string, []string) int { return count })
		if ok && consumed.Parts > 0 {
			floor := ""
			if consumed.Tokens < parts.Floor {
				floor = fmt.Sprintf(", so a share of %s", text.Commas(parts.Floor))
			}
			fmt.Fprintf(stdout, "budget: %d tokens the session held, from %s%s; %d of %d pieces\n",
				consumed.Tokens, consumed.Source, floor, consumed.Parts, consumed.Pieces)
		}
	}
	failed := fmt.Sprint(len(found.failures))
	if len(found.failures) > 0 {
		failed += " (" + strings.Join(found.failures, ", ") + ")"
	}
	errorsLog := filepath.Join(folder, "errors.log")
	fmt.Fprintf(stdout, "hook errors around it: %s; pipefall errors for its restores: %d (%s)\n",
		failed, restoreFailures(errorsLog, session), errorsLog)
	return 0
}

// restoreFound is what a session's log says of its newest restore.
type restoreFound struct {
	parts       []string // the restore's parts, in the order they went in
	at          string   // when they went in
	compactions int
	failures    []string // the hooks that failed around it, by their records
}

var (
	boundaryMark = []byte(`"subtype":"compact_boundary"`)
	failureMark  = []byte(`"hook_non_blocking_error"`)
	contextMark  = []byte(`"hook_additional_context"`)
	replyMark    = []byte(`"type":"assistant"`)
	restoreMark  = []byte(restore.Prefix)
)

// scanRestore reads a session's log for its newest restore, and for the hook
// failures recorded between the compaction before it and the reply after it.
// Claude Code records a compaction's SessionStart hooks after the compaction
// itself, so they lie in that stretch. With no restore, the stretch is the one
// after the newest compaction.
func scanRestore(log string) (restoreFound, error) {
	var found restoreFound
	f, err := os.Open(log)
	if err != nil {
		return found, err
	}
	defer f.Close()
	type failure struct {
		index int
		name  string
	}
	var failures []failure
	var replies []int
	lastBoundary, anchor := -1, -1
	reader := bufio.NewReaderSize(f, 1<<20)
	for index := 0; ; index++ {
		line, readErr := reader.ReadBytes('\n')
		switch {
		case bytes.Contains(line, boundaryMark):
			var r struct {
				Subtype string `json:"subtype"`
			}
			if json.Unmarshal(line, &r) == nil && r.Subtype == "compact_boundary" {
				found.compactions++
				lastBoundary = index
			}
		case bytes.Contains(line, failureMark):
			if a, ok := attachment(line); ok && a.Type == "hook_non_blocking_error" {
				name := a.HookName
				if name == "" {
					name = "?"
				}
				failures = append(failures, failure{index, name})
			}
		case bytes.Contains(line, restoreMark) && bytes.Contains(line, contextMark):
			if a, ok := attachment(line); ok && a.Type == "hook_additional_context" && a.HookEvent == "SessionStart" {
				if items := restore.Parts(a.Content); len(items) > 0 {
					found.parts, found.at, anchor = items, a.timestamp, index
				}
			}
		case bytes.Contains(line, replyMark):
			var r struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(line, &r) == nil && r.Type == "assistant" {
				replies = append(replies, index)
			}
		}
		if readErr != nil {
			break
		}
	}
	from := lastBoundary
	if found.parts != nil {
		// The compaction before the restore: the newest boundary before it.
		from = -1
		f.Seek(0, io.SeekStart)
		reader.Reset(f)
		for index := 0; index < anchor; index++ {
			line, err := reader.ReadBytes('\n')
			if bytes.Contains(line, boundaryMark) {
				from = index
			}
			if err != nil {
				break
			}
		}
	}
	if from < 0 && found.parts == nil {
		return found, nil
	}
	until := -1
	after := max(from, anchor)
	if i := sort.SearchInts(replies, after+1); i < len(replies) {
		until = replies[i]
	}
	for _, failure := range failures {
		if failure.index > from && (until < 0 || failure.index < until) {
			found.failures = append(found.failures, failure.name)
		}
	}
	return found, nil
}

// hookRecord is a hook's attachment record, as the check reads one.
type hookRecord struct {
	Type      string          `json:"type"`
	HookName  string          `json:"hookName"`
	HookEvent string          `json:"hookEvent"`
	Content   json.RawMessage `json:"content"`
	timestamp string
}

func attachment(line []byte) (hookRecord, bool) {
	var r struct {
		Type       string      `json:"type"`
		Timestamp  string      `json:"timestamp"`
		Attachment *hookRecord `json:"attachment"`
	}
	if json.Unmarshal(line, &r) != nil || r.Type != "attachment" || r.Attachment == nil {
		return hookRecord{}, false
	}
	r.Attachment.timestamp = r.Timestamp
	return *r.Attachment, true
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// lastConsumed is what the last part of the session's latest restore
// recorded.
// newestRestore is the session of the newest restore pipefall began in a
// project's folder of restores, by when its event was made, or "".
func newestRestore(folder string) string {
	entries, _ := os.ReadDir(folder)
	newest, newestTime := "", time.Time{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".event.json") {
			continue
		}
		var ev restore.Event
		data, err := os.ReadFile(filepath.Join(folder, entry.Name()))
		if err != nil || json.Unmarshal(data, &ev) != nil || ev.Session == "" {
			continue
		}
		if newest == "" || ev.Created.After(newestTime) {
			newest, newestTime = ev.Session, ev.Created
		}
	}
	return newest
}

func lastConsumed(folder, session string) (restore.Consumed, bool) {
	var ev restore.Event
	var c restore.Consumed
	data, err := os.ReadFile(filepath.Join(folder, session+".event.json"))
	if err != nil || json.Unmarshal(data, &ev) != nil || ev.ID == "" {
		return c, false
	}
	data, err = os.ReadFile(filepath.Join(folder, session+"-"+ev.ID+".consumed.json"))
	if err != nil || json.Unmarshal(data, &c) != nil {
		return c, false
	}
	return c, true
}

// documents are the restore's documents in a session's folder of renderings,
// newest first; not its whole record.
func documents(folder string) []string {
	entries, _ := os.ReadDir(folder)
	type found struct {
		path string
		time time.Time
	}
	var all []found
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".md") || strings.HasSuffix(name, "_transcript_all.md") {
			continue
		}
		path := filepath.Join(folder, name)
		if info, err := os.Stat(path); err == nil {
			all = append(all, found{path, info.ModTime()})
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].time.After(all[j].time) })
	paths := make([]string, len(all))
	for i, f := range all {
		paths[i] = f.path
	}
	return paths
}

// restoreFailures counts the entries errors.log holds for the session's
// restores.
func restoreFailures(errorsLog, session string) int {
	data, err := os.ReadFile(errorsLog)
	if err != nil {
		return 0
	}
	head := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(session) + ` restore `)
	return len(head.FindAllIndex(data, -1))
}
