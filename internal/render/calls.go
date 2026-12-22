package render

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/elijahmontenegro/pipefall/internal/clean"
	"github.com/elijahmontenegro/pipefall/internal/ordered"
	"github.com/elijahmontenegro/pipefall/internal/text"
)

// primaryArg is the argument that says what a call did, rendered bare the
// way the terminal renders it.
var primaryArg = map[string]string{
	"Bash": "command", "PowerShell": "command", "Task": "description",
	"Agent": "description", "Skill": "skill", "Read": "file_path",
	"Write": "file_path", "Edit": "file_path", "NotebookEdit": "file_path",
	"Grep": "pattern", "Glob": "pattern", "WebFetch": "url", "WebSearch": "query",
	// claude.ai's
	"bash_tool": "command", "view": "path", "create_file": "path",
	"str_replace": "path", "web_search": "query", "present_files": "filepaths",
}

// bulkInputKeys are tool inputs that are a file's content rather than a
// description of the call.
var bulkInputKeys = map[string]bool{
	"content": true, "new_string": true, "old_string": true, "targetContent": true,
	"replacementContent": true, "file_text": true, "old_str": true, "new_str": true,
}

// bulkArgChars is how long another argument may be before it is payload,
// whatever it is called.
const bulkArgChars = 800

// noiseArgs are never shown: a timeout changes nothing a reader would do,
// and a description is shown after the call.
var noiseArgs = map[string]bool{"timeout": true, "description": true}

// lookupTools are how an answer was found, never what is now known: the file
// is still on disk and can be read again. They are left out, with their
// results.
var lookupTools = map[string]bool{
	"Read": true, "Grep": true, "Glob": true, "LS": true, "NotebookRead": true,
	"TodoWrite": true, "TodoRead": true, "view": true, "present_files": true,
}

// mutatingTools write a file; what one returns is the harness saying it
// wrote, which the call already says.
var mutatingTools = map[string]bool{
	"Write": true, "Edit": true, "NotebookEdit": true, "MultiEdit": true,
	"create_file": true, "str_replace": true,
}

const (
	// errorLines is how much of a failure's output is kept: enough to
	// reach the error under the exit code's line.
	errorLines = 12
	// tailResults and tailResultLines are how many of the last calls in
	// flight show what they returned, and how much of it.
	tailResults     = 5
	tailResultLines = 40
	// resultLineMax is the longest line of a result kept whole.
	resultLineMax = 200
)

// asText is a value as the transcript writes it: a string as itself, null or
// a missing value as None, true and false as True and False, anything else
// as its JSON.
func asText(v ordered.Value) string {
	switch v.Kind {
	case ordered.String:
		return v.Text
	case ordered.Missing, ordered.Null:
		return "None"
	case ordered.Bool:
		if v.Bool {
			return "True"
		}
		return "False"
	}
	return v.String()
}

// shortPath is a path relative to the session's folder, or whole when it is
// outside it, with forward slashes.
func shortPath(path, cwd string) string {
	if path == "" {
		return "unknown file"
	}
	norm := strings.ReplaceAll(path, "\\", "/")
	root := strings.TrimRight(strings.ReplaceAll(cwd, "\\", "/"), "/")
	if root != "" && strings.HasPrefix(strings.ToLower(norm), strings.ToLower(root)+"/") {
		return dropRunes(norm, text.Len(root)+1)
	}
	return norm
}

// dropRunes is s without its first n runes.
func dropRunes(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[i:]
		}
		n--
	}
	return ""
}

// planFile reports whether a path names a plan or a journal: "plan",
// "journal", either with an "s", standing between separators, "_" or "-",
// or at an end, in any case.
func planFile(p string) bool {
	for i := 0; i <= len(p); i++ {
		if i > 0 && !strings.ContainsRune("\\/_-", rune(p[i-1])) {
			continue
		}
		for _, w := range []string{"plan", "journal"} {
			end, ok := text.FoldAt(p, i, w)
			if !ok {
				continue
			}
			ends := []int{end}
			if e, ok := text.FoldAt(p, end, "s"); ok {
				ends = append(ends, e)
			}
			for _, e := range ends {
				if e == len(p) || e == len(p)-1 && p[e] == '\n' || strings.ContainsRune("\\/_.-", rune(p[e])) {
					return true
				}
			}
		}
	}
	return false
}

// oneLine makes a command one line: its lines that are not blank, trimmed,
// joined by "; ", or by a space after one that ends with an operator or an
// opening bracket; and an ellipsis with the white space around it made " "
// and the ellipsis.
func oneLine(command string) string {
	var out string
	first := true
	for _, r := range text.Lines(command) {
		r = text.TrimSpace(r)
		if r == "" {
			continue
		}
		switch {
		case first:
			out, first = r, false
		case endsWithJoiner(out):
			out += " " + r
		default:
			out += "; " + r
		}
	}
	if first {
		return ""
	}
	return text.TrimSpace(spaceEllipses(out))
}

