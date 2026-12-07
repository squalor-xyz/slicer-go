package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// discoverTree makes a project (a .slicer/config.json) at each slash path
// under a fresh resolved directory and returns that directory.
func discoverTree(t *testing.T, projects ...string) string {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range projects {
		dir := filepath.Join(top, filepath.FromSlash(rel), DirName)
		if err := os.MkdirAll(dir, 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ConfigName), []byte("{}\n"), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	return top
}

// relFound names each slot relative to top, marking a failed one with "!".
func relFound(t *testing.T, top string, found []Found) []string {
	t.Helper()
	out := []string{}
	for _, f := range found {
		rel, err := filepath.Rel(top, f.Path)
		if err != nil {
			t.Fatal(err)
		}
		rel = filepath.ToSlash(rel)
		if f.Err != nil {
			rel += "!"
		}
		out = append(out, rel)
	}
	return out
}

// Step 1: every project at or below start, start first, then by path
// component, so a/x sorts before a-b; a project nested in another counts.
func TestDiscoverAll_SortedByPathParts(t *testing.T) {
	top := discoverTree(t, "c/sub/deep", "b", "a-b", "a/x", ".")
	found, err := DiscoverAll(top)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".", "a/x", "a-b", "b", "c/sub/deep"}
	if got := relFound(t, top, found); !slices.Equal(got, want) {
		t.Fatalf("DiscoverAll = %q, want %q", got, want)
	}
}

// Step 1: dot-directories, node_modules and symlinked directories below
// start are not entered, and discovery never walks up from start.
func TestDiscoverAll_SkipsAndNeverWalksUp(t *testing.T) {
	top := discoverTree(t, ".", "keep/in", ".hidden/p", "keep/node_modules/p", "keep/.worktrees/p")
	if err := os.Symlink(filepath.Join(top, "keep", "in"), filepath.Join(top, "keep", "link")); err != nil {
		t.Logf("no symlink: %v", err)
	}
	start := filepath.Join(top, "keep")
	found, err := DiscoverAll(start)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := relFound(t, start, found), []string{"in"}; !slices.Equal(got, want) {
		t.Fatalf("DiscoverAll = %q, want %q", got, want)
	}
	// A start named like a skipped directory is still searched.
	hidden := filepath.Join(top, ".hidden")
	if found, err = DiscoverAll(hidden); err != nil {
		t.Fatal(err)
	}
	if got, want := relFound(t, hidden, found), []string{"p"}; !slices.Equal(got, want) {
		t.Fatalf("DiscoverAll(.hidden) = %q, want %q", got, want)
	}
}

// Step 1: a start that is missing or a file holds nothing.
func TestDiscoverAll_MissingOrFileStart(t *testing.T) {
	top := discoverTree(t)
	file := filepath.Join(top, "file")
	if err := os.WriteFile(file, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	for _, start := range []string{filepath.Join(top, "missing"), file} {
		found, err := DiscoverAll(start)
		if err != nil || len(found) != 0 {
			t.Errorf("DiscoverAll(%s) = %v, %v; want nothing", start, found, err)
		}
	}
}

// Step 1: a directory that cannot be listed or examined may hold a project,
// so it is reported with its error, in the same order.
func TestDiscoverAll_UnreadableReported(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs permissions that deny a listing")
	}
	top := discoverTree(t, "a", "b", "b/under", "z")
	for _, rel := range []string{"b/.slicer", "locked"} {
		dir := filepath.Join(top, filepath.FromSlash(rel))
		if err := os.MkdirAll(dir, 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(dir, 0o777) })
	}
	found, err := DiscoverAll(top)
	if err != nil {
		t.Fatal(err)
	}
	// b's config cannot be examined, yet the walk still finds b/under.
	want := []string{"a", "b!", "b/under", "locked!", "z"}
	if got := relFound(t, top, found); !slices.Equal(got, want) {
		t.Fatalf("DiscoverAll = %q, want %q", got, want)
	}
	for _, f := range found {
		if f.Err != nil && !errors.Is(f.Err, fs.ErrPermission) {
			t.Errorf("%s: error %v, want permission", f.Path, f.Err)
		}
	}
}
