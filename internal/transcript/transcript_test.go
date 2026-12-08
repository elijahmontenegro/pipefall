package transcript

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elijahmontenegro/pipefall/internal/logs"
	"github.com/elijahmontenegro/pipefall/internal/ordered"
)

var base = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

type world struct {
	t                   *testing.T
	root, work, exports string
}

func newWorld(t *testing.T) *world {
	root := t.TempDir()
	w := &world{t: t, root: root, work: filepath.Join(root, "work"), exports: filepath.Join(root, "downloads")}
	// A render with no -o writes into ~/Documents.
	t.Setenv("USERPROFILE", filepath.Join(root, "home"))
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(root, "claude"))
	t.Setenv("CLAUDE_EXPORTS", w.exports)
	for _, d := range []string{logs.ProjectsRoot(), w.work, w.exports} {
		os.MkdirAll(d, 0o755)
	}
	return w
}

func (w *world) sessions(name string) (dir, sessions string) {
	dir = filepath.Join(w.work, name)
	sessions = filepath.Join(logs.ProjectsRoot(), logs.EncodeProject(dir))
	os.MkdirAll(dir, 0o755)
	os.MkdirAll(sessions, 0o755)
	return dir, sessions
}

// log writes records, padded to size bytes when size is larger, last
// written minutes after base.
func (w *world) log(path string, minutes, size int, records ...string) {
	data := strings.Join(records, "\n") + "\n"
	if len(data) < size {
		data += strings.Repeat(" ", size-len(data))
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		w.t.Fatal(err)
	}
	at := base.Add(time.Duration(minutes) * time.Minute)
	os.Chtimes(path, at, at)
}

