package render

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestUnified_MatchesDifflib: the diff of a file on disk against its expected
// text has difflib.unified_diff's headers, hunk ranges and three lines of
// context, and is empty when the two are equal.
func TestUnified_MatchesDifflib(t *testing.T) {
	root := t.TempDir()
	lines := func(change string) []byte {
		var b strings.Builder
		for n := 1; n <= 20; n++ {
			if fmt.Sprint(n) == change {
				fmt.Fprintf(&b, "changed %d\n", n)
			} else {
				fmt.Fprintf(&b, "line %d\n", n)
			}
		}
		return []byte(b.String())
	}
	if err := os.WriteFile(filepath.Join(root, "f.md"), lines(""), 0o666); err != nil {
		t.Fatal(err)
	}
	got, err := Unified(map[string][]byte{"f.md": lines("10")}, root, "f.md", 30)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"--- f.md (on disk)", "+++ f.md (expected)", "@@ -7,7 +7,7 @@",
		" line 7", " line 8", " line 9", "-line 10", "+changed 10", " line 11", " line 12", " line 13",
	}, "\n")
	if got != want {
		t.Errorf("diff:\n%s\nwant:\n%s", got, want)
	}
	if same, _ := Unified(map[string][]byte{"f.md": lines("")}, root, "f.md", 30); same != "" {
		t.Errorf("equal files diff = %q; want empty", same)
	}

	// A missing file diffs as the empty file; the output is cut at limit lines.
	missing, _ := Unified(map[string][]byte{"new.md": []byte("x\ny\n")}, root, "new.md", 30)
	if want := "--- new.md (on disk)\n+++ new.md (expected)\n@@ -0,0 +1,2 @@\n+x\n+y"; missing != want {
		t.Errorf("missing file diff = %q; want %q", missing, want)
	}
	cut, _ := Unified(map[string][]byte{"new.md": []byte("x\ny\n")}, root, "new.md", 4)
	if want := "--- new.md (on disk)\n+++ new.md (expected)\n@@ -0,0 +1,2 @@\n+x"; cut != want {
		t.Errorf("cut diff = %q; want %q", cut, want)
	}
}

// TestUnified_TwoChanges: two changes far apart make two hunks; changes within
// six lines of each other share one.
func TestUnified_TwoChanges(t *testing.T) {
	a := make([]string, 30)
	for n := range a {
		a[n] = fmt.Sprint("l", n)
	}
	b := slices.Clone(a)
	b[2], b[25] = "X", "Y"
	got := unifiedDiff(a, b, "a", "b", 3)
	hunks := 0
	for _, line := range got {
		if strings.HasPrefix(line, "@@") {
			hunks++
		}
	}
	if hunks != 2 {
		t.Errorf("hunks = %d; want 2:\n%s", hunks, strings.Join(got, "\n"))
	}
	b = slices.Clone(a)
	b[2], b[8] = "X", "Y"
	got = unifiedDiff(a, b, "a", "b", 3)
	if want := "@@ -1,12 +1,12 @@"; got[2] != want {
		t.Errorf("hunk header = %q; want %q", got[2], want)
	}
}

// TestSplitLines: Python's str.splitlines breaks, with no trailing empty line.
func TestSplitLines(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []string
	}{
		{"a\nb\n", []string{"a", "b"}},
		{"a\r\nb\rc\x0bd\x0ce f", []string{"a", "b", "c", "d", "e", "f"}},
		{"\n\n", []string{"", ""}},
		{"", nil},
	} {
		if got := splitLines(c.in); !slices.Equal(got, c.want) {
			t.Errorf("splitLines(%q) = %q; want %q", c.in, got, c.want)
		}
	}
}
