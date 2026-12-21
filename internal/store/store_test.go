package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/squalor-xyz/slicer-go/internal/config"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
)

func writeText(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
		t.Fatal(err)
	}
}

func readText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// writeConfig writes the `slicer init` config with the given top-level
// members replaced.
func writeConfig(t *testing.T, root string, set map[string]jsonio.Value) {
	t.Helper()
	raw := config.Default()
	for n := range raw {
		if v, ok := set[raw[n].Key]; ok {
			raw[n].Value = v
		}
	}
	data, err := jsonio.Encode(raw)
	if err != nil {
		t.Fatal(err)
	}
	writeText(t, filepath.Join(root, ".slicer", "config.json"), string(data))
}

func row(id, status string, hasSlice bool) string {
	has := "false"
	if hasSlice {
		has = "true"
	}
	return `{"id": "` + id + `", "title": "title ` + id + `", "status": "` + status + `", "has_slice": ` + has + `}`
}

func sliceText(id, title string) string {
	return `{"id": "` + id + `", "title": "` + title + `", "boundary": "", "sections": [{"heading": "Why", "body": "because"}]}`
}

// newProject makes a project with the default config and an index holding rows.
func newProject(t *testing.T, rows ...string) string {
	t.Helper()
	root := t.TempDir()
	writeConfig(t, root, nil)
	writeIndex(t, root, 11, rows...)
	return root
}

func writeIndex(t *testing.T, root string, version int, rows ...string) {
	t.Helper()
	writeText(t, filepath.Join(root, ".slicer", "index.json"),
		`{"version": `+strconv.Itoa(version)+`, "id_prefix": "S", "id_width": 2, "next_id": 30, "items": [`+strings.Join(rows, ", ")+`]}`)
}

func load(t *testing.T, start string) *State {
	t.Helper()
	st, err := Load(start)
	if err != nil {
		t.Fatalf("Load(%s): %v", start, err)
	}
	return st
}