func endsWithJoiner(s string) bool {
	for _, e := range []string{"&&", "||", "|", ";", "{", "("} {
		if strings.HasSuffix(s, e) {
			return true
		}
	}
	return false
}

// spaceEllipses makes each ellipsis, with the white space on either side of
// it, a space and the ellipsis.
func spaceEllipses(s string) string {
	if !strings.Contains(s, clean.Ellipsis) {
		return s
	}
	var b strings.Builder
	from := 0
	for {
		j := strings.Index(s[from:], clean.Ellipsis)
		if j < 0 {
			break
		}
		j += from
		start := j
		for start > from {
			r, w := utf8.DecodeLastRuneInString(s[from:start])
			if !text.IsSpace(r) {
				break
			}
			start -= w
		}
		end := j + len(clean.Ellipsis)
		for end < len(s) {
			r, w := utf8.DecodeRuneInString(s[end:])
			if !text.IsSpace(r) {
				break
			}
			end += w
		}
		b.WriteString(s[from:start])
		b.WriteString(" " + clean.Ellipsis)
		from = end
	}
	b.WriteString(s[from:])
	return b.String()
}

// formatCall is a tool call as one line: its name, the argument that says
// what it did, bare, and its other arguments as key=value, each bulky one an
// ellipsis; and after a dash, the description the call gave. A call that
// writes a file is its action and the file.
func formatCall(name ordered.Value, input ordered.Value, cwd string) string {
	tool := asText(name)
	path := first(input, "file_path", "path", "TargetFile")
	switch tool {
	case "Edit", "Write", "NotebookEdit", "create_file", "str_replace":
		if !truthy(path) {
			path = input.Get("path")
		}
		p := ""
		if truthy(path) {
			p = asText(path)
		}
		action := "Write"
		if tool == "Edit" || tool == "str_replace" {
			action = "Update"
		}
		label := ""
		if p != "" && planFile(p) {
			label = "Plan: "
		}
		return action + "(" + label + shortPath(p, cwd) + ")"
	}

	primary, named := primaryArg[tool]
	head, hasHead := "", false
	if named {
		if h := input.Get(primary); h.Kind == ordered.String && h.Text != "" {
			head, hasHead = oneLine(clean.Embedded(clean.Repair(h.Text))), true
			if primary == "file_path" || primary == "path" {
				head = shortPath(head, cwd)
			}
		}
	}
	var parts []string
	for _, m := range input.Obj {
		if bulkInputKeys[m.Key] || noiseArgs[m.Key] || hasHead && m.Key == primary {
			continue
		}
		var shown string
		if m.Value.Kind == ordered.String {
			if text.Len(m.Value.Text) > bulkArgChars {
				shown = clean.Ellipsis
			} else {
				shown = oneLine(clean.Repair(m.Value.Text))
			}
		} else {
			shown = m.Value.String()
			if text.Len(shown) > bulkArgChars {
				shown = clean.Ellipsis
			}
		}
		parts = append(parts, m.Key+"="+shown)
	}
	inner := head
	if len(parts) > 0 {
		if inner != "" {
			inner += ", " + strings.Join(parts, ", ")
		} else {
			inner = strings.Join(parts, ", ")
		}
	}
	call := tool + "(" + inner + ")"
	if why := input.Get("description"); why.Kind == ordered.String && why.Text != "" {
		return call + " \U00002014 " + why.Text
	}
	return call
}

// first is the first of keys an object holds a value for that counts.
func first(v ordered.Value, keys ...string) ordered.Value {
	for _, k := range keys {
		if x := v.Get(k); truthy(x) {
			return x
		}
	}
	return ordered.Value{}
}

// resultText is what a result says: its text blocks, or its text, cleaned
// of the harness's tags.
func resultText(content ordered.Value) string {
	var s string
	switch content.Kind {
	case ordered.Array:
		var parts []string
		for _, b := range content.Arr {
			if b.Kind == ordered.Object && b.Get("type").Str() == "text" {
				parts = append(parts, b.Get("text").Str())
			}
		}
		s = strings.Join(parts, "\n")
	case ordered.String:
		s = content.Text
	default:
		s = asText(content)
	}
	return text.TrimSpace(clean.Tags(s))
}

// looksLikeError reports whether a result reads as a failure, for records
// written before is_error existed: it opens with a tool error's tag, Error,
// Traceback or Exception as a word, or its first line says it exited with
// a code from 1 to 9.
func looksLikeError(s string) bool {
	head := text.Head(strings.TrimLeftFunc(s, text.IsSpace), 200)
	if _, ok := text.FoldAt(head, 0, "<tool_use_error>"); ok {
		return true
	}
	for _, w := range []string{"error", "traceback", "exception"} {
		if end, ok := text.FoldAt(head, 0, w); ok && wordEnds(head, end) {
			return true
		}
	}
	line, _, _ := strings.Cut(head, "\n")
	for i := 0; i < len(line); {
		if end, ok := text.FoldAt(line, i, "exit code "); ok && wordStarts(line, i) && end < len(line) && '1' <= line[end] && line[end] <= '9' {
			return true
		}
		_, w := utf8.DecodeRuneInString(line[i:])
		i += w
	}
	return false
}

