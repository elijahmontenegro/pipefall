package text

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

func TestCutsCountRunes(t *testing.T) {
	s := "a\U000000e9\U00004e2d\U0001F600z" // one, two, three and four bytes
	if Len(s) != 5 {
		t.Errorf("Len = %d", Len(s))
	}
	for n, want := range []string{"", "a", "a\U000000e9", "a\U000000e9\U00004e2d", "a\U000000e9\U00004e2d\U0001F600", s, s} {
		if got := Head(s, n); got != want {
			t.Errorf("Head(%d) = %q, want %q", n, got, want)
		}
	}
	for n, want := range []string{"", "z", "\U0001F600z", "\U00004e2d\U0001F600z", "\U000000e9\U00004e2d\U0001F600z", s, s} {
		if got := Tail(s, n); got != want {
			t.Errorf("Tail(%d) = %q, want %q", n, got, want)
		}
	}
	if Head(s, -1) != "" || Tail(s, -1) != "" {
		t.Error("a negative count cuts something")
	}
}

func TestLines(t *testing.T) {
	for in, want := range map[string][]string{
		"":                nil,
		"a":               {"a"},
		"a\n":             {"a"},
		"a\r\nb\nc":       {"a", "b", "c"},
		"\n":              {""},
		"a\n\nb\r\n":      {"a", "", "b"},
		"a\rb":            {"a", "b"},
		"a\r":             {"a"},
		"a\r\r\nb":        {"a", "", "b"},
		"\r\n\n":          {"", ""},
		"x\U00002028y\fz": {"x\U00002028y\fz"},
	} {
		if got := Lines(in); !slices.Equal(got, want) {
			t.Errorf("Lines(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCommas(t *testing.T) {
	for n, want := range map[int64]string{
		0: "0", 7: "7", 999: "999", 1000: "1,000", -1000: "-1,000", 123456: "123,456",
		1234567: "1,234,567", -9223372036854775808: "-9,223,372,036,854,775,808",
	} {
		if got := Commas(n); got != want {
			t.Errorf("Commas(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestEachLine(t *testing.T) {
	long := strings.Repeat("x", 3<<20) // past the reader's buffer
	in := "one\r\ntwo\n\n" + long + "\nlast"
	want := []string{"one", "two", "", long, "last"}
	var lines []string
	err := EachLine(bytes.NewReader([]byte(in)), func(line []byte, n int) error {
		if n != len(lines)+1 {
			t.Errorf("line numbered %d after %d", n, len(lines))
		}
		lines = append(lines, string(line))
		return nil
	})
	if err != nil || !slices.Equal(lines, want) {
		t.Errorf("%d lines, %v", len(lines), err)
	}
	var got []string
	err = EachLine(iotest.OneByteReader(strings.NewReader("a\r\nb\n")), func(line []byte, n int) error {
		got = append(got, string(line))
		return nil
	})
	if err != nil || !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("a byte at a time: %q, %v", got, err)
	}
	count := 0
	err = EachLine(strings.NewReader("a\nb\nc\n"), func([]byte, int) error {
		count++
		if count == 2 {
			return ErrStop
		}
		return nil
	})
	if err != nil || count != 2 {
		t.Errorf("ErrStop: %d lines, %v", count, err)
	}
	boom := errors.New("boom")
	if err := EachLine(strings.NewReader("a\n"), func([]byte, int) error { return boom }); err != boom {
		t.Errorf("fn's error: %v", err)
	}
}

func TestAgo(t *testing.T) {
	for d, want := range map[time.Duration]string{
		-time.Minute: "just now", 900 * time.Millisecond: "just now", time.Second: "1 second ago", 26 * time.Second: "26 seconds ago",
		time.Minute: "1 minute ago", 59*time.Minute + 59*time.Second: "59 minutes ago", 3*time.Hour + time.Minute: "3 hours ago",
		25 * time.Hour: "1 day ago", 9 * 24 * time.Hour: "9 days ago",
	} {
		if got := Ago(d); got != want {
			t.Errorf("%s: %q, not %q", d, got, want)
		}
	}
}
