package ai

import "testing"

// wrapFill is Python's textwrap.fill with break_long_words=False and
// break_on_hyphens=False.
func TestWrapFill(t *testing.T) {
	for _, c := range []struct {
		name, in string
		width    int
		want     string
	}{
		{"greedy", "one two three four", 9, "one two\nthree\nfour"},
		{"fits", "one two", 80, "one two"},
		{"runs of spaces stay, newlines become spaces", "a  b\nc", 80, "a  b c"},
		{"long word on its own line", "ab verylongword cd", 5, "ab\nverylongword\ncd"},
		{"hyphens do not break", "a well-known-thing b", 8, "a\nwell-known-thing\nb"},
		{"trailing whitespace dropped", "tail\n\n", 80, "tail"},
		{"leading whitespace of a later line dropped", "aaaa  bbbb", 4, "aaaa\nbbbb"},
		{"empty", "", 10, ""},
	} {
		if got := wrapFill(c.in, c.width); got != c.want {
			t.Errorf("%s: wrapFill(%q, %d) = %q; want %q", c.name, c.in, c.width, got, c.want)
		}
	}
}

// width counts characters, not bytes.
func TestWrapFill_CountsRunes(t *testing.T) {
	if got, want := wrapFill("ééé ééé", 7), "ééé ééé"; got != want {
		t.Errorf("wrapFill = %q; want %q", got, want)
	}
}

// fill never breaks a space inside a backticked span.
func TestFill_KeepsBacktickSpansWhole(t *testing.T) {
	if got, want := fill("x `a b c` y", 5), "x\n`a b c`\ny"; got != want {
		t.Errorf("fill = %q; want %q", got, want)
	}
	if got, want := fill("see `slicer note ID` now and then", 88), "see `slicer note ID` now and then"; got != want {
		t.Errorf("fill = %q; want %q", got, want)
	}
}