func resolved(t *testing.T, path string) string {
	t.Helper()
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func code(err error) string {
	var se *serr.SlicerError
	if errors.As(err, &se) {
		return se.Code
	}
	return ""
}

func get(t *testing.T, s *Slices, id string) *model.Slice {
	t.Helper()
	sl, ok, err := s.Get(id)
	if err != nil || !ok {
		t.Fatalf("Get(%s) = %v, %v, %v; want a slice", id, sl, ok, err)
	}
	return sl
}

func missing(t *testing.T, s *Slices, id string) {
	t.Helper()
	if sl, ok, err := s.Get(id); err != nil || ok {
		t.Fatalf("Get(%s) = %v, %v, %v; want missing without error", id, sl, ok, err)
	}
}

// TestStore_Resolve_MissingPathUnderSymlink_ResolvesExistingPrefix: a missing
// path resolves its existing prefix through symlinks and keeps the missing
// remainder, as Python's Path.resolve() does.
func TestStore_Resolve_MissingPathUnderSymlink_ResolvesExistingPrefix(t *testing.T) {
	base := resolved(t, t.TempDir())
	if err := os.Mkdir(filepath.Join(base, "real"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(base, "link")); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
	got, err := resolve(filepath.Join(base, "link", "missing", "deeper"))
	want := filepath.Join(base, "real", "missing", "deeper")
	if err != nil || got != want {
		t.Fatalf("resolve = %q, %v; want %q", got, err, want)
	}
}

// TestStore_Resolve_MissingPathNoSymlink_StaysAbsoluteClean: a missing path
// with no symlink stays absolute and clean; so does one whose existing prefix
// ends at a regular file, where the error is not "does not exist".
// ork:passes-on-base
func TestStore_Resolve_MissingPathNoSymlink_StaysAbsoluteClean(t *testing.T) {
	base := resolved(t, t.TempDir())
	if got, err := resolve(filepath.Join(base, "a", "..", "missing", "x")); err != nil || got != filepath.Join(base, "missing", "x") {
		t.Fatalf("resolve = %q, %v; want %q", got, err, filepath.Join(base, "missing", "x"))
	}
	writeText(t, filepath.Join(base, "file"), "x")
	under := filepath.Join(base, "file", "child")
	if got, err := resolve(under); err != nil || got != under {
		t.Fatalf("resolve = %q, %v; want %q", got, err, under)
	}
}

// TestStore_Resolve_DanglingSymlinkVariants_FollowLinkTarget: the final
// component may itself be the dangling link, an absolute target is used as it
// is, a relative target is resolved against the link's real directory, and a
// chain of dangling links is followed to its end.
func TestStore_Resolve_DanglingSymlinkVariants_FollowLinkTarget(t *testing.T) {
	base := resolved(t, t.TempDir())
	if err := os.Mkdir(filepath.Join(base, "real"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(base, "viaReal")); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
	links := map[string]string{
		"leaf": "gone",
		"abs":  filepath.Join(base, "absgone"),
	}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(base, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("second2", filepath.Join(base, "real", "second")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "chain"), filepath.Join(base, "real", "second2")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("sub", filepath.Join(base, "real", "rel")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(base, "deep", "real2"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("deep", "real2"), filepath.Join(base, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "upgone"), filepath.Join(base, "deep", "real2", "up")); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ name, path, want string }{
		{"dotdot target through a symlinked directory", filepath.Join(base, "alias", "up", "x"), filepath.Join(base, "deep", "upgone", "x")},
		{"final component", filepath.Join(base, "leaf"), filepath.Join(base, "gone")},
		{"absolute target", filepath.Join(base, "abs", "x"), filepath.Join(base, "absgone", "x")},
		{"chain", filepath.Join(base, "real", "second", "x"), filepath.Join(base, "chain", "x")},
		{"relative to real directory", filepath.Join(base, "viaReal", "rel", "x"), filepath.Join(base, "real", "sub", "x")},
		{"dotdot target", filepath.Join(base, "real", "second2"), filepath.Join(base, "chain")},
	}
	for _, c := range cases {
		if got, err := resolve(c.path); err != nil || got != c.want {
			t.Errorf("%s: resolve(%q) = %q, %v; want %q", c.name, c.path, got, err, c.want)
		}
	}
}

// TestStore_Resolve_DanglingSymlinkDotDotThroughLink_ResolvesLinkFirst: a ..
// in a dangling link's target applies to the directory the earlier components
// resolve to, not to the target text, so sub/../y with sub -> far/inner is
// far/y, as posixpath.realpath gives for Python's Path.resolve().
func TestStore_Resolve_DanglingSymlinkDotDotThroughLink_ResolvesLinkFirst(t *testing.T) {
	base := resolved(t, t.TempDir())
	if err := os.MkdirAll(filepath.Join(base, "far", "inner"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("far", "inner"), filepath.Join(base, "sub")); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
	// Join would clean the .. away, so the targets are written out.
	sep := string(filepath.Separator)
	if err := os.Symlink("sub"+sep+".."+sep+"y", filepath.Join(base, "dl")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(base+sep+"sub"+sep+".."+sep+"z", filepath.Join(base, "abs")); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ name, path, want string }{
		{"relative target", filepath.Join(base, "dl", "x"), filepath.Join(base, "far", "y", "x")},
		{"final component", filepath.Join(base, "dl"), filepath.Join(base, "far", "y")},
	}
	// Windows normalizes .. in an absolute link target lexically, as
	// ntpath.realpath does, so POSIX realpath semantics do not apply there.
	if runtime.GOOS != "windows" {
		cases = append(cases, struct{ name, path, want string }{"absolute target", filepath.Join(base, "abs", "x"), filepath.Join(base, "far", "z", "x")})
	}
	for _, c := range cases {
		if got, err := resolve(c.path); err != nil || got != c.want {
			t.Errorf("%s: resolve(%q) = %q, %v; want %q", c.name, c.path, got, err, c.want)
		}
	}
}

// TestStore_Resolve_DanglingSymlinkLoop_StaysAbsoluteClean: links that loop
// leave the path absolute and clean.
// ork:passes-on-base
func TestStore_Resolve_DanglingSymlinkLoop_StaysAbsoluteClean(t *testing.T) {
	base := resolved(t, t.TempDir())
	if err := os.Symlink("b", filepath.Join(base, "a")); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
	if err := os.Symlink("a", filepath.Join(base, "b")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("self/deeper", filepath.Join(base, "self")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(base, "a", "x"), filepath.Join(base, "self", "x")} {
		if got, err := resolve(p); err != nil || got != p {
			t.Errorf("resolve(%q) = %q, %v; want it unchanged", p, got, err)
		}
	}
}

// TestStore_Discover_WalksUp covers store.py discover: the root is the
// nearest directory, from the start upward, holding .slicer/config.json; a
// .slicer/ without config.json is passed over; Load takes the same start, as
// --root does.
func TestStore_Discover_WalksUp(t *testing.T) {
	root := newProject(t)
	nested := filepath.Join(root, "a", "b", "c")
	if err := os.MkdirAll(nested, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "a", ".slicer"), 0o777); err != nil {
		t.Fatal(err)
	}
	want := resolved(t, root)
	for _, start := range []string{root, nested, filepath.Join(root, "a")} {
		got, err := Discover(start)
		if err != nil || got != want {
			t.Fatalf("Discover(%s) = %q, %v; want %q", start, got, err, want)
		}
	}
	if st := load(t, nested); st.Root != want {
		t.Fatalf("Load(%s).Root = %q, want %q", nested, st.Root, want)
	}

	empty := t.TempDir()
	if found, err := Discover(empty); err == nil {
		t.Skipf("a project encloses the temp directory at %s", found)
	}
	_, err := Discover(empty)
	here := resolved(t, empty)
	wantMsg := "no .slicer/ found in " + here + " or any parent; run `slicer init` in the project root"
	if code(err) != "state" || err.Error() != wantMsg {
		t.Fatalf("Discover(empty) = %v (code %q); want state %q", err, code(err), wantMsg)
	}
}

// TestStore_CorruptDoneSlice_NextStillLoads: a corrupt historical body does
// not block a load or a lookup of another slice, a row-only id or an unknown
// id; only reading that body, or enumerating, reports it as corrupt.
func TestStore_CorruptDoneSlice_NextStillLoads(t *testing.T) {
	root := newProject(t, row("S01", "done", true), row("S02", "open", true), row("S03", "open", false))
	bad := filepath.Join(root, ".slicer", "slices", "done", "S01.json")
	writeText(t, bad, "{not json")
	writeText(t, filepath.Join(root, ".slicer", "slices", "S02.json"), sliceText("S02", "open one"))

	st := load(t, root)
	if got := get(t, st.Slices, "S02"); got.Title != "open one" {
		t.Fatalf("S02 title = %q", got.Title)
	}
	missing(t, st.Slices, "S03")
	missing(t, st.Slices, "S99")
	if st.Slices.loaded {
		t.Fatal("single lookups loaded every slice")
	}
	_, _, err := st.Slices.Get("S01")
	if code(err) != "corrupt" || !strings.HasPrefix(err.Error(), resolved(t, bad)+": not valid JSON: ") {
		t.Fatalf("Get(S01) = %v (code %q); want corrupt naming %s", err, code(err), bad)
	}
	if _, err := st.Slices.Keys(); code(err) != "corrupt" {
		t.Fatalf("Keys() = %v; want corrupt", err)
	}
}

// TestStore_LazySlice_LegacyBoundaryGetsMarker: lazy loading passes the
// config's boundary marker to model.SliceFromDict, so a legacy slice with no
// boundary key gets the marker paragraph as its boundary.
func TestStore_LazySlice_LegacyBoundaryGetsMarker(t *testing.T) {
	legacy := `{"id": "S01", "title": "t", "sections": [{"heading": "Why", "body": "first\n\nSTOP here: x\n\nlast"}]}`
	for _, tc := range []struct{ marker, boundary, body string }{
		{"STOP", "STOP here: x", "first\n\nlast"},
		{"**Not in this slice:**", "", "first\n\nSTOP here: x\n\nlast"},
	} {
		root := t.TempDir()
		writeConfig(t, root, map[string]jsonio.Value{"boundary": jsonio.String(tc.marker)})
		writeIndex(t, root, 11, row("S01", "open", true))
		writeText(t, filepath.Join(root, ".slicer", "slices", "S01.json"), legacy)
		sl := get(t, load(t, root).Slices, "S01")
		if sl.Boundary != tc.boundary || sl.Sections[0].Body != tc.body {
			t.Fatalf("marker %q: boundary %q, body %q; want %q, %q", tc.marker, sl.Boundary, sl.Sections[0].Body, tc.boundary, tc.body)
		}
	}
}

// TestStore_Slices_MisnamedFile covers the id/filename mismatch handling: a
// file whose id differs from its stem forces one full load, the slice is
// found under its contained id, and SliceFiles names the file it came from.
// A row-only id never forces the load.
func TestStore_Slices_MisnamedFile(t *testing.T) {
	root := newProject(t, row("S05", "open", true), row("S06", "open", true), row("S07", "open", false))
	misnamed := filepath.Join(root, ".slicer", "slices", "S05.json")
	writeText(t, misnamed, sliceText("S06", "six"))

	st := load(t, root)
	missing(t, st.Slices, "S05")
	if !st.Slices.loaded {
		t.Fatal("a stem whose file holds another id did not force a full load")
	}
	if got := get(t, st.Slices, "S06"); got.Title != "six" {
		t.Fatalf("S06 title = %q", got.Title)
	}

	st = load(t, root)
	missing(t, st.Slices, "S07")
	if st.Slices.loaded {
		t.Fatal("a row-only id forced a full load")
	}
	if got := get(t, st.Slices, "S06"); got.Title != "six" {
		t.Fatalf("S06 title = %q", got.Title)
	}
	path, ok, err := st.SliceFiles().Get("S06")
	if err != nil || !ok || path != resolved(t, misnamed) {
		t.Fatalf("SliceFiles.Get(S06) = %q, %v, %v; want %q", path, ok, err, misnamed)
	}
}

// TestStore_Slices_EnumerateFolderOrder: enumeration loads every file, open
// folder first then done and retired, each sorted by name; later writes
// append and deletes drop out.
func TestStore_Slices_EnumerateFolderOrder(t *testing.T) {
	root := newProject(t)
	dir := filepath.Join(root, ".slicer", "slices")
	writeText(t, filepath.Join(dir, "retired", "S02.json"), sliceText("S02", "r"))
	writeText(t, filepath.Join(dir, "done", "S01.json"), sliceText("S01", "d"))
	writeText(t, filepath.Join(dir, "S10.json"), sliceText("S10", "o"))
	writeText(t, filepath.Join(dir, "S03.json"), sliceText("S03", "o"))
	writeText(t, filepath.Join(dir, "notes.txt"), "ignored")

	st := load(t, root)
	st.Slices.Set("S20", &model.Slice{ID: "S20", Title: "new"})
	if ok, err := st.Slices.Delete("S03"); err != nil || !ok {
		t.Fatalf("Delete(S03) = %v, %v", ok, err)
	}
	keys, err := st.Slices.Keys()
	if want := []string{"S10", "S01", "S02", "S20"}; err != nil || !reflect.DeepEqual(keys, want) {
		t.Fatalf("Keys() = %q, %v; want %q", keys, err, want)
	}
	if n, err := st.Slices.Len(); n != 4 || err != nil {
		t.Fatalf("Len() = %d, %v", n, err)
	}
	files, err := st.SliceFiles().Keys()
	if want := []string{"S03", "S10", "S01", "S02"}; err != nil || !reflect.DeepEqual(files, want) {
		t.Fatalf("SliceFiles.Keys() = %q, %v; want %q", files, err, want)
	}
	if ok, err := st.Slices.Delete("S99"); ok || err != nil {
		t.Fatalf("Delete(S99) = %v, %v; want false, nil", ok, err)
	}
}

// TestStore_SlicePath_FolderIsStatus: the slice path follows the item's
// status; an unknown id is open; a bad id is refused; FindSliceFile looks in
// every folder and reports an unusable id as absent.
func TestStore_SlicePath_FolderIsStatus(t *testing.T) {
	root := newProject(t, row("S01", "done", true), row("S02", "retired", true), row("S03", "started", true))
	writeText(t, filepath.Join(root, ".slicer", "slices", "done", "S01.json"), sliceText("S01", "d"))
	st := load(t, root)
	dir := filepath.Join(st.Root, ".slicer", "slices")
	for id, want := range map[string]string{
		"S01": filepath.Join(dir, "done", "S01.json"),
		"S02": filepath.Join(dir, "retired", "S02.json"),
		"S03": filepath.Join(dir, "S03.json"),
		"S09": filepath.Join(dir, "S09.json"),
	} {
		if got, err := st.SlicePath(id); err != nil || got != want {
			t.Errorf("SlicePath(%s) = %q, %v; want %q", id, got, err, want)
		}
	}
	if _, err := st.SlicePath("../x"); code(err) != "bad_id" {
		t.Fatalf("SlicePath(../x) = %v; want bad_id", err)
	}
	if got := st.FindSliceFile("S01"); got != filepath.Join(dir, "done", "S01.json") {
		t.Fatalf("FindSliceFile(S01) = %q", got)
	}
	for _, id := range []string{"S02", "../slices/done/S01"} {
		if got := st.FindSliceFile(id); got != "" {
			t.Fatalf("FindSliceFile(%s) = %q, want none", id, got)
		}
	}
	if want := []string{dir, filepath.Join(dir, "done"), filepath.Join(dir, "retired")}; !reflect.DeepEqual(st.Folders(), want) {
		t.Fatalf("Folders() = %q", st.Folders())
	}
}

// TestStore_Load_IndexChecks covers load's index checks: a missing index, an
// empty prefix and a width below one; and the id scheme following the config
// only while the index has no items.
func TestStore_Load_IndexChecks(t *testing.T) {
	root := t.TempDir()
	writeConfig(t, root, map[string]jsonio.Value{"id": jsonio.Object{{Key: "prefix", Value: jsonio.String("T")}, {Key: "width", Value: jsonio.Int(3)}}})
	index := filepath.Join(resolved(t, root), ".slicer", "index.json")
	_, err := Load(root)
	if code(err) != "state" || err.Error() != index+": not found; run `slicer init` first" {
		t.Fatalf("missing index: %v (code %q)", err, code(err))
	}

	writeText(t, index, `{"version": 11, "id_prefix": "S", "id_width": 2, "next_id": 1, "items": []}`)
	if st := load(t, root); st.Index.IDPrefix != "T" || st.Index.IDWidth != 3 {
		t.Fatalf("empty index scheme = %q/%d, want T/3", st.Index.IDPrefix, st.Index.IDWidth)
	}
	writeText(t, index, `{"version": 11, "id_prefix": "S", "id_width": 2, "next_id": 1, "items": [`+row("S01", "open", false)+`]}`)
	if st := load(t, root); st.Index.IDPrefix != "S" || st.Index.IDWidth != 2 {
		t.Fatalf("index scheme with items = %q/%d, want S/2", st.Index.IDPrefix, st.Index.IDWidth)
	}

	writeText(t, index, `{"version": 11, "id_prefix": "", "items": []}`)
	if _, err := Load(root); code(err) != "config" || err.Error() != index+": id_prefix may not be empty" {
		t.Fatalf("empty prefix: %v (code %q)", err, code(err))
	}
	writeText(t, index, `{"version": 11, "id_prefix": "S", "id_width": 0, "items": []}`)
	if _, err := Load(root); code(err) != "config" || err.Error() != index+": id_width must be at least 1, not 0" {
		t.Fatalf("zero width: %v (code %q)", err, code(err))
	}
}

// TestStore_ReadIndex_ConflictHint: a corrupt index holding merge conflict
// markers gets the setup-git advice; a malformed shape names the file.
func TestStore_ReadIndex_ConflictHint(t *testing.T) {
	root := t.TempDir()
	index := filepath.Join(root, ".slicer", "index.json")
	writeText(t, index, "<<<<<<< ours\n{}\n=======\n{}\n>>>>>>> theirs\n")
	_, err := ReadIndex(root)
	if code(err) != "corrupt" || !strings.HasSuffix(err.Error(), "; it holds merge conflict markers. "+IndexConflictHint) {
		t.Fatalf("ReadIndex = %v (code %q)", err, code(err))
	}
	writeText(t, index, "{not json")
	_, err = ReadIndex(root)
	if code(err) != "corrupt" || strings.Contains(err.Error(), IndexConflictHint) {
		t.Fatalf("ReadIndex without markers = %v", err)
	}
	writeText(t, index, `{"items": [{"id": "S01"}]}`)
	_, err = ReadIndex(root)
	if code(err) != "corrupt" || !strings.HasPrefix(err.Error(), index+": not usable, a required field is missing or malformed: ") {
		t.Fatalf("ReadIndex of a bad shape = %v", err)
	}
}

// indexItemIDs returns the items array of the index file at path as written:
// every element must be a bare id, in order.
func indexItemIDs(t *testing.T, path string) []string {
	t.Helper()
	doc, err := jsonio.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range doc.(jsonio.Object) {
		if m.Key != "items" {
			continue
		}
		for _, v := range m.Value.(jsonio.Array) {
			id, ok := v.(jsonio.String)
			if !ok {
				t.Fatalf("index items holds %v, want bare ids", v)
			}
			out = append(out, string(id))
		}
	}
	return out
}

// TestSaveIndexLeavesUntouchedItemsUnwritten: after a note edit on one item,
// only that item's stored file changes; the others keep their bytes and their
// modification times, so they were not written at all.
func TestSaveIndexLeavesUntouchedItemsUnwritten(t *testing.T) {
	root := newProject(t, row("S01", "open", false), row("S02", "open", false), row("S03", "open", false))
	if err := load(t, root).SaveIndex(); err != nil {
		t.Fatal(err)
	}
	items := filepath.Join(root, ".slicer", "items")
	before := snapshot(t, items)
	if len(before) != 3 {
		t.Fatalf("items after the first save = %d files, want one per item", len(before))
	}
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for path := range before {
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	st := load(t, root)
	st.Index.Items[1].NoteRecords = []model.NoteRecord{{ID: "S02:1", Kind: "note", Text: "edited", CreatedAt: "2026-12-20T00:00:00Z"}}
	if err := st.SaveIndex(); err != nil {
		t.Fatal(err)
	}
	after := snapshot(t, items)
	if got, want := changed(before, after), []string{filepath.Join(items, "S02.json")}; !slices.Equal(got, want) {
		t.Fatalf("changed item files = %v, want %v", got, want)
	}
	for _, id := range []string{"S01", "S03"} {
		info, err := os.Stat(filepath.Join(items, id+".json"))
		if err != nil || !info.ModTime().Equal(old) {
			t.Fatalf("%s.json was written: its modification time is no longer %v (%v)", id, old, err)
		}
	}
}

// TestSaveIndexDeletesOnlyItemsItListed: an item file the index never named, as
// a merge can leave it, is not deleted by a save; an item the index named and
// the save drops is.
func TestSaveIndexDeletesOnlyItemsItListed(t *testing.T) {
	root := newProject(t, row("S01", "open", false), row("S02", "open", false))
	if err := load(t, root).SaveIndex(); err != nil {
		t.Fatal(err)
	}
	unlisted, err := ItemPath(root, "S03")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unlisted, []byte("{}"), 0o666); err != nil {
		t.Fatal(err)
	}
	st := load(t, root)
	st.Index.Items = st.Index.Items[:1]
	if err := st.SaveIndex(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(unlisted); err != nil {
		t.Fatalf("a save deleted an item file the index never named: %v", err)
	}
	dropped, err := ItemPath(root, "S02")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dropped); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the item the save dropped still has its file: %v", err)
	}
}

// TestWriteIndex_ReportsWrittenFiles: WriteIndex reports each file it wrote, the
// item files in index order and then the header, and reports nothing for a save
// that changed no bytes. An inline index is written whole, as one file. The
// first split save of an inline project writes every item file and the header.
func TestWriteIndex_ReportsWrittenFiles(t *testing.T) {
	root := newProject(t, row("S01", "open", false), row("S02", "open", false))
	index := load(t, root).Index
	got, err := WriteIndex(root, index)
	if err != nil || !slices.Equal(got, []string{".slicer/index.json"}) {
		t.Fatalf("inline save = %v, %v; want the header alone", got, err)
	}
	index.Version = model.SchemaVersion
	got, err = WriteIndex(root, index)
	if want := []string{".slicer/items/S01.json", ".slicer/items/S02.json", ".slicer/index.json"}; err != nil || !slices.Equal(got, want) {
		t.Fatalf("first split save = %v, %v; want %v", got, err, want)
	}
	index.Items[1].Status = "started"
	got, err = WriteIndex(root, index)
	if err != nil || !slices.Equal(got, []string{".slicer/items/S02.json"}) {
		t.Fatalf("save of one changed item = %v, %v; want its file alone", got, err)
	}
	got, err = WriteIndex(root, index)
	if err != nil || len(got) != 0 {
		t.Fatalf("save that changed nothing = %v, %v; want no files", got, err)
	}
}

// TestWriteIndexRefusesDuplicateIDs: one file per id means a second copy would
// overwrite the first, so the write is refused before any file changes.
func TestWriteIndexRefusesDuplicateIDs(t *testing.T) {
	root := newProject(t, row("S01", "open", false))
	before := snapshot(t, filepath.Join(root, ".slicer"))
	index := &model.Index{Version: model.SchemaVersion, IDPrefix: "S", IDWidth: 2, NextID: 3,
		Items: []model.Item{{ID: "S01", Title: "one", Status: "open"}, {ID: "S01", Title: "two", Status: "open"}}}
	if _, err := WriteIndex(root, index); code(err) != "state" {
		t.Fatalf("WriteIndex with a duplicate id = %v (code %q), want state", err, code(err))
	}
	if !reflect.DeepEqual(snapshot(t, filepath.Join(root, ".slicer")), before) {
		t.Fatal("a refused write changed files under .slicer/")
	}
}

// TestRefusedSaveWritesNothing: a duplicate id is refused before anything is
// written, whether the mutation is staged or not, so a slice queued or moved
// before the index save stays where it was.
func TestRefusedSaveWritesNothing(t *testing.T) {
	for _, name := range []string{"staged", "unstaged", "duplicate added after the save"} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t, row("S01", "open", false), row("S02", "open", false))
			src := filepath.Join(root, "from", "S01.json")
			if err := os.MkdirAll(filepath.Dir(src), 0o777); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(src, []byte("{}"), 0o666); err != nil {
				t.Fatal(err)
			}
			st := load(t, root)
			duplicate := func() { st.Index.Items = append(st.Index.Items, st.Index.Items[1]) }
			if name != "duplicate added after the save" {
				duplicate()
			}
			before := snapshot(t, filepath.Join(root, ".slicer"))
			mutate := func() error {
				if err := st.MoveSlice(src, filepath.Join(root, "to", "S01.json")); err != nil {
					return err
				}
				if err := st.SaveIndex(); err != nil {
					return err
				}
				if name == "duplicate added after the save" {
					duplicate()
				}
				return nil
			}
			var err error
			if name == "unstaged" {
				err = mutate()
			} else {
				err = st.Staged(mutate)
			}
			if code(err) != "state" {
				t.Fatalf("save with a duplicate id = %v (code %q), want state", err, code(err))
			}
			if _, statErr := os.Stat(src); statErr != nil {
				t.Fatalf("refused save moved the slice file: %v", statErr)
			}
			if !reflect.DeepEqual(snapshot(t, filepath.Join(root, ".slicer")), before) {
				t.Fatal("a refused save changed files under .slicer/")
			}
		})
	}
}

