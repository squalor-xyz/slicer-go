package jsonio

import (
	"math"
	"testing"
)

var (
	posInf = math.Inf(1)
	negInf = math.Inf(-1)
)

// TestEncode_RejectsWhatPythonCannotWrite asserts that Encode refuses values
// Python could not produce or write.
// ork:passes-on-base
func TestEncode_RejectsWhatPythonCannotWrite(t *testing.T) {
	for _, c := range []struct {
		name string
		v    Value
	}{
		{"invalid UTF-8 string", String("a\xffb")},
		{"UTF-8 encoded surrogate", String("\xed\xa0\x80")},
		{"invalid UTF-8 key", Object{{"\xff", Null{}}}},
		{"duplicate key", Object{{"a", Int(1)}, {"a", Int(2)}}},
		{"nil value", nil},
		{"nil array element", Array{nil}},
		{"nil member value", Object{{"a", nil}}},
		{"empty number", Number("")},
		{"bad number", Number("1.")},
		{"number with space", Number(" 1")},
	} {
		if got, err := Encode(c.v); err == nil {
			t.Errorf("%s: Encode = %q, want an error", c.name, got)
		}
	}
}

func TestEncode_NumberTextAsPythonLoadsThenDumps(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"0", "0"},
		{"-0", "0"},
		{"12345678901234567890123", "12345678901234567890123"},
		{"1.50", "1.5"},
		{"1E2", "100.0"},
		{"-0.0", "-0.0"},
		{"1e400", "Infinity"},
		{"-1e-400", "-0.0"},
	} {
		got, err := Encode(Number(c.text))
		if err != nil {
			t.Fatalf("Encode(Number(%q)): %v", c.text, err)
		}
		if string(got) != c.want+"\n" {
			t.Errorf("Encode(Number(%q)) = %q, want %q", c.text, got, c.want+"\n")
		}
	}
}
