package jsonio

import (
	"reflect"
	"testing"
)

// bs is one backslash; escapes below are built with it so that the source
// shows the JSON escape text and not the character.
const bs = `\`

func TestDecode_KeepsKeyOrderAndNumberText(t *testing.T) {
	got, err := Decode([]byte(`{"b": 1, "a": [1.50, -0, 1E2, 12345678901234567890], "c": {"y": null, "x": true}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := Object{
		{"b", Number("1")},
		{"a", Array{Number("1.50"), Number("-0"), Number("1E2"), Number("12345678901234567890")}},
		{"c", Object{{"y", Null{}}, {"x", Bool(true)}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Decode = %#v\nwant %#v", got, want)
	}
}

func TestDecode_DuplicateKeyKeepsFirstPositionAndLastValue(t *testing.T) {
	got, err := Decode([]byte(`{"a": 1, "b": 2, "a": 3}`))
	if err != nil {
		t.Fatal(err)
	}
	want := Object{{"a", Number("3")}, {"b", Number("2")}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Decode = %#v, want %#v", got, want)
	}
}

func TestDecode_StringEscapes(t *testing.T) {
	input := `"` + bs + `"` + bs + bs + bs + `/` + bs + `b` + bs + `f` + bs + `n` + bs + `r` + bs + `t` +
		bs + "u00e9" + bs + "uD83D" + bs + "ude00" + `"`
	got, err := Decode([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	want := String("\"\\/\b\f\n\r\t\xc3\xa9\xf0\x9f\x98\x80")
	if got != want {
		t.Fatalf("Decode(%s) = %q, want %q", input, got, want)
	}
}

func TestDecode_NonFiniteLiterals(t *testing.T) {
	got, err := Decode([]byte(`[NaN, Infinity, -Infinity]`))
	if err != nil {
		t.Fatal(err)
	}
	arr, ok := got.(Array)
	if !ok || len(arr) != 3 {
		t.Fatalf("Decode = %#v, want three values", got)
	}
	nan, ok := arr[0].(Float)
	if !ok || nan == nan {
		t.Fatalf("NaN decoded as %#v", arr[0])
	}
	if arr[1] != Float(posInf) || arr[2] != Float(negInf) {
		t.Fatalf("infinities decoded as %#v, %#v", arr[1], arr[2])
	}
}

// TestDecode_RejectsInvalid lists inputs Python's json.loads also rejects,
// apart from the lone surrogates, which Python accepts but cannot write as
// UTF-8.
// ork:passes-on-base
func TestDecode_RejectsInvalid(t *testing.T) {
	for _, input := range []string{
		"",
		" ",
		"{",
		"[1,]",
		`{"a": 1,}`,
		`{"a" 1}`,
		`{a: 1}`,
		`{'a': 1}`,
		"01",
		"1.",
		".5",
		"-",
		"1e",
		"+1",
		"1 2",
		"nul",
		"True",
		"nan",
		"-NaN",
		`"abc`,
		"\"a\x01b\"",
		"\"a\tb\"",
		`"` + bs + `x"`,
		`"` + bs + "u12" + `"`,
		`"` + bs + "ud800" + `"`,
		`"` + bs + "udc00" + `"`,
		`"` + bs + "ud800" + bs + "u0041" + `"`,
		"\"\xff\"",
		"\xef\xbb\xbf{}",
	} {
		if v, err := Decode([]byte(input)); err == nil {
			t.Errorf("Decode(%q) = %#v, want an error", input, v)
		}
	}
}
