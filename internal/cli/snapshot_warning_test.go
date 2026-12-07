package cli

import (
	"path/filepath"
	"slices"
	"testing"
)

// The code-location check runs once for each root snapshot is given, in
// argument order and before the command: not per part, and not per project -r
// finds. A root in no project is not checked, and other commands do not run it.
func TestSnapshot_CodeWarning_OncePerRoot(t *testing.T) {
	top := topDir(t)
	projectsAt(t, top, "a", "a/nested", "b")
	dir := func(rel string) string { return filepath.Join(top, filepath.FromSlash(rel)) }
	var asked []string
	old := codeLocationWarning
	codeLocationWarning = func(root string) string {
		asked = append(asked, root)
		if root == dir("a") {
			return "warning: a is elsewhere"
		}
		return ""
	}
	t.Cleanup(func() { codeLocationWarning = old })

	for _, tc := range []struct {
		args   []string
		asked  []string
		stderr string
	}{
		{[]string{"--root", dir("b"), "--root", dir("a")}, []string{dir("b"), dir("a")},
			"slicer: warning: a is elsewhere\n"},
		{[]string{"-r", "--root", dir("a")}, []string{dir("a")}, "slicer: warning: a is elsewhere\n"},
		{[]string{"-r", "--root", top}, nil, ""},
		{[]string{"--root", dir("a"), "--root", dir("a")}, []string{dir("a"), dir("a")},
			"slicer: warning: a is elsewhere\nslicer: warning: a is elsewhere\n"},
	} {
		asked = nil
		_, _, errOut := run(t, append([]string{"snapshot", "--json"}, tc.args...)...)
		if !slices.Equal(asked, tc.asked) || errOut != tc.stderr {
			t.Errorf("%q: asked %q, stderr %q; want %q, %q", tc.args, asked, errOut, tc.asked, tc.stderr)
		}
	}
	// It comes before the command's own refusals.
	asked = nil
	expectRun(t, 2, "", "slicer: warning: a is elsewhere\nslicer: snapshot requires --json\n",
		"snapshot", "--root", dir("a"))
	asked = nil
	run(t, "list", "--root", dir("a"))
	if len(asked) != 0 {
		t.Errorf("list ran the check for %q", asked)
	}
}
