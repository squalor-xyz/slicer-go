package snapshot

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
)

// Python's revision is the first 12 hex digits of the sha256 of the indented
// JSON with its newline: here of "[]\n".
func TestRevision_HashOfIndentedJSON(t *testing.T) {
	got, err := Revision(jsonio.Array{})
	if err != nil || got != "37517e5f3dc6" {
		t.Fatalf("Revision([]) = %q, %v; want 37517e5f3dc6", got, err)
	}
}

var fingerprinted = []string{"items", "goals", "status", "deps"}

// inputs is a project's files that a fingerprint may read, and one it may not.
func inputs(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	stamp := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, rel := range []string{"config.json", "index.json", "slices/S01.json", "slices/done/S02.json", "render/ROADMAP.md"} {
		write(t, root, rel, "{}\n", stamp)
	}
	return root
}

// write sets .slicer/rel to data with the modification time stamp.
func write(t *testing.T, root, rel, data string, stamp time.Time) {
	t.Helper()
	path := filepath.Join(root, ".slicer", filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
}

func prints(root, version string) map[string]string {
	out := map[string]string{}
	for _, name := range Parts {
		if print, ok := Fingerprint(root, version, name); ok {
			out[name] = print
		}
	}
	return out
}

// moved lists the parts whose fingerprint differs between a and b.
func moved(a, b map[string]string) []string {
	names := []string{}
	for _, name := range fingerprinted {
		if a[name] != b[name] {
			names = append(names, name)
		}
	}
	return names
}

// A fingerprint moves with the version, the part and each file the part
// reads; runs and health have none.
func TestFingerprint_Inputs(t *testing.T) {
	root := inputs(t)
	base := prints(root, "1")
	if len(base) != len(fingerprinted) {
		t.Fatalf("fingerprints %v, want exactly %v", base, fingerprinted)
	}
	seen := map[string]bool{}
	for name, print := range base {
		if len(print) != 12 || seen[print] {
			t.Errorf("%s: fingerprint %q is not 12 digits of its own", name, print)
		}
		seen[print] = true
	}
	if got := moved(base, prints(root, "2")); !slices.Equal(got, fingerprinted) {
		t.Errorf("another version moved %q", got)
	}
	later := time.Date(2026, 1, 2, 3, 4, 6, 0, time.UTC)
	same := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, tc := range []struct {
		what, rel, data string
		stamp           time.Time
		want            []string
	}{
		{"index time", "index.json", "{}\n", later, fingerprinted},
		{"config size", "config.json", "{ }\n", same, fingerprinted},
		{"item file", "items/S01.json", "{ }\n", same, []string{"items", "status", "deps"}},
		{"slice", "slices/S01.json", "{ }\n", same, []string{"items", "status"}},
		{"nested slice", "slices/done/S02.json", "{ }\n", same, []string{"items", "status"}},
		{"new slice", "slices/S03.json", "{}\n", same, []string{"items", "status"}},
		{"render", "render/ROADMAP.md", "{ }\n", later, []string{}},
	} {
		root := inputs(t)
		before := prints(root, "1")
		write(t, root, tc.rel, tc.data, tc.stamp)
		if got := moved(before, prints(root, "1")); !slices.Equal(got, tc.want) {
			t.Errorf("%s: moved %q, want %q", tc.what, got, tc.want)
		}
	}
}

// link makes name a symlink to target, skipping where none can be made.
func link(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
}

// A slices directory that is itself a link is listed, as Python's os.walk
// lists a linked top: the load reads its files, so they are inputs.
func TestFingerprint_LinkedSlicesDir(t *testing.T) {
	root := inputs(t)
	slicesDir := filepath.Join(root, ".slicer", "slices")
	target := filepath.Join(t.TempDir(), "slices")
	if err := os.Rename(slicesDir, target); err != nil {
		t.Fatal(err)
	}
	link(t, target, slicesDir)
	same := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, rel := range []string{"slices/S01.json", "slices/done/S02.json"} {
		before := prints(root, "1")
		write(t, root, rel, "{ }\n", same)
		if got := moved(before, prints(root, "1")); !slices.Equal(got, []string{"items", "status"}) {
			t.Errorf("%s through the link: moved %q, want items and status", rel, got)
		}
	}
	// A link that leads nowhere lists nothing, and the parts keep a
	// fingerprint.
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}
	if got := prints(root, "1"); len(got) != len(fingerprinted) {
		t.Errorf("dangling slices link: fingerprints %v, want %q", got, fingerprinted)
	}
}

