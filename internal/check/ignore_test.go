package check

import (
	"path/filepath"
	"testing"
)

// TestIgnoredByRoot: the root .gitignore ignores a path by a plain name at any
// depth, by a trailing slash for a directory component, by a leading slash
// anchored at the root and by * within one segment; blank lines, comments and
// negations are skipped, so a negated name stays ignored by another pattern.
func TestIgnoredByRoot(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".gitignore"), "# comment\n\n.cache\nout/\n/slicer\n*.out\n!keep.out\ndocs/gen/\n")
	for _, c := range []struct {
		rel  string
		want bool
	}{
		{".cache/a.out", true},
		{"x/.cache/a.out", true},
		{"out/a", true},
		{"out", false},
		{"out/", true},
		{"slicer", true},
		{"x/slicer", false},
		{"a/b.out", true},
		{"a/b.txt", false},
		{"keep.out", true},
		{"docs/gen/x.md", true},
		{"docs/gen", false},
	} {
		if got := ignoredByRoot(root, c.rel); got != c.want {
			t.Errorf("ignoredByRoot(%q) = %v; want %v", c.rel, got, c.want)
		}
	}
	if got := ignoredByRoot(t.TempDir(), ".cache/a.out"); got {
		t.Errorf("ignoredByRoot with no .gitignore = true; want false")
	}
}
