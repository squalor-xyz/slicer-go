package pytext

import (
	"slices"
	"testing"
)

// Non-ASCII text below is spelled as UTF-8 byte escapes:
// \xc2\xa0 is U+00A0, \xc3\xa9 is U+00E9, \xe3\x80\x80 is U+3000,
// \xe2\x80\xa8 is U+2028 and \xf3\xa0\x80\x81 is U+E0001.

// Each helper matches the Python builtin it names, including the \x1c-\x1f
// separators that Python's str counts as whitespace and Go's unicode.IsSpace
// does not.
func TestPytext(t *testing.T) {
	for _, tc := range []struct {
		r    rune
		want bool
	}{
		{' ', true}, {'\t', true}, {'\n', true}, {'\v', true}, {'\f', true}, {'\r', true},
		{0x1c, true}, {0x1d, true}, {0x1e, true}, {0x1f, true},
		{0x85, true}, {0xa0, true}, {0x2028, true}, {0x3000, true},
		{0x1b, false}, {'!', false}, {'a', false}, {0x200b, false},
	} {
		if got := IsSpace(tc.r); got != tc.want {
			t.Errorf("IsSpace(%U) = %v; want %v", tc.r, got, tc.want)
		}
	}

	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{"  a b \n", "a b"},
		{"\x1ca\x1f", "a"},
		{"\x1c\x1d\x1e\x1f", ""},
		{"\xc2\xa0a\xe3\x80\x80", "a"},
		{"\x1ba\x1b", "\x1ba\x1b"},
	} {
		if got := Strip(tc.in); got != tc.want {
			t.Errorf("Strip(%q) = %q; want %q", tc.in, got, tc.want)
		}
	}

	for _, tc := range []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"   ", nil},
		{" a  b\n c ", []string{"a", "b", "c"}},
		{"a\x1cb\x1dc\x1ed\x1fe", []string{"a", "b", "c", "d", "e"}},
		{"a\x1bb", []string{"a\x1bb"}},
	} {
		if got := Fields(tc.in); !slices.Equal(got, tc.want) {
			t.Errorf("Fields(%q) = %q; want %q", tc.in, got, tc.want)
		}
	}

	for _, tc := range []struct{ in, want string }{
		{"", "''"},
		{"Why", "'Why'"},
		{"it's", `"it's"`},
		{`it's "x"`, `'it\'s "x"'`},
		{`say "x"`, `'say "x"'`},
		{`a\b`, `'a\\b'`},
		{`it's a\b`, `"it's a\\b"`},
		{"a\tb\nc\rd", `'a\tb\nc\rd'`},
		{"\x00\x1c\x7f", `'\x00\x1c\x7f'`},
		{"\xc2\xa0\xc3\xa9", "'\\xa0\xc3\xa9'"},
		{"\xe2\x80\xa8\xf3\xa0\x80\x81", "'\\" + "u2028\\" + "U000e0001'"},
	} {
		if got := Repr(tc.in); got != tc.want {
			t.Errorf("Repr(%q) = %s; want %s", tc.in, got, tc.want)
		}
	}

	for _, tc := range []struct {
		in   []string
		want string
	}{
		{nil, "[]"},
		{[]string{"todo"}, "['todo']"},
		{[]string{"a", "it's"}, `['a', "it's"]`},
	} {
		if got := ReprList(tc.in); got != tc.want {
			t.Errorf("ReprList(%q) = %s; want %s", tc.in, got, tc.want)
		}
	}

	for _, tc := range []struct{ in, want string }{
		{"", "''"},
		{"Why", "Why"},
		{"a_b@c%d+e=f:g,h.i/j-k", "a_b@c%d+e=f:g,h.i/j-k"},
		{"Failing tests", "'Failing tests'"},
		{"it's", `'it'"'"'s'`},
		{"\xc3\xa9", "'\xc3\xa9'"},
		{"a\x1cb", "'a\x1cb'"},
		{"$x", "'$x'"},
	} {
		if got := ShlexQuote(tc.in); got != tc.want {
			t.Errorf("ShlexQuote(%q) = %s; want %s", tc.in, got, tc.want)
		}
	}
}

// SplitLines is str.splitlines(): it splits at the nine boundary characters
// Python names, "\r\n" is one boundary, "" has no lines and a final boundary
// ends the last line instead of adding an empty one.
func TestSplitLines(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"a", []string{"a"}},
		{"a\n", []string{"a"}},
		{"a\n\n", []string{"a", ""}},
		{"a\r\nb\rc\nd", []string{"a", "b", "c", "d"}},
		{"a\vb\fc\x1cd\x1de\x1ef", []string{"a", "b", "c", "d", "e", "f"}},
		{"a\xc2\x85b\xe2\x80\xa8c\xe2\x80\xa9d", []string{"a", "b", "c", "d"}},
		{"a\x1fb\xc2\xa0c", []string{"a\x1fb\xc2\xa0c"}},
		{"\n", []string{""}},
	} {
		if got := SplitLines(tc.in); !slices.Equal(got, tc.want) {
			t.Errorf("SplitLines(%q) = %q; want %q", tc.in, got, tc.want)
		}
	}
}
