package main

import (
	"slices"
	"strings"
	"testing"
)

// The marks a document uses, as escapes so that the source stays ASCII.
const (
	mPrompt = "\U0000276F "
	mSpeech = "\U000025CF "
	mCall   = "\U000023BF "
	mResult = "  \U000023BF  "
	cut     = "\U00002026"
)

// madeUp is a made-up document's body, as the reference lays one out.
var madeUp = []string{
	"# Session: Plan the garden",
	"- project: `C:/demo`",
	"- tools used: Bash 2",
	"  " + mCall[:len(mCall)-1] + "  ./  1 file, 1 edit",
	"",
	"### 1 of 2",
	"",
	"The garden has roses.",
	"",
	"### 2 of 2",
	"",
	"And tulips.",
	"",
	"## The record from here is verbatim",
	mCall + "Session compacted and summarized" + cut,
	"",
	"--- 8 days pass ---",
	"",
	mPrompt + "What should I water first?",
	"It is dry.",
	mSpeech + "Water the roses first.",
	mCall + "Bash(cat > plan.sh <<'EOF'; echo one; EOF; sh plan.sh) " + "\U00002014" + " Run the plan",
	mResult + "one",
	"     two",
	mSpeech + "Done: roses, then tulips.",
	mCall + "Interrupted by user",
	"[unparseable line 31]",
	"",
	"[Claude Resuming...]",
}

const nl = "\n"

func kinds(bs []block) []string {
	var out []string
	for _, b := range bs {
		out = append(out, b.kind)
	}
	return out
}

func TestParse(t *testing.T) {
	bs := parse(madeUp, 10)
	want := []string{header, summary, summary, heading, event, gap, prompt, speech, call, result, speech, event, broken, resume}
	if got := kinds(bs); !slices.Equal(got, want) {
		t.Fatalf("kinds %v\nwant  %v", got, want)
	}
	if bs[0].line != 10 || bs[6].line != 28 {
		t.Errorf("lines %d and %d", bs[0].line, bs[6].line)
	}
	if bs[6].text != " What should I water first?"+nl+"It is dry." {
		t.Errorf("a prompt over two lines: %q", bs[6].text)
	}
	if bs[9].text != "  one"+nl+"     two" {
		t.Errorf("a result over two lines: %q", bs[9].text)
	}
	if !strings.Contains(bs[0].text, "./  1 file, 1 edit"+nl) {
		t.Errorf("a header's file rows: %q", bs[0].text)
	}
}

func findings(a, b []string) []string {
	var out []string
	for _, f := range compareBlocks(parse(a, 1), parse(b, 1), false) {
		out = append(out, f.what)
	}
	return out
}

func edit(f func(d []string) []string) []string {
	return f(append([]string(nil), madeUp...))
}

func TestCompareFindsEachKind(t *testing.T) {
	for _, c := range []struct {
		name string
		b    []string
		want []string
	}{
		{"the same", madeUp, nil},
		{"the same, spaced differently", edit(func(d []string) []string {
			d[20] = mSpeech + "Water  the roses first.   "
			d[19] = "It is dry.\r"
			return d
		}), []string{"spacing differs (prompt)", "spacing differs (speech)"}},
		{"a message missing", edit(func(d []string) []string {
			return slices.Delete(d, 24, 25)
		}), []string{"missing on B (speech)"}},
		{"a call extra", edit(func(d []string) []string {
			return slices.Insert(d, 24, mCall+"Read(beds.txt)")
		}), []string{"extra on B (call)"}},
		{"an elision on one side", edit(func(d []string) []string {
			d[21] = mCall + "Bash(cat > plan.sh <<'EOF' " + cut + " sh plan.sh) \U00002014 Run the plan"
			return d
		}), []string{"elision differs (call)"}},
		{"words that differ", edit(func(d []string) []string {
			d[18] = mPrompt + "What should I water second?"
			return d
		}), []string{"text differs (prompt)"}},
		{"an order that differs", edit(func(d []string) []string {
			d[20], d[24] = d[24], d[20]
			return d
		}), []string{"moved (speech)"}},
		{"a summary missing", edit(func(d []string) []string {
			return slices.Delete(d, 9, 13)
		}), []string{"missing on B (summary)", "structure: 2 summary blocks against 1"}},
		{"a gap missing", edit(func(d []string) []string {
			return slices.Delete(d, 15, 17)
		}), []string{"missing on B (gap)", "structure: 1 gap blocks against 0"}},
	} {
		if got := findings(madeUp, c.b); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestABlockOnOneSideSaysWhereItWouldStand(t *testing.T) {
	a := []string{mPrompt + "one", "", mSpeech + "two", "", mPrompt + "three"}
	b := []string{mPrompt + "one", "", mPrompt + "three"}
	fs := compareBlocks(parse(a, 1), parse(b, 1), false)
	if len(fs) != 1 || fs[0].what != "missing on B (speech)" || fs[0].lineA != 3 || fs[0].near != 3 {
		for _, f := range fs {
			t.Errorf("%+v", *f)
		}
	}
}

func TestAlign(t *testing.T) {
	a := []uint64{1, 2, 3, 4, 5, 6, 2, 7}
	b := []uint64{1, 3, 2, 4, 9, 6, 2, 7}
	got := align(a, b)
	for i := 1; i < len(got); i++ {
		if got[i][0] <= got[i-1][0] || got[i][1] <= got[i-1][1] {
			t.Fatalf("not in order: %v", got)
		}
	}
	for _, p := range got {
		if a[p[0]] != b[p[1]] {
			t.Fatalf("matched unequal keys: %v", got)
		}
	}
	if len(got) != 6 {
		t.Errorf("%d matched of the 6 that can be: %v", len(got), got)
	}
	// Long documents with nothing unique fall to the bounded table.
	long := make([]uint64, 3000)
	if got := align(long, long[:2000]); len(got) != 2000 {
		t.Errorf("repeated keys: %d matched", len(got))
	}
}