// TestReadIndexRoundTripsSplitLayout: an index saved in the split layout names
// its items by id in their order, keeps each item in its own file, and reads
// back equal with the counters.
func TestReadIndexRoundTripsSplitLayout(t *testing.T) {
	root := newProject(t, row("S02", "open", false), row("S01", "done", true))
	st := load(t, root)
	st.Index.NextID = 40
	st.Index.Catalog.NextID = 7
	if err := st.SaveIndex(); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(root, ".slicer", "index.json")
	if got := indexItemIDs(t, index); !slices.Equal(got, []string{"S02", "S01"}) {
		t.Fatalf("index items = %v, want the ids in order", got)
	}
	got, err := ReadIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != model.SchemaVersion || got.NextID != 40 || got.Catalog.NextID != 7 {
		t.Fatalf("counters = version %d, next_id %d, catalog next_id %d", got.Version, got.NextID, got.Catalog.NextID)
	}
	if !reflect.DeepEqual(got.Items, st.Index.Items) {
		t.Fatalf("items read back = %+v, want %+v", got.Items, st.Index.Items)
	}
}

// snapshot returns every file under dir with its bytes.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files[path] = readText(t, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// changed lists the files added, removed or rewritten between two snapshots.
func changed(before, after map[string]string) []string {
	var out []string
	for path, text := range after {
		if old, ok := before[path]; !ok || old != text {
			out = append(out, path)
		}
	}
	for path := range before {
		if _, ok := after[path]; !ok {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return out
}

// stagedProject has S01 open and S02 done whose slice file is still in the
// open folder, so a mutation moves it.
func stagedProject(t *testing.T) (*State, string, string) {
	t.Helper()
	root := newProject(t, row("S01", "open", true), row("S02", "done", true))
	writeIndex(t, root, 10, row("S01", "open", true), row("S02", "done", true))
	dir := filepath.Join(root, ".slicer", "slices")
	writeText(t, filepath.Join(dir, "S01.json"), sliceText("S01", "one"))
	writeText(t, filepath.Join(dir, "S02.json"), sliceText("S02", "two"))
	st := load(t, root)
	return st, filepath.Join(st.Root, ".slicer", "slices", "S02.json"), filepath.Join(st.Root, ".slicer", "slices", "done", "S02.json")
}

// mutate makes every kind of staged write: index, slice bodies, a history
// line and a move. S02's body is saved after its move, so it lands at the
// destination only when moves flush before bodies.
func mutate(t *testing.T, st *State, src, dst string) error {
	t.Helper()
	st.Index.Items[0].Title = "renamed"
	if err := st.SaveIndex(); err != nil {
		return err
	}
	if _, err := st.SaveSlice(&model.Slice{ID: "S01", Title: "edited one"}); err != nil {
		return err
	}
	if err := st.Log(model.LogEntry{When: "2026-12-04", Item: "S01", Action: "edit"}); err != nil {
		return err
	}
	if err := st.MoveSlice(src, dst); err != nil {
		return err
	}
	_, err := st.SaveSlice(&model.Slice{ID: "S02", Title: "edited two"})
	return err
}

// TestStore_Staged_DiscardsOnFailure: a staged mutation that fails, by error
// or by panic, leaves every file under .slicer/ as it was and ends the stage.
func TestStore_Staged_DiscardsOnFailure(t *testing.T) {
	st, src, dst := stagedProject(t)
	before := snapshot(t, st.Dir())
	failure := errors.New("render failed")
	err := st.Staged(func() error {
		if err := mutate(t, st, src, dst); err != nil {
			t.Fatal(err)
		}
		return failure
	})
	if err != failure {
		t.Fatalf("Staged = %v, want the block's error", err)
	}
	if diff := changed(before, snapshot(t, st.Dir())); len(diff) != 0 {
		t.Fatalf("a failed staged mutation changed disk: %q", diff)
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("the panic did not propagate")
			}
		}()
		st.Staged(func() error { st.SaveIndex(); panic("boom") })
	}()
	if diff := changed(before, snapshot(t, st.Dir())); len(diff) != 0 {
		t.Fatalf("a panicking staged mutation changed disk: %q", diff)
	}
	if err := st.BeginStage(); err != nil {
		t.Fatalf("the stage was not cleared: %v", err)
	}
	if err := st.BeginStage(); code(err) != "state" || err.Error() != "a staged mutation is already in progress" {
		t.Fatalf("nested BeginStage = %v", err)
	}
}

