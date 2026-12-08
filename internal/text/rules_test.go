package text

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// samples are strings with the characters the rules here treat specially.
var samples = []string{
	"",
	"plain words",
	"a\nb\r\nc\rd",
	"\n",
	"ends\n",
	"tab\tquote\"backslash\\slash/",
	"\x00\x01\x1f\x7f controls",
	"\v\f\x1c\x1d\x1e\x1f\U00000085 separators",
	"line\U00002028para\U00002029end",
	"\U000000E9, \U00006F22\U00005B57, \U000000A0, \U00003000, \U0000FEFF",
	"\U0001F600 and \U0001F9D1\U0000200D\U0001F4BB beyond the plane",
	"<html> & 'quotes'",
	"  padded \t\n",
}

// escaped is JSON's escape of UTF-16 units, as text: escaped("00e9") is a
// backslash, a u and 00e9.
func escaped(units ...string) string {
	var b strings.Builder
	for _, unit := range units {
		b.WriteString(`\` + "u" + unit)
	}
	return b.String()
}

func TestSplitLinesKeepsEveryCharacter(t *testing.T) {
	for _, s := range samples {
		if got := strings.Join(SplitLines(s, true), ""); got != s {
			t.Errorf("SplitLines(%q, true) joined is %q", s, got)
		}
	}
	if got := SplitLines("a\r\nb\rc\nd\U00000085e\U00002028f", false); !slices.Equal(got, []string{"a", "b", "c", "d", "e", "f"}) {
		t.Errorf("SplitLines: %q", got)
	}
	if got := SplitLines("\n\n", false); !slices.Equal(got, []string{"", ""}) {
		t.Errorf("SplitLines of two line ends: %q", got)
	}
	if got := SplitLines("", false); len(got) != 0 {
		t.Errorf("SplitLines of nothing: %q", got)
	}
}

func TestNewlinesBecomeLineFeeds(t *testing.T) {
	if got := Newlines("a\r\nb\rc\n\r\n"); got != "a\nb\nc\n\n" {
		t.Errorf("Newlines: %q", got)
	}
	path := filepath.Join(t.TempDir(), "text.md")
	os.WriteFile(path, []byte("one\r\ntwo\r"), 0o644)
	if got, err := ReadFile(path); err != nil || got != "one\ntwo\n" {
		t.Errorf("ReadFile: %q, %v", got, err)
	}
	os.WriteFile(path, []byte("not \xff UTF-8"), 0o644)
	if _, err := ReadFile(path); err == nil {
		t.Error("ReadFile took bytes that are not UTF-8")
	}
}

func TestParseIntTakesSignsDigitsAndUnderscores(t *testing.T) {
	for s, want := range map[string]int{"3": 3, " 5 ": 5, "+7": 7, "-2": -2, "1_0": 10, "007": 7} {
		if got, ok := ParseInt(s); !ok || got != want {
			t.Errorf("ParseInt(%q) = %d, %v", s, got, ok)
		}
	}
	for _, s := range []string{"", "x", "1.5", "_1", "1_", "1__0", "+", "0x10", "99999999999999999999"} {
		if _, ok := ParseInt(s); ok {
			t.Errorf("ParseInt(%q) took it", s)
		}
	}
}

func TestQuoteJSONEscapesAllButPrintableASCII(t *testing.T) {
	for s, want := range map[string]string{
		"a\"b\\c\n\t":                    `"a\"b\\c\n\t"`,
		"\U000000E9":                     `"` + escaped("00e9") + `"`,
		"\U0001F600":                     `"` + escaped("d83d", "de00") + `"`,
		"\x7f\x00":                       `"` + escaped("007f", "0000") + `"`,
		"<&>'/":                          `"<&>'/"`,
		"\U00002028\U0000FEFF":           `"` + escaped("2028", "feff") + `"`,
		"\b\f\r":                         `"\b\f\r"`,
		"\U00006F22\U00005B57 and words": `"` + escaped("6f22", "5b57") + ` and words"`,
	} {
		if got := QuoteJSON(s); got != want {
			t.Errorf("QuoteJSON(%q) = %s, want %s", s, got, want)
		}
	}
	for _, s := range samples {
		var back string
		if err := json.Unmarshal([]byte(QuoteJSON(s)), &back); err != nil || back != s {
			t.Errorf("QuoteJSON(%q) does not read back: %v", s, err)
		}
	}
}

func TestTrimSpaceTakesEveryWhiteSpace(t *testing.T) {
	for s, want := range map[string]string{
		"  padded \t\n": "padded",
		"\v\f\x1c\x1d\x1e\x1f\U00000085 inner  words \U00003000": "inner  words",
		"\U000000A0no-break\U000000A0":                           "no-break",
		"\U0000200Bzero width\U0000200B":                         "\U0000200Bzero width\U0000200B",
		"\U0000FEFFmark":                                         "\U0000FEFFmark",
	} {
		if got := TrimSpace(s); got != want {
			t.Errorf("TrimSpace(%q) = %q, want %q", s, got, want)
		}
	}
}