// wordEnds reports whether a word ends at byte i of s: s ends there or
// what follows is no word character.
func wordEnds(s string, i int) bool {
	if i >= len(s) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(s[i:])
	return !text.IsWord(r)
}

// wordStarts reports whether a word may start at byte i of s: s starts
// there or what precedes is no word character.
func wordStarts(s string, i int) bool {
	if i == 0 {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(s[:i])
	return !text.IsWord(r)
}

// powershellNoise reports whether a line is the furniture PowerShell wraps
// around a native command's failure: the position, the echoed command,
// its underline, and two identifying fields.
func powershellNoise(line string) bool {
	s := strings.TrimLeftFunc(line, text.IsSpace)
	if rest, ok := strings.CutPrefix(s, "At line:"); ok {
		rest, ok = digits(rest)
		if !ok {
			return false
		}
		rest, ok = strings.CutPrefix(rest, " char:")
		if !ok {
			return false
		}
		_, ok = digits(rest)
		return ok
	}
	rest, ok := strings.CutPrefix(s, "+")
	if !ok {
		return false
	}
	for _, field := range []string{" CategoryInfo", " FullyQualifiedErrorId"} {
		if after, ok := strings.CutPrefix(rest, field); ok && wordEnds(after, 0) {
			return true
		}
	}
	rest = strings.TrimLeft(rest, " ")
	switch {
	case strings.HasPrefix(rest, "..."), atEnd(rest):
		return true
	case strings.HasPrefix(rest, "~"):
		return atEnd(strings.TrimLeftFunc(strings.TrimLeft(rest, "~"), text.IsSpace))
	}
	return false
}

// atEnd reports whether s is empty or only a line end, where a pattern's
// end may match.
func atEnd(s string) bool { return s == "" || s == "\n" }

// digits takes one or more decimal digits off the front of s.
func digits(s string) (string, bool) {
	i := 0
	for i < len(s) && '0' <= s[i] && s[i] <= '9' {
		i++
	}
	return s[i:], i > 0
}

// failureRows are a failure's lines worth reading: not blank, not
// PowerShell's furniture, their ends trimmed.
func failureRows(s string) []string {
	var rows []string
	for _, l := range text.Lines(s) {
		if text.TrimSpace(l) == "" || powershellNoise(l) {
			continue
		}
		rows = append(rows, strings.TrimRightFunc(l, text.IsSpace))
	}
	return rows
}

// cutRow is a row cut to resultLineMax runes, with an ellipsis when cut.
func cutRow(r string) string { return text.Shorten(r, resultLineMax) }

// formatResult is a result's line under its call: a failure with the
// start of its output, or nothing for a success, whose output can be had
// again by running the call.
func formatResult(b ordered.Value, tool toolInfo) string {
	s := resultText(contentOf(b))
	failed := truthy(b.Get("is_error"))
	if k := b.Get("is_error").Kind; k == ordered.Missing || k == ordered.Null {
		failed = looksLikeError(s)
	}
	if !failed {
		return ""
	}
	name := "Unknown"
	if tool.known {
		name = asText(tool.name)
	}
	rows := failureRows(s)
	if len(rows) == 0 {
		return result + " " + name + " failed"
	}
	kept := make([]string, 0, errorLines+1)
	for i, r := range rows {
		if i == errorLines {
			kept = append(kept, clean.Ellipsis+" "+strconv.Itoa(len(rows)-errorLines)+" more lines")
			break
		}
		kept = append(kept, cutRow(r))
	}
	return result + " " + name + " failed: " + strings.Join(kept, "\n"+strings.Repeat(" ", text.Len(result)))
}

// contentOf is a block's content, "" when it has none.
func contentOf(b ordered.Value) ordered.Value {
	c := b.Get("content")
	if c.Kind == ordered.Missing {
		return ordered.Str("")
	}
	return c
}

// speechTools are the calls whose argument is words to someone, and who.
var speechTools = map[string]string{
	"SubagentHandback": "report to the session that launched it",
	answerTool:         "answer to the workflow that launched it",
	"SendMessage":      "to {to}",
}

// answerTool is the call an agent of a workflow answers with, in the fields the
// workflow asked for.
const answerTool = "StructuredOutput"

// speech is the words a speaking call carries, labelled with whom they
// were for, or "". An answer's words are its fields, as JSON.
func speech(name string, input ordered.Value) string {
	label, ok := speechTools[name]
	if !ok {
		return ""
	}
	words := first(input, "message", "content")
	if name == answerTool {
		words = ordered.Str(input.Indented())
	}
	if words.Kind != ordered.String || text.TrimSpace(words.Text) == "" {
		return ""
	}
	to := "another agent"
	if x := first(input, "to", "recipient"); x.Kind != ordered.Missing {
		to = asText(x)
	}
	return "[" + strings.Replace(label, "{to}", to, 1) + "] " + text.TrimSpace(words.Text)
}