// A link to a directory below the slices directory is not entered, as in
// Python, and is not an input itself.
//
// ork:passes-on-base
func TestFingerprint_LinkedDirBelowSlices(t *testing.T) {
	root := inputs(t)
	target := filepath.Join(t.TempDir(), "other")
	same := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	later := time.Date(2026, 1, 2, 3, 4, 6, 0, time.UTC)
	write(t, target, "S09.json", "{}\n", same)
	target = filepath.Join(target, ".slicer")
	link(t, target, filepath.Join(root, ".slicer", "slices", "linked"))
	before := prints(root, "1")
	if len(before) != len(fingerprinted) {
		t.Fatalf("fingerprints %v, want %q", before, fingerprinted)
	}
	if err := os.WriteFile(filepath.Join(target, "S09.json"), []byte("{ }\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	if got := moved(before, prints(root, "1")); len(got) != 0 {
		t.Errorf("a file behind the link moved %q", got)
	}
	if err := os.Chtimes(target, later, later); err != nil {
		t.Fatal(err)
	}
	if got := moved(before, prints(root, "1")); len(got) != 0 {
		t.Errorf("the linked directory's time moved %q", got)
	}
}

// A file replaced by another of the same size and time moves the fingerprint,
// and a missing input leaves the part with none.
func TestFingerprint_ReplacedAndMissing(t *testing.T) {
	root := inputs(t)
	before := prints(root, "1")
	if runtime.GOOS != "windows" {
		stamp := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
		write(t, root, "new.json", "{}\n", stamp)
		if err := os.Rename(filepath.Join(root, ".slicer", "new.json"), filepath.Join(root, ".slicer", "index.json")); err != nil {
			t.Fatal(err)
		}
		if got := moved(before, prints(root, "1")); !slices.Equal(got, fingerprinted) {
			t.Errorf("replaced index moved %q", got)
		}
	}
	if err := os.Remove(filepath.Join(root, ".slicer", "index.json")); err != nil {
		t.Fatal(err)
	}
	if got := prints(root, "1"); len(got) != 0 {
		t.Errorf("fingerprints without an index: %v", got)
	}
}

// What a reply holds: each error-free project's revisions and fingerprints
// that are strings; anything not shaped like a reply's holds nothing.
func TestHeldBy_Shapes(t *testing.T) {
	reply, err := jsonio.Decode([]byte(`{"projects": [
		7,
		{"root": "/e", "error": {"code": "io"}, "parts": {"goals": {"revision": "r"}}},
		{"root": 7, "parts": {"goals": {"revision": "r"}}},
		{"root": "/list", "parts": []},
		{"root": "/p", "error": null, "parts": {
			"goals": {"revision": "r1", "fingerprint": "f1"},
			"deps": {"revision": 2, "fingerprint": null},
			"items": "r3"}}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	held, ok := HeldBy(reply)
	if !ok || len(held) != 1 {
		t.Fatalf("HeldBy = %v, %v; want only /p", held, ok)
	}
	p := held["/p"]
	if len(p.Revisions) != 1 || p.Revisions["goals"] != "r1" || len(p.Fingerprints) != 1 || p.Fingerprints["goals"] != "f1" {
		t.Errorf("/p holds %v", p)
	}
	for _, text := range []string{`[]`, `{}`, `{"projects": {}}`, `null`} {
		v, err := jsonio.Decode([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := HeldBy(v); ok {
			t.Errorf("HeldBy(%s) is a reply", text)
		}
	}
}