func run(args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := Run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func quote(s string) string { return ordered.Str(s).String() }

func user(text string) string {
	return `{"type":"user","uuid":"u","cwd":"/repo","message":{"role":"user","content":[{"type":"text","text":` + quote(text) + `}]}}`
}

func local(minutes int) string {
	return base.Add(time.Duration(minutes) * time.Minute).Local().Format("2006-01-02 15:04")
}

func TestTheListIsOneLineASessionNewestFirst(t *testing.T) {
	w := newWorld(t)
	_, s := w.sessions("app")
	title := `{"type":"ai-title","aiTitle":"Building the thing, with a title long enough to be cut at fifty-eight"}`
	w.log(filepath.Join(s, "0f3c9a2e-1111-2222-3333-444455556666.jsonl"), 3, 1536, title, user("hi"))
	w.log(filepath.Join(s, "short.jsonl"), 2, 2560, user("  a\n  prompt\tsqueezed "))
	w.log(filepath.Join(s, "untitled.jsonl"), 1, 1024*1024+512, user("<command-name>x</command-name>"))
	w.log(filepath.Join(w.exports, "chat.jsonl"), 4, 0, `{"uuid":"e","sender":"human","content":[{"type":"text","text":"from the export"}]}`)
	code, out, errOut := run("-l")
	project := logs.EncodeProject(filepath.Join(w.work, "app"))
	if len(project) > 26 {
		project = project[:26]
	}
	pad := func(s string, n int) string { return s + strings.Repeat(" ", n-len(s)) }
	want := pad("chat", 22) + "  " + local(4) + "         0K  " + pad("downloads", 26) + "  from the export\n" +
		"0f3c9a2e-1111-2222-33\U00002026  " + local(3) + "         2K  " + pad(project, 26) + "  Building the thing, with a title long enough to be cut at \U00002026\n" +
		pad("short", 22) + "  " + local(2) + "         2K  " + pad(project, 26) + "  a prompt squeezed\n" +
		pad("untitled", 22) + "  " + local(1) + "     1,024K  " + pad(project, 26) + "  (untitled)\n"
	if code != 0 || out != want || errOut != "" {
		t.Errorf("exit %d, stderr %q, list:\n%s\nwant\n%s", code, errOut, out, want)
	}
	if code, out, _ := run("-l", "--limit", "-3"); code != 0 || strings.Count(out, "\n") != 1 {
		t.Errorf("--limit -3 keeps all but the last 3: exit %d\n%s", code, out)
	}
	if code, _, errOut := run("-l", "--limit", "0"); code != 1 || errOut != "transcript: no sessions under "+logs.ProjectsRoot()+"\n" {
		t.Errorf("--limit 0: exit %d, %q", code, errOut)
	}
}

func TestTheTagCensus(t *testing.T) {
	w := newWorld(t)
	_, s := w.sessions("app")
	long := "<" + strings.Repeat("n", 40) + ">"
	far := "<far" + strings.Repeat(" ", 400) + ">" + "<nearly" + strings.Repeat(" ", 400) + "/>" + "<over" + strings.Repeat(" ", 401) + ">"
	w.log(filepath.Join(s, "one.jsonl"), 2, 0,
		user("<system-reminder>\nx\n</system-reminder>\nand <b>bold</b> <b>"),
		user("<task id=\"1\">\nbody\n</task>  \n<task>\n<em>a</em>"),
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_result","content":"<out>\n</out>"},{"type":"text","text":"","content":"<in>"}]}}`,
		`{"type":"system","message":{"content":"<ignored>"}}`,
		user(long+" "+far),
		// A line with no "<" before a letter or "/" as written is passed over
		// unread, though its JSON escapes one.
		`{"type":"user","message":{"role":"user","content":"escaped `+"\\"+`u003cnot> only"}}`,
		user("<a\nb> on two lines"))
	w.log(filepath.Join(s, "two.jsonl"), 1, 0,
		user("<b>again</b> <task>"),
		`{"type":"user","message":{"role":"user","content":"<x`+"\U000000e9t\U000000e9"+`:x-y_1>"}}`)
	code, out, errOut := run("--tags")
	// Ranked by sessions, then uses; a tie keeps the order first seen. qual%
	// is the share of uses that open a line and close one: task opens two
	// lines of one message and one line's middle in the other.
	want := "2 sessions scanned, 10 distinct tag names\n\n" +
		"tag                              sessions     uses  qual%  treated as\n" +
		"b                                       2        3    0%  left alone\n" +
		"task                                    2        3   67%  unwrapped\n" +
		"system-reminder                         1        1  100%  dropped\n" +
		"em                                      1        1  100%  unwrapped\n" +
		"out                                     1        1  100%  unwrapped\n" +
		"in                                      1        1    0%  left alone\n" +
		strings.Repeat("n", 32) + "        1        1    0%  left alone\n" +
		"far                                     1        1    0%  left alone\n" +
		"nearly                                  1        1    0%  left alone\n" +
		"x\U000000e9t\U000000e9:x-y_1                              1        1    0%  left alone\n"
	if code != 0 || errOut != "" || out != want {
		t.Errorf("exit %d, stderr %q, census:\n%s\nwant\n%s", code, errOut, out, want)
	}
}

func TestRunsExitsAndMessages(t *testing.T) {
	w := newWorld(t)
	dir, s := w.sessions("app")
	w.log(filepath.Join(s, "abcd.jsonl"), 1, 0, user("hi"))
	for _, c := range []struct {
		args []string
		code int
		err  string
	}{
		{[]string{"--last"}, 2, "pipefall transcript: --last needs a value\n"},
		{[]string{"-p", dir, "nope"}, 1, "transcript: no session matching nope in project " + logs.EncodeProject(dir) + "\n  try --list, or -a to search every project\n"},
		{[]string{"-a", "nope"}, 1, "transcript: no session matching nope in any project\n"},
		{[]string{"abcd"}, 0, "transcript: abcd never compacted, so it holds one session and the whole record is verbatim\n"},
	} {
		code, _, errOut := run(c.args...)
		if code != c.code || !strings.HasPrefix(errOut, c.err) {
			t.Errorf("%q: exit %d, %q", c.args, code, errOut)
		}
	}
	if code, out, _ := run("-h"); code != 0 || !strings.HasPrefix(out, "usage: pipefall transcript") {
		t.Errorf("-h: exit %d", code)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(w.root, "none"))
	want := "transcript: no Claude projects directory at " + filepath.Join(w.root, "none", "projects") + "\n  set CLAUDE_CONFIG_DIR if your install lives elsewhere\n"
	if code, _, errOut := run("-l"); code != 2 || errOut != want {
		t.Errorf("no projects folder: exit %d, %q", code, errOut)
	}
}

func TestOpeningTagsAndEnvelopes(t *testing.T) {
	var names []string
	openingTags("<a></a><b x='>'> <c\n> <d"+strings.Repeat("e", 3)+"/><1x> <:x> <f-g:h_i>", func(n string) { names = append(names, n) })
	if got := strings.Join(names, " "); got != "a b d"+strings.Repeat("e", 3)+" f-g:h_i" {
		t.Errorf("tags: %q", got)
	}
	env := envelopes("<x-y>\nz\n</x-y>\n<p_q a=1>\n</p_q> \t\n<Up>\n</Up>\n<r->\n</r->\n<s>\n</s> tail\n<t\n>\n</t>")
	var got []string
	for _, n := range []string{"x-y", "p_q", "Up", "r-", "s", "t"} {
		if env[n] {
			got = append(got, n)
		}
	}
	if strings.Join(got, " ") != "x-y p_q t" {
		t.Errorf("envelopes: %v", got)
	}
}
