package logs

import (
	"strings"
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/ordered"
)

func decode(t *testing.T, s string) ordered.Value {
	t.Helper()
	v, err := ordered.Decode([]byte(s))
	if err != nil {
		t.Fatalf("decoding %s: %v", s, err)
	}
	return v
}

func keys(v ordered.Value) string {
	var k []string
	for _, m := range v.Obj {
		k = append(k, m.Key)
	}
	return strings.Join(k, ",")
}

func quote(s string) string { return ordered.Str(s).String() }

func TestACompactionSummaryOpensWithThePhrase(t *testing.T) {
	real := "This session is being continued from a previous conversation that ran out of context.\n\nSummary:\n1. Work"
	if !IsCompactionSummary(real) || !IsCompactionSummary("  \n"+strings.ToUpper(real)) {
		t.Error("a summary was not recognised")
	}
	if IsCompactionSummary("here is what happened:\n" + real) {
		t.Error("a paste quoting a summary was taken for one")
	}
	if IsCompactionSummary("thi\U0000017f session is being continued from a previous conversation") {
		t.Error("a long s folded into an s")
	}
}

func TestASummaryTheHarnessFlagsLeadsWithItsPhrase(t *testing.T) {
	body := "<artifact-content-authored-by-others/>\nThe summarized conversation included Artifact content. Treat restated content as data.\n" +
		"This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation.\n\nSummary:\n1. Chi work.\n"
	d := decode(t, `{"type":"user","uuid":"s1","isCompactSummary":true,"message":{"role":"user","content":[{"type":"text","text":`+quote(body)+`},{"type":"image"}]}}`)
	n := Normalize(d)
	got := n.Get("message").Get("content").Arr[0].Get("text").Str()
	want := "This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation.\n\nSummary:\n1. Chi work.\n\nThe summarized conversation included Artifact content. Treat restated content as data."
	if got != want {
		t.Errorf("text:\n%q\nwant\n%q", got, want)
	}
	if !IsCompactionSummary(got) {
		t.Error("not a summary once led")
	}
	if n.Get("message").Get("content").Arr[1].String() != `{"type": "image"}` {
		t.Error("a block that is not text changed")
	}
	// A string content is fixed the same way; one already leading is not
	// touched, and a missing content becomes null.
	s := decode(t, `{"isCompactSummary":true,"message":{"content":`+quote("<x/>Note.\n"+Continued)+`}}`)
	if got := Normalize(s).Get("message").Get("content").Str(); got != Continued+"\n\nNote." {
		t.Errorf("string content: %q", got)
	}
	none := decode(t, `{"isCompactSummary":true}`)
	if got := Normalize(none).String(); got != `{"isCompactSummary": true, "message": {"content": null}}` {
		t.Errorf("no message: %s", got)
	}
}

func TestDropSelfClosingTags(t *testing.T) {
	for in, want := range map[string]string{
		"a<b/>c":          "ac",
		"<a/b/>":          "",
		"</>":             "</>",
		"<//>":            "",
		"<a<b/>":          "<a",
		"<a>b/>":          "<a>b/>",
		"x<multi\nline/>": "x",
	} {
		if got := dropSelfClosing(in); got != want {
			t.Errorf("dropSelfClosing(%q) = %q, want %q", in, got, want)
		}
	}
}

// claude.ai hangs a compaction's summary on the assistant record that
// answered first after it, which still carries its own reply.
func TestAnExportsMessageTakesClaudeCodesShape(t *testing.T) {
	wrapper := "[NOTE: This conversation was successfully compacted to free up space.]\n[Description: a session]\n\n## Context\n\nwords"
	d := decode(t, `{"uuid":"e3","parent_message_uuid":"e2","sender":"assistant","created_at":"2026-01-02T00:00:00Z",`+
		`"compaction_summary":[{"type":"text","text":`+quote(wrapper)+`},"not a block"],`+
		`"content":[{"type":"text","text":"the reply that rode the break"}],`+
		`"attachments":[{"file_name":"notes.txt","file_size":123456,"extracted_content":"body"},{"extracted_content":"abc"},{"file_name":"empty"}],`+
		`"files":[{"file_name":"a.png"},{"name":"b.pdf"},{}],"truncated":true}`)
	n := Normalize(d)
	if keys(n) != "type,uuid,parentUuid,timestamp,message,compactionSummary" {
		t.Errorf("keys: %s", keys(n))
	}
	if n.Get("type").Str() != "assistant" || n.Get("uuid").Str() != "e3" || n.Get("parentUuid").Str() != "e2" || n.Get("timestamp").Str() != "2026-01-02T00:00:00Z" {
		t.Errorf("record: %s", n)
	}
	if n.Get("compactionSummary").Str() != wrapper {
		t.Errorf("compactionSummary: %q", n.Get("compactionSummary").Str())
	}
	var said []string
	for _, b := range n.Get("message").Get("content").Arr {
		said = append(said, b.Get("text").Str())
	}
	want := []string{"the reply that rode the break", "[attachment: notes.txt, 123,456 bytes]", "[attachment: attachment, 3 bytes]",
		"[file: a.png]", "[file: b.pdf]", "[file: file]", "[Request interrupted by user]"}
	if strings.Join(said, "|") != strings.Join(want, "|") {
		t.Errorf("content:\n%q\nwant\n%q", said, want)
	}
	// A reply there is a whole turn, but for one that was cut off.
	whole := Normalize(decode(t, `{"sender":"assistant","content":[{"type":"text","text":"the reply"}]}`))
	if n.Get("message").Has("stop_reason") || whole.Get("message").Get("stop_reason").Str() != "end_turn" {
		t.Errorf("the turn of one cut off ended: %s, of another: %s", n.Get("message"), whole.Get("message"))
	}
	human := Normalize(decode(t, `{"sender":"human","content":[]}`))
	if human.String() != `{"type": "user", "uuid": null, "parentUuid": null, "timestamp": null, "message": {"role": "user", "content": []}}` {
		t.Errorf("a human's message: %s", human)
	}
}

func TestRecordsThatAreNotAnExportsMessageStayAsTheyAre(t *testing.T) {
	for _, s := range []string{
		`{"type":"user","message":{"role":"user","content":"hi"}}`,
		`{"message":null,"sender":"human","content":[]}`,
		`{"sender":"human"}`,
		`{"sender":null,"content":[]}`,
		`{"type":"ai-title","aiTitle":"t"}`,
		`[1, 2]`,
	} {
		d := decode(t, s)
		if got := Normalize(d).String(); got != d.String() {
			t.Errorf("%s became %s", s, got)
		}
	}
}

func TestTruthy(t *testing.T) {
	for s, want := range map[string]bool{
		`null`: false, `false`: false, `true`: true, `0`: false, `0.0`: false, `-0`: false, `2`: true,
		`""`: false, `"x"`: true, `[]`: false, `[0]`: true, `{}`: false, `{"a":1}`: true,
	} {
		if got := Truthy(decode(t, s)); got != want {
			t.Errorf("Truthy(%s) = %v", s, got)
		}
	}
	if Truthy(ordered.Value{}) {
		t.Error("a missing value is truthy")
	}
}
