package ordered

import (
	"strings"
	"testing"
)

func TestKeysKeepTheirOrder(t *testing.T) {
	v, err := Decode([]byte(`{"z": 1, "a": {"y": 2, "b": [3, "x"]}, "m": null}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := v.String(), `{"z": 1, "a": {"y": 2, "b": [3, "x"]}, "m": null}`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if got, want := v.Indented(), "{\n  \"z\": 1,\n  \"a\": {\n    \"y\": 2,\n    \"b\": [\n      3,\n      \"x\"\n    ]\n  },\n  \"m\": null\n}"; got != want {
		t.Errorf("over several lines: got %s, want %s", got, want)
	}
	if !v.Get("a").Has("b") || !v.Has("m") || v.Get("m").Kind != Null || v.Get("gone").Present() {
		t.Error("Get and Has read the object wrongly")
	}
}

func TestNumbersAsWritten(t *testing.T) {
	in := `[1, -0, 2.50, 1e5, 1E+2, 0.1, 123456789012345678901234567890, 1e400]`
	v, err := Decode([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if got := v.String(); got != in {
		t.Errorf("got %s, want %s", got, in)
	}
	if n, ok := v.Arr[0].Int(); !ok || n != 1 {
		t.Errorf("Int() = %d, %v", n, ok)
	}
	if _, ok := v.Arr[2].Int(); ok {
		t.Error("2.50 read as a whole number")
	}
}

func TestRepeatedKeysTakeTheLastValueInTheFirstPlace(t *testing.T) {
	for _, in := range []string{
		`{"a": 1, "b": 2, "a": 3}`,
		`{"a": 1, "k1": 0, "k2": 0, "k3": 0, "k4": 0, "k5": 0, "k6": 0, "k7": 0, "k8": 0, "b": 2, "a": 3}`,
	} {
		v, err := Decode([]byte(in))
		if err != nil {
			t.Fatal(err)
		}
		if v.Obj[0].Key != "a" || v.Get("a").Text != "3" || strings.Count(v.String(), `"a"`) != 1 {
			t.Errorf("%s gave %s", in, v)
		}
	}
}

func TestStringsReadAndWritten(t *testing.T) {
	esc := `\` + "u"
	v, err := Decode([]byte(`{"s": "caf` + esc + `00e9 <&> \"q\" \\ \n\t", "bad": "a` + "\xff" + `b", "lone": "` + esc + `d83d"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := v.Get("s").Str(); got != "caf\U000000e9 <&> \"q\" \\ \n\t" {
		t.Errorf("s = %q", got)
	}
	if got := v.Get("bad").Str(); got != "a\U0000FFFDb" {
		t.Errorf("a byte that is not UTF-8 became %q", got)
	}
	if got := v.Get("lone").Str(); got != "\U0000FFFD" {
		t.Errorf("a lone surrogate became %q", got)
	}
	// Written back: nothing escaped that need not be, so it reads as text.
	if got := Str("caf\U000000e9 <&> \"q\"\n").String(); got != `"caf`+"\U000000e9"+` <&> \"q\"\n"` {
		t.Errorf("written as %s", got)
	}
}

func TestSet(t *testing.T) {
	v := Value{Kind: Object}
	v.Set("a", Int(1))
	v.Set("b", Str("x"))
	v.Set("a", Int(2))
	if got := v.String(); got != `{"a": 2, "b": "x"}` {
		t.Errorf("got %s", got)
	}
}

func TestRefusesWhatIsNotJSON(t *testing.T) {
	for _, in := range []string{`{"a": 1,}`, `[1, 2`, `NaN`, `01`, `"\x"`, ``} {
		if _, err := Decode([]byte(in)); err == nil {
			t.Errorf("Decode(%q) accepted it", in)
		}
	}
}