// TestStore_Staged_CommitsOnSuccess: a clean staged mutation flushes moves,
// then bodies, then the index stamped with the current schema, then history.
func TestStore_Staged_CommitsOnSuccess(t *testing.T) {
	st, src, dst := stagedProject(t)
	if path, _, _ := st.SliceFiles().Get("S02"); path != src {
		t.Fatalf("S02 read from %q, want %q", path, src)
	}
	if err := st.Staged(func() error { return mutate(t, st, src, dst) }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(src); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("source still there: %v", err)
	}
	if got := readText(t, dst); !strings.Contains(got, `"title": "edited two"`) {
		t.Fatalf("moved slice = %s", got)
	}
	if got := readText(t, filepath.Join(st.SlicesDir(), "S01.json")); !strings.Contains(got, `"title": "edited one"`) {
		t.Fatalf("S01 = %s", got)
	}
	index := readText(t, filepath.Join(st.Dir(), "index.json"))
	if !strings.HasPrefix(index, "{\n  \"version\": 12,") {
		t.Fatalf("index = %s", index)
	}
	if got := readText(t, filepath.Join(st.Dir(), "items", "S01.json")); !strings.Contains(got, `"title": "renamed"`) {
		t.Fatalf("S01 row = %s", got)
	}
	if got := readText(t, filepath.Join(st.Dir(), "log.jsonl")); got != `{"when": "2026-12-04", "item": "S01", "action": "edit", "from": "", "to": "", "note": ""}`+"\n" {
		t.Fatalf("log = %q", got)
	}
	if path, ok, err := st.SliceFiles().Get("S02"); err != nil || !ok || path != dst {
		t.Fatalf("SliceFiles.Get(S02) = %q, %v, %v; want %q", path, ok, err, dst)
	}
	history, err := st.History()
	if err != nil || len(history) != 1 || history[0].Action != "edit" {
		t.Fatalf("History() = %v, %v", history, err)
	}
}

