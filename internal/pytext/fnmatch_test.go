package pytext

import "testing"

// TestFnMatch: Python's fnmatchcase. A star crosses slashes and newlines, a
// set takes ranges and a leading ! negates, an unclosed [ is a literal, and
// characters a regular expression reads specially match as themselves.
func TestFnMatch(t *testing.T) {
	for _, c := range []struct {
		name, pat string
		want      bool
	}{
		{"test_a.py", "test*.py", true},
		{"test_a.pyc", "test*.py", false},
		{"Test_a.py", "test*.py", false},
		{"a/b/c", "a*c", true},
		{"a\nb", "a*b", true},
		{"a\nb", "a?b", true},
		{"ab", "a?b", false},
		{"test_one", "*one*", true},
		{"b", "[a-c]", true},
		{"d", "[a-c]", false},
		{"d", "[!a-c]", true},
		{"b", "[!a-c]", false},
		{"-", "[a-]", true},
		{"a", "[a-]", true},
		{"b", "[a-]", false},
		{"]", "[]]", true},
		{"a", "[]]", false},
		{"[!]", "[!]", true}, // the ] right after [! is a member, so the set never closes
		{"!", "[!]", false},
		{"x", "[!]]", true},
		{"]", "[!]]", false},
		{"[", "[", true},
		{"[x", "[x", true},
		{"a[", "a[", true},
		{"^", "[^a]", true},
		{"a", "[^a]", true},
		{"b", "[^a]", false},
		{"[", "[[]", true},
		{"a.b", "a.b", true},
		{"axb", "a.b", false},
		{"(x)", "(x)", true},
		{"a+b", "a+b", true},
		{"a|b", "[a|]b", true},
		{"&", "[&]", true},
		{`\`, `[\]`, true},
		{"b", "[c-a]", false},
		{"a", "[a-a]", true}, // a range of one character is kept, not merged away
		{"a", "[c-aa]", true},
		{"", "*", true},
		{"", "?", false},
		{"é", "?", true},
		{"a", "[:alpha:]", true},
		{"1", "[[:alpha:]]", false},
	} {
		if got := FnMatch(c.name, c.pat); got != c.want {
			t.Errorf("FnMatch(%q, %q) = %v, want %v", c.name, c.pat, got, c.want)
		}
	}
}
