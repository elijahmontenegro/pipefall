// Package ordered decodes JSON into values that keep each object's keys in
// the order the text gives them. The renderer shows a tool call's arguments
// in the order the log holds them, which a map would lose, and writes a
// number as the log wrote it.
package ordered

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"strconv"
)

// Kind is the type of a Value.
type Kind uint8

// The kinds, Missing first so that the zero Value is a key that was not
// there.
const (
	Missing Kind = iota
	Null
	Bool
	Number
	String
	Array
	Object
)

// Value is one JSON value.
type Value struct {
	Kind Kind
	Bool bool
	// Text is a string's value, or a number's literal as written.
	Text string
	Arr  []Value
	Obj  []Member
}

// Member is one key of an object and its value.
type Member struct {
	Key   string
	Value Value
}

// Str is a string Value.
func Str(s string) Value { return Value{Kind: String, Text: s} }

// Int is a number Value holding n.
func Int(n int64) Value { return Value{Kind: Number, Text: strconv.FormatInt(n, 10)} }

// Present reports whether the value was there at all, null included.
func (v Value) Present() bool { return v.Kind != Missing }

// Get is the value of key in an object, and Missing for an absent key or a
// value that is not an object.
func (v Value) Get(key string) Value {
	if v.Kind != Object {
		return Value{}
	}
	for i := range v.Obj {
		if v.Obj[i].Key == key {
			return v.Obj[i].Value
		}
	}
	return Value{}
}

// Has reports whether an object has key.
func (v Value) Has(key string) bool { return v.Get(key).Present() }

// Str is the value when it is a string, and "" otherwise.
func (v Value) Str() string {
	if v.Kind == String {
		return v.Text
	}
	return ""
}

// Int is the value when it is a whole number that fits an int64.
func (v Value) Int() (int64, bool) {
	if v.Kind != Number {
		return 0, false
	}
	n, err := strconv.ParseInt(v.Text, 10, 64)
	return n, err == nil
}

// Set gives key the value x, in its place if the object has it and at the
// end if not.
func (v *Value) Set(key string, x Value) {
	for i := range v.Obj {
		if v.Obj[i].Key == key {
			v.Obj[i].Value = x
			return
		}
	}
	v.Obj = append(v.Obj, Member{key, x})
}

// options read what Claude Code writes, and what a hand-edited file may
// hold: a repeated key, of which the last value counts in the first place,
// and bytes that are not UTF-8, which become U+FFFD.
var options = []json.Options{
	jsontext.AllowDuplicateNames(true),
	jsontext.AllowInvalidUTF8(true),
}

// Decode reads one JSON text.
func Decode(data []byte) (Value, error) {
	var v Value
	err := json.Unmarshal(data, &v, options...)
	return v, err
}

// UnmarshalJSONFrom reads one value, keeping an object's key order.
func (v *Value) UnmarshalJSONFrom(d *jsontext.Decoder) error {
	tok, err := d.ReadToken()
	if err != nil {
		return err
	}
	switch tok.Kind() {
	case 'n':
		*v = Value{Kind: Null}
	case 't', 'f':
		*v = Value{Kind: Bool, Bool: tok.Bool()}
	case '0':
		*v = Value{Kind: Number, Text: tok.String()}
	case '"':
		*v = Value{Kind: String, Text: tok.String()}
	case '[':
		arr := []Value{}
		for d.PeekKind() != ']' {
			var x Value
			if err := x.UnmarshalJSONFrom(d); err != nil {
				return err
			}
			arr = append(arr, x)
		}
		if _, err := d.ReadToken(); err != nil {
			return err
		}
		*v = Value{Kind: Array, Arr: arr}
	case '{':
		obj := Value{Kind: Object, Obj: []Member{}}
		var index map[string]int
		for d.PeekKind() != '}' {
			name, err := d.ReadToken()
			if err != nil {
				return err
			}
			// Before the value is read, which voids the token.
			key := name.String()
			var x Value
			if err := x.UnmarshalJSONFrom(d); err != nil {
				return err
			}
			// A long object is indexed, so that repeated keys cost no
			// quadratic search.
			if index == nil && len(obj.Obj) >= 8 {
				index = make(map[string]int, 16)
				for i, m := range obj.Obj {
					index[m.Key] = i
				}
			}
			if index != nil {
				if at, ok := index[key]; ok {
					obj.Obj[at].Value = x
					continue
				}
				index[key] = len(obj.Obj)
				obj.Obj = append(obj.Obj, Member{key, x})
				continue
			}
			obj.Set(key, x)
		}
		if _, err := d.ReadToken(); err != nil {
			return err
		}
		*v = obj
	default:
		return errors.New("ordered: unexpected token")
	}
	return nil
}

// MarshalJSONTo writes the value back, keys in their order and numbers as
// written. A Missing value is written as null.
func (v Value) MarshalJSONTo(e *jsontext.Encoder) error {
	switch v.Kind {
	case Missing, Null:
		return e.WriteToken(jsontext.Null)
	case Bool:
		return e.WriteToken(jsontext.Bool(v.Bool))
	case Number:
		return e.WriteValue(jsontext.Value(v.Text))
	case String:
		return e.WriteToken(jsontext.String(v.Text))
	case Array:
		if err := e.WriteToken(jsontext.BeginArray); err != nil {
			return err
		}
		for _, x := range v.Arr {
			if err := x.MarshalJSONTo(e); err != nil {
				return err
			}
		}
		return e.WriteToken(jsontext.EndArray)
	case Object:
		if err := e.WriteToken(jsontext.BeginObject); err != nil {
			return err
		}
		for _, m := range v.Obj {
			if err := e.WriteToken(jsontext.String(m.Key)); err != nil {
				return err
			}
			if err := m.Value.MarshalJSONTo(e); err != nil {
				return err
			}
		}
		return e.WriteToken(jsontext.EndObject)
	}
	return errors.New("ordered: unknown kind")
}

// String is the value as JSON on one line, with a space after each colon
// and comma so that it reads easily, keys in their order and numbers as
// written.
func (v Value) String() string {
	b, err := json.Marshal(v, jsontext.SpaceAfterColon(true), jsontext.SpaceAfterComma(true))
	if err != nil {
		return ""
	}
	return string(b)
}

// Indented is the value as JSON with each member and element on a line of its
// own, for a value of many.
func (v Value) Indented() string {
	b, err := json.Marshal(v, jsontext.WithIndent("  "))
	if err != nil {
		return ""
	}
	return string(b)
}