// TestStore_Unstaged_WritesAtOnce: without a stage every write lands
// immediately, and a move of a vanished file is corrupt.
func TestStore_Unstaged_WritesAtOnce(t *testing.T) {
	st, src, dst := stagedProject(t)
	if err := st.MoveSlice(src, dst); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("not moved: %v", err)
	}
	if err := st.Log(model.LogEntry{When: "w", Item: "S01", Action: "a"}); err != nil {
		t.Fatal(err)
	}
	if got, err := st.History(); err != nil || len(got) != 1 {
		t.Fatalf("History() = %v, %v", got, err)
	}
	err := st.MoveSlice(src, dst)
	if code(err) != "corrupt" || !strings.HasPrefix(err.Error(), src+": slice file is gone;") {
		t.Fatalf("moving a vanished file = %v", err)
	}
}

// TestStore_Staged_TextFiles: a staged template, prompt or config.json write
// or prompt deletion is held, read back from the stage while it runs,
// discarded on failure and written on success.
func TestStore_Staged_TextFiles(t *testing.T) {
	st, _, _ := stagedProject(t)
	writeText(t, filepath.Join(st.Dir(), "templates", "row.md"), "old row\n")
	writeText(t, filepath.Join(st.Dir(), "prompts", "build-roadmap.md"), "old prompt\n")
	raw, err := st.ConfigRaw()
	if err != nil {
		t.Fatal(err)
	}
	patched := append(slices.Clone(raw), jsonio.Member{Key: "zzz", Value: jsonio.Int(1)})
	write := func() error {
		if err := st.SaveTemplate("row.md", "new row\n"); err != nil {
			return err
		}
		if err := st.SavePrompt("getting-started", "new prompt\n"); err != nil {
			return err
		}
		if err := st.DeletePrompt("build-roadmap"); err != nil {
			return err
		}
		return st.SaveConfigRaw(patched)
	}
	readsStaged := func() {
		t.Helper()
		if got, err := st.TemplateExact("row.md"); err != nil || got == nil || *got != "new row\n" {
			t.Fatalf("staged TemplateExact = %v, %v", got, err)
		}
		if got, err := st.PromptExact("getting-started"); err != nil || got == nil || *got != "new prompt\n" {
			t.Fatalf("staged PromptExact(getting-started) = %v, %v", got, err)
		}
		if got, err := st.PromptExact("build-roadmap"); err != nil || got != nil {
			t.Fatalf("staged PromptExact(build-roadmap) = %v, %v; want deleted", got, err)
		}
		if got, err := st.ConfigRaw(); err != nil || len(got) != len(patched) {
			t.Fatalf("staged ConfigRaw = %v, %v", got, err)
		}
	}
	before := snapshot(t, st.Dir())
	failure := errors.New("render failed")
	err = st.Staged(func() error {
		if err := write(); err != nil {
			t.Fatal(err)
		}
		readsStaged()
		return failure
	})
	if err != failure {
		t.Fatalf("Staged = %v, want the block's error", err)
	}
	if diff := changed(before, snapshot(t, st.Dir())); len(diff) != 0 {
		t.Fatalf("a failed staged mutation changed disk: %q", diff)
	}
	if got, err := st.TemplateExact("row.md"); err != nil || got == nil || *got != "old row\n" {
		t.Fatalf("TemplateExact after the discard = %v, %v", got, err)
	}
	if err := st.Staged(func() error {
		if err := write(); err != nil {
			return err
		}
		readsStaged()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	after := snapshot(t, st.Dir())
	want := []string{
		filepath.Join(st.Dir(), "config.json"),
		filepath.Join(st.Dir(), "prompts", "build-roadmap.md"),
		filepath.Join(st.Dir(), "prompts", "getting-started.md"),
		filepath.Join(st.Dir(), "templates", "row.md"),
	}
	if diff := changed(before, after); !reflect.DeepEqual(diff, want) {
		t.Fatalf("committed changes = %q; want %q", diff, want)
	}
	if after[want[2]] != "new prompt\n" || after[want[3]] != "new row\n" || !strings.Contains(after[want[0]], `"zzz": 1`) {
		t.Fatalf("committed files = %q", after)
	}
	if _, kept := after[want[1]]; kept {
		t.Fatal("the deleted prompt is still there")
	}
}

// TestStore_ReadExact_NotUTF8IsIO: a template or prompt that is not UTF-8 is
// code io naming the file; a missing one reads as nil.
func TestStore_ReadExact_NotUTF8IsIO(t *testing.T) {
	st, _, _ := stagedProject(t)
	path := filepath.Join(st.Dir(), "templates", "row.md")
	writeText(t, path, "bad \xff\n")
	_, err := st.TemplateExact("row.md")
	if code(err) != "io" || !strings.HasPrefix(err.Error(), path+": not valid UTF-8: ") {
		t.Fatalf("TemplateExact of non-UTF-8 = %v", err)
	}
	if got, err := ReadPromptExact(st.Root, "getting-started"); err != nil || got != nil {
		t.Fatalf("ReadPromptExact of a missing prompt = %v, %v", got, err)
	}
}

// TestStore_Staged_HistoryFailureIsIO: when the bodies and index are saved but
// the history append fails, the error says so with code io.
func TestStore_Staged_HistoryFailureIsIO(t *testing.T) {
	st, _, _ := stagedProject(t)
	if err := os.Mkdir(filepath.Join(st.Dir(), "log.jsonl"), 0o777); err != nil {
		t.Fatal(err)
	}
	err := st.Staged(func() error {
		return st.Log(model.LogEntry{When: "w", Item: "S01", Action: "a"})
	})
	if code(err) != "io" || !strings.HasPrefix(err.Error(), "saved, but history could not be written: ") {
		t.Fatalf("Staged = %v (code %q)", err, code(err))
	}
}
