package ops

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// The expected text in these tests is what Python ops.changelog_* gives for the
// same project (tests/test_changelog.py has the cases).

const (
	baseChangelog  = "# Changelog\n\nNotes.\n\n## [Unreleased]\n\n## [1.0.0] - 2026-01-01\n\n### Added\n\n- first (s01)\n"
	mixedChangelog = "# Changelog\n\n## [Unreleased]\n\n### Added\n\n- First added (s01)\n\n- Second added,\n" +
		"  over two lines (s02)\n- Joined added, no id\n\n### Fixed\n\n- Fixed it (s03)\n- Fixed unnamed too\n\n" +
		"## [1.0.0] - 2026-01-01\n"
	categoriesOn = `{"changelog_path": "CHANGELOG.md", "changelog_categories": ["Added", "Changed", "Fixed"]}`
)

// entryProject is a project with items s01, s02 and s03 and the given config
// and files (slash paths under the root).
func entryProject(t *testing.T, config string, files map[string]string, extra ...model.Item) *store.State {
	t.Helper()
	items := append([]model.Item{item("s01", "One"), item("s02", "Two"), item("s03", "Three")}, extra...)
	root := itemsProject(t, items, nil)
	put := func(rel, text string) {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	put(".slicer/config.json", config)
	for rel, text := range files {
		put(rel, text)
	}
	return load(t, root)
}

func readAt(t *testing.T, st *store.State, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(st.Root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// entryFiles is the sorted names of the *.md files in the entries folder.
func entryFiles(t *testing.T, st *store.State, dir string) []string {
	t.Helper()
	listing, err := os.ReadDir(filepath.Join(st.Root, filepath.FromSlash(dir)))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range listing {
		if strings.HasSuffix(e.Name(), ".md") {
			names = append(names, e.Name())
		}
	}
	return names
}

func wantError(t *testing.T, err error, code, message string) {
	t.Helper()
	var se *serr.SlicerError
	if !errors.As(err, &se) {
		t.Fatalf("error = %v; want code %s", err, code)
	}
	if se.Code != code || (message != "" && se.Message != message) {
		t.Errorf("error = code %s, %q; want code %s, %q", se.Code, se.Message, code, message)
	}
}

// TestChangelogAdd: one item's entry file is written in the layout check
// reads, with the text stripped; every refusal comes before the write.
func TestChangelogAdd(t *testing.T) {
	st := entryProject(t, categoriesOn, nil)
	added, err := ChangelogAdd(st, "s01", ptr("Added"), " first\r\nsecond \n\n", false)
	if err != nil {
		t.Fatal(err)
	}
	if *added != (ChangelogAdded{ID: "s01", Path: "landed-changed/s01.md", Category: "Added"}) {
		t.Errorf("added = %+v", *added)
	}
	if got, want := readAt(t, st, "landed-changed/s01.md"), "category: Added\n\nfirst\nsecond\n"; got != want {
		t.Errorf("entry file = %q; want %q", got, want)
	}

	_, err = ChangelogAdd(st, "s01", ptr("Fixed"), "again", false)
	wantError(t, err, "changelog_entry_exists", "landed-changed/s01.md already exists; pass --replace to overwrite it")
	if got := readAt(t, st, "landed-changed/s01.md"); !strings.Contains(got, "first") {
		t.Errorf("a refused add changed the file: %q", got)
	}
	added, err = ChangelogAdd(st, "s01", ptr("Fixed"), "again", true)
	if err != nil || !added.Replaced || added.Category != "Fixed" {
		t.Fatalf("replace = %+v, %v", added, err)
	}
	if got, want := readAt(t, st, "landed-changed/s01.md"), "category: Fixed\n\nagain\n"; got != want {
		t.Errorf("replaced entry file = %q; want %q", got, want)
	}

	for _, c := range []struct {
		name     string
		category *string
		id, text string
		code     string
		message  string
	}{
		{"unknown category", ptr("Bogus"), "s02", "a", "changelog_category",
			"changelog category must be one of Added, Changed, Fixed, not 'Bogus'; pass --category"},
		{"no category", nil, "s02", "a", "changelog_category",
			"changelog category must be one of Added, Changed, Fixed, not none; pass --category"},
		{"unknown item", ptr("Added"), "s99", "a", "no_such_item", "no such item: s99"},
		{"blank text", ptr("Added"), "s02", " \n", "changelog_entry", "landed-changed/s02.md:3: no entry text"},
		{"bullet text", ptr("Added"), "s02", "- a", "changelog_entry",
			"landed-changed/s02.md:3: the entry text starts with a bullet marker; write the text without a leading `- `"},
	} {
		_, err := ChangelogAdd(st, c.id, c.category, c.text, false)
		t.Run(c.name, func(t *testing.T) { wantError(t, err, c.code, c.message) })
	}
	if got := entryFiles(t, st, "landed-changed"); !slices.Equal(got, []string{"s01.md"}) {
		t.Errorf("entry files after the refusals = %q; want only s01.md", got)
	}

	flat := entryProject(t, `{"changelog_path": "CHANGELOG.md"}`, nil)
	if _, err := ChangelogAdd(flat, "s01", nil, "plain", false); err != nil {
		t.Fatal(err)
	}
	if got, want := readAt(t, flat, "landed-changed/s01.md"), "plain\n"; got != want {
		t.Errorf("entry file without categories = %q; want %q", got, want)
	}
	_, err = ChangelogAdd(flat, "s02", ptr("Added"), "a", false)
	wantError(t, err, "changelog_category",
		"this project configures no changelog_categories, so an entry has no category; leave --category out")

	off := entryProject(t, `{}`, nil)
	_, err = ChangelogAdd(off, "s01", nil, "a", false)
	wantError(t, err, "changelog_off", "the changelog entries are off for this project; set changelog_path to turn them on, "+
		"for example `slicer config changelog_path CHANGELOG.md`")

	custom := entryProject(t, `{"changelog_path": "CHANGELOG.md", "changelog_entries_dir": "notes/log"}`, nil)
	added, err = ChangelogAdd(custom, "s01", nil, "a", false)
	if err != nil || added.Path != "notes/log/s01.md" || readAt(t, custom, "notes/log/s01.md") != "a\n" {
		t.Errorf("custom folder: %+v, %v", added, err)
	}
}

// TestChangelogAdd_OtherCase: an entry for the same id in another case is
// never replaced, because the two would collide on merge.
func TestChangelogAdd_OtherCase(t *testing.T) {
	st := entryProject(t, categoriesOn, map[string]string{"landed-changed/S01.md": "category: Added\n\nx\n"})
	if _, err := os.Stat(filepath.Join(st.Root, "landed-changed", "s01.md")); err == nil {
		t.Skip("the file system is case-insensitive")
	}
	_, err := ChangelogAdd(st, "s01", ptr("Added"), "a", true)
	wantError(t, err, "changelog_entry_exists",
		"landed-changed/S01.md is already the entry for this item in another case; keep one file")
}

// TestChangelogAdd_NotUTF8: text that is not valid UTF-8 is refused before the
// write, as --text and as stdin alike reach ChangelogAdd; with replace on, the
// entry already there is kept.
func TestChangelogAdd_NotUTF8(t *testing.T) {
	st := entryProject(t, categoriesOn, nil)
	_, err := ChangelogAdd(st, "s01", ptr("Added"), "bad \xff byte", false)
	wantError(t, err, "io", "")
	if got := entryFiles(t, st, "landed-changed"); len(got) != 0 {
		t.Errorf("entry files after a refused add = %q; want none", got)
	}

	if _, err := ChangelogAdd(st, "s01", ptr("Added"), "good", false); err != nil {
		t.Fatal(err)
	}
	_, err = ChangelogAdd(st, "s01", ptr("Added"), "bad \xc3(", true)
	wantError(t, err, "io", "")
	if got, want := readAt(t, st, "landed-changed/s01.md"), "category: Added\n\ngood\n"; got != want {
		t.Errorf("a refused replace changed the file: %q; want %q", got, want)
	}
}

func addEntries(t *testing.T, st *store.State, entries map[string]string) {
	t.Helper()
	for id, spec := range entries {
		category, text, _ := strings.Cut(spec, "|")
		var cat *string
		if category != "" {
			cat = &category
		}
		if _, err := ChangelogAdd(st, id, cat, text, false); err != nil {
			t.Fatal(err)
		}
	}
}

// TestChangelogAssemble: every entry goes under the Unreleased heading in one
// layout (category order, highest id first) and the files are deleted; a dry
// run reports the same text and changes nothing.
func TestChangelogAssemble(t *testing.T) {
	st := entryProject(t, categoriesOn, map[string]string{"CHANGELOG.md": baseChangelog})
	addEntries(t, st, map[string]string{"s01": "Fixed|fix one (s01)", "s03": "Changed|change three (s03)", "s02": "Changed|change two (s02)"})
	want := "# Changelog\n\nNotes.\n\n## [Unreleased]\n\n### Changed\n\n- change three (s03)\n- change two (s02)\n\n" +
		"### Fixed\n\n- fix one (s01)\n\n## [1.0.0] - 2026-01-01\n\n### Added\n\n- first (s01)\n"
	wantFiles := []ChangelogFile{
		{"landed-changed/s03.md", "Changed"}, {"landed-changed/s02.md", "Changed"}, {"landed-changed/s01.md", "Fixed"},
	}

	dry, err := ChangelogAssemble(st, true)
	if err != nil {
		t.Fatal(err)
	}
	if dry.Text != want || !dry.DryRun || dry.Changelog != "CHANGELOG.md" || !slices.Equal(dry.Entries, wantFiles) {
		t.Errorf("dry run = %+v; want text %q and files %v", dry, want, wantFiles)
	}
	if readAt(t, st, "CHANGELOG.md") != baseChangelog || len(entryFiles(t, st, "landed-changed")) != 3 {
		t.Error("a dry run changed the changelog or the entry files")
	}

	run, err := ChangelogAssemble(st, false)
	if err != nil {
		t.Fatal(err)
	}
	if run.DryRun || run.Text != want || !slices.Equal(run.Entries, wantFiles) {
		t.Errorf("assemble = %+v", run)
	}
	if got := readAt(t, st, "CHANGELOG.md"); got != want {
		t.Errorf("CHANGELOG.md = %q; want %q", got, want)
	}
	if got := entryFiles(t, st, "landed-changed"); len(got) != 0 {
		t.Errorf("entry files after assemble = %q; want none", got)
	}

	again, err := ChangelogAssemble(st, false)
	if err != nil || len(again.Entries) != 0 || again.Text != want {
		t.Errorf("assemble with no entries = %+v, %v; want no entries and the text unchanged", again, err)
	}
}

// TestChangelogAssemble_Refusals: every refusal comes before anything is
// written, in Python's order: the changelog file, its heading, the entry
// files, then a non-empty Unreleased section.
func TestChangelogAssemble_Refusals(t *testing.T) {
	entry := "category: Added\n\nnew\n"

	st := entryProject(t, categoriesOn, map[string]string{"landed-changed/s01.md": entry})
	_, err := ChangelogAssemble(st, false)
	wantError(t, err, "changelog_missing", "CHANGELOG.md: not found; changelog_path names the file the entries go into")

	st = entryProject(t, categoriesOn, map[string]string{"CHANGELOG.md": "# Changelog\n\n## [1.0.0]\n", "landed-changed/s01.md": entry})
	_, err = ChangelogAssemble(st, false)
	wantError(t, err, "changelog_no_heading", "CHANGELOG.md: no line is exactly '## [Unreleased]'; add it where the "+
		"unreleased changes go, or set changelog_unreleased_heading")

	held := strings.Replace(baseChangelog, "## [Unreleased]\n", "## [Unreleased]\n\n- already here\n", 1)
	st = entryProject(t, categoriesOn, map[string]string{"CHANGELOG.md": held, "landed-changed/s01.md": entry})
	_, err = ChangelogAssemble(st, false)
	wantError(t, err, "changelog_unreleased_not_empty", "CHANGELOG.md: the Unreleased section already holds text; run "+
		"`slicer changelog import` to turn it into entry files first. Nothing was changed.")
	if readAt(t, st, "CHANGELOG.md") != held || !slices.Equal(entryFiles(t, st, "landed-changed"), []string{"s01.md"}) {
		t.Error("a refused assemble changed the changelog or the entry files")
	}

	// A held Unreleased section with no entry files is not a refusal.
	st = entryProject(t, categoriesOn, map[string]string{"CHANGELOG.md": held})
	if run, err := ChangelogAssemble(st, false); err != nil || len(run.Entries) != 0 {
		t.Errorf("assemble with no entries and a held section = %+v, %v", run, err)
	}

	st = entryProject(t, categoriesOn, map[string]string{"CHANGELOG.md": baseChangelog, "landed-changed/s01.md": entry,
		"landed-changed/s02.md": "no category line\n", "landed-changed/s99.md": entry})
	_, err = ChangelogAssemble(st, false)
	wantError(t, err, "changelog_entry", "landed-changed/s02.md:1: the first line must be `category: NAME` with NAME one of "+
		"Added, Changed, Fixed; landed-changed/s99.md: names no item; an entry file is named for its item id, or "+
		"`entry-NNN` when `slicer changelog import` made it. Nothing was changed.")
	if readAt(t, st, "CHANGELOG.md") != baseChangelog || len(entryFiles(t, st, "landed-changed")) != 3 {
		t.Error("a refused assemble changed the changelog or the entry files")
	}

	bad := entryProject(t, categoriesOn, map[string]string{"CHANGELOG.md": "\xff\n"})
	_, err = ChangelogAssemble(bad, false)
	wantError(t, err, "io", "CHANGELOG.md: not valid UTF-8: 'utf-8' codec can't decode byte 0xff in position 0: invalid start byte")

	off := entryProject(t, `{}`, nil)
	_, err = ChangelogAssemble(off, false)
	wantError(t, err, "changelog_off", "")
}

// TestChangelogAssemble_ImportedEntriesFollowItems: an `entry-NNN` file that
// is no item's follows the named entries; one that is an item's sorts as one.
func TestChangelogAssemble_ImportedEntriesFollowItems(t *testing.T) {
	st := entryProject(t, categoriesOn, map[string]string{"CHANGELOG.md": baseChangelog,
		"landed-changed/entry-001.md": "category: Added\n\nimported\n"}, item("entry-005", "Odd"))
	addEntries(t, st, map[string]string{"entry-005": "Added|the item", "s01": "Added|plain"})
	run, err := ChangelogAssemble(st, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(run.Text, "### Added\n\n- plain\n- the item\n- imported\n") {
		t.Errorf("assembled text = %q", run.Text)
	}
}

// TestChangelogImport: the Unreleased section becomes one entry file per
// bullet (named for the item its id tail names, once; else entry-NNN in body
// order) and is left empty; a dry run changes nothing.
func TestChangelogImport(t *testing.T) {
	st := entryProject(t, categoriesOn, map[string]string{"CHANGELOG.md": mixedChangelog})
	dry, err := ChangelogImport(st, true)
	if err != nil {
		t.Fatal(err)
	}
	wantFiles := []ChangelogFile{
		{"landed-changed/s01.md", "Added"}, {"landed-changed/s02.md", "Added"}, {"landed-changed/entry-001.md", "Added"},
		{"landed-changed/s03.md", "Fixed"}, {"landed-changed/entry-002.md", "Fixed"},
	}
	if !dry.DryRun || !slices.Equal(dry.Entries, wantFiles) {
		t.Errorf("dry run = %+v; want files %v", dry, wantFiles)
	}
	if readAt(t, st, "CHANGELOG.md") != mixedChangelog || len(entryFiles(t, st, "landed-changed")) != 0 {
		t.Error("a dry run changed the changelog or wrote entry files")
	}

	run, err := ChangelogImport(st, false)
	if err != nil {
		t.Fatal(err)
	}
	if run.DryRun || !slices.Equal(run.Entries, wantFiles) {
		t.Errorf("import = %+v", run)
	}
	for rel, want := range map[string]string{
		"landed-changed/s01.md":       "category: Added\n\nFirst added (s01)\n",
		"landed-changed/s02.md":       "category: Added\n\nSecond added,\nover two lines (s02)\n",
		"landed-changed/entry-001.md": "category: Added\n\nJoined added, no id\n",
		"landed-changed/s03.md":       "category: Fixed\n\nFixed it (s03)\n",
		"landed-changed/entry-002.md": "category: Fixed\n\nFixed unnamed too\n",
		"CHANGELOG.md":                "# Changelog\n\n## [Unreleased]\n\n## [1.0.0] - 2026-01-01\n",
	} {
		if got := readAt(t, st, rel); got != want {
			t.Errorf("%s = %q; want %q", rel, got, want)
		}
	}

	again, err := ChangelogImport(st, false)
	if err != nil || len(again.Entries) != 0 {
		t.Errorf("import of an empty section = %+v, %v; want no entries", again, err)
	}

	// Assembling what was imported gives back one layout of the same entries.
	asm, err := ChangelogAssemble(st, false)
	if err != nil {
		t.Fatal(err)
	}
	want := "# Changelog\n\n## [Unreleased]\n\n### Added\n\n- Second added,\n  over two lines (s02)\n- First added (s01)\n" +
		"- Joined added, no id\n\n### Fixed\n\n- Fixed it (s03)\n- Fixed unnamed too\n\n## [1.0.0] - 2026-01-01\n"
	if asm.Text != want {
		t.Errorf("assembled after import = %q; want %q", asm.Text, want)
	}
}

// TestChangelogImport_Naming: a bullet whose id names no item, or an item
// already named in this run, falls back to entry-NNN; a trailing full stop
// after the id still names it; an item called entry-001 keeps its file.
func TestChangelogImport_Naming(t *testing.T) {
	held := strings.Replace(baseChangelog, "## [Unreleased]\n",
		"## [Unreleased]\n\n### Added\n\n- one (s01)\n- again (s01)\n- other (s77)\n- Did it (s02).\n- unnamed first\n- named (entry-001)\n", 1)
	st := entryProject(t, categoriesOn, map[string]string{"CHANGELOG.md": held}, item("entry-001", "Odd"))
	if _, err := ChangelogImport(st, false); err != nil {
		t.Fatal(err)
	}
	if got, want := entryFiles(t, st, "landed-changed"),
		[]string{"entry-001.md", "entry-002.md", "entry-003.md", "entry-004.md", "s01.md", "s02.md"}; !slices.Equal(got, want) {
		t.Fatalf("entry files = %q; want %q", got, want)
	}
	for rel, want := range map[string]string{
		"landed-changed/entry-001.md": "category: Added\n\nnamed (entry-001)\n",
		"landed-changed/entry-002.md": "category: Added\n\nagain (s01)\n",
		"landed-changed/entry-003.md": "category: Added\n\nother (s77)\n",
		"landed-changed/entry-004.md": "category: Added\n\nunnamed first\n",
		"landed-changed/s02.md":       "category: Added\n\nDid it (s02).\n",
	} {
		if got := readAt(t, st, rel); got != want {
			t.Errorf("%s = %q; want %q", rel, got, want)
		}
	}
}

// TestChangelogImport_AllOrNothing: every problem is collected and refuses the
// whole import before anything is written.
func TestChangelogImport_AllOrNothing(t *testing.T) {
	for _, c := range []struct {
		name, text string
		files      map[string]string
		message    string
	}{
		{"heading not a category", strings.Replace(mixedChangelog, "### Fixed", "### Other", 1), nil,
			"CHANGELOG.md:13: '### Other' is not a `### CATEGORY` heading for one of the configured categories: Added, Changed, Fixed. Nothing was written."},
		{"existing entry file", mixedChangelog, map[string]string{"landed-changed/s02.md": "category: Added\n\nalready\n"},
			"landed-changed/s02.md already exists; import would overwrite it. Nothing was written."},
		{"bullet before a heading", strings.Replace(mixedChangelog, "### Added\n\n", "", 1), nil,
			"CHANGELOG.md:5: a bullet before any `### CATEGORY` heading; CHANGELOG.md:7: a bullet before any `### CATEGORY` heading; " +
				"CHANGELOG.md:9: a bullet before any `### CATEGORY` heading. Nothing was written."},
		{"prose and an existing file", strings.Replace(mixedChangelog, "- First added (s01)", "Some prose.", 1),
			map[string]string{"landed-changed/s02.md": "category: Added\n\nalready\n"},
			"CHANGELOG.md:7: 'Some prose.' is not a bullet or a heading; landed-changed/s02.md already exists; import would overwrite it. Nothing was written."},
	} {
		t.Run(c.name, func(t *testing.T) {
			files := map[string]string{"CHANGELOG.md": c.text}
			for k, v := range c.files {
				files[k] = v
			}
			st := entryProject(t, categoriesOn, files)
			before := entryFiles(t, st, "landed-changed")
			_, err := ChangelogImport(st, false)
			wantError(t, err, "changelog_import", c.message)
			if readAt(t, st, "CHANGELOG.md") != c.text || !slices.Equal(entryFiles(t, st, "landed-changed"), before) {
				t.Error("a refused import changed the changelog or the entry files")
			}
		})
	}
	st := entryProject(t, categoriesOn, map[string]string{"CHANGELOG.md": "# Changelog\n"})
	_, err := ChangelogImport(st, false)
	wantError(t, err, "changelog_no_heading", "")
	st = entryProject(t, categoriesOn, nil)
	_, err = ChangelogImport(st, false)
	wantError(t, err, "changelog_missing", "")
}

// TestChangelogImport_WriteFailureRemovesWhatItMade: a failing write of the
// changelog removes the entry files the import already made.
func TestChangelogImport_WriteFailureRemovesWhatItMade(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not stop a write on Windows")
	}
	// The entries folder exists and is writable; the project root is not, so
	// the changelog (replaced through a temporary file beside it) cannot be.
	st := entryProject(t, categoriesOn, map[string]string{"CHANGELOG.md": mixedChangelog, "landed-changed/.keep": ""})
	if err := os.Chmod(st.Root, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(st.Root, 0o755) })
	if probe, err := os.Create(filepath.Join(st.Root, "probe")); err == nil {
		probe.Close()
		t.Skip("the process can write to a read-only directory")
	}
	if _, err := ChangelogImport(st, false); err == nil {
		t.Fatal("import into a read-only project root succeeded")
	}
	if got := entryFiles(t, st, "landed-changed"); len(got) != 0 {
		t.Errorf("entry files after a failed import = %q; want none", got)
	}
}

// TestChangelogMissingEntries: with changelog_path and changelog_require_entry
// set, one stderr line per item with no entry file, naming the command to
// write it; none while either is off.
func TestChangelogMissingEntries(t *testing.T) {
	on := `{"changelog_path": "CHANGELOG.md", "changelog_require_entry": true, "changelog_categories": ["Added"]}`
	st := entryProject(t, on, map[string]string{"landed-changed/s01.md": "category: Added\n\nx\n"})
	got := ChangelogMissingEntries(st, []string{"s01", "s02", "s03"})
	want := []string{
		"slicer: s02 has no changelog entry landed-changed/s02.md; write it with `slicer changelog add s02 --category NAME --text TEXT`",
		"slicer: s03 has no changelog entry landed-changed/s03.md; write it with `slicer changelog add s03 --category NAME --text TEXT`",
	}
	if !slices.Equal(got, want) {
		t.Errorf("missing entries = %q; want %q", got, want)
	}

	flat := entryProject(t, `{"changelog_path": "CHANGELOG.md", "changelog_require_entry": true, "changelog_entries_dir": "notes"}`, nil)
	got = ChangelogMissingEntries(flat, []string{"s01"})
	want = []string{"slicer: s01 has no changelog entry notes/s01.md; write it with `slicer changelog add s01 --text TEXT`"}
	if !slices.Equal(got, want) {
		t.Errorf("missing entries without categories = %q; want %q", got, want)
	}

	for name, config := range map[string]string{
		"not required": `{"changelog_path": "CHANGELOG.md"}`,
		"feature off":  `{"changelog_require_entry": true}`,
	} {
		if got := ChangelogMissingEntries(entryProject(t, config, nil), []string{"s01"}); len(got) != 0 {
			t.Errorf("%s: missing entries = %q; want none", name, got)
		}
	}
}
