package ops

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/config"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

func changelogProject(t *testing.T, config string, files map[string]string) *store.State {
	t.Helper()
	root := itemsProject(t, []model.Item{item("S01", "One"), item("S02", "Two")}, nil)
	write := func(rel, text string) {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(store.DirName, store.ConfigName), config)
	for rel, text := range files {
		write(rel, text)
	}
	return load(t, root)
}

const changelogOn = `{"changelog_path": "CHANGELOG.md", "changelog_categories": ["Added", "Fixed"]}`

// TestEntryRel: an entry file is a project-relative path with forward slashes
// and the entries directory's own slashes trimmed.
func TestEntryRel(t *testing.T) {
	cfg := &config.Config{ChangelogEntriesDir: `\notes\log/`} // a loaded config refuses this spelling
	if got, want := EntryRel(cfg, "S01"), "notes/log/S01.md"; got != want {
		t.Errorf("EntryRel = %q, want %q", got, want)
	}
}

// TestChangelogProblems: what check says about the entry files. Nothing while
// the feature is off; otherwise one line per file that is not named for an
// item (or entry-NNN), per pair that differ only in case, and per file that
// does not parse. Other files in the folder are left alone.
func TestChangelogProblems(t *testing.T) {
	good := "category: Added\n\ntext\n"
	st := changelogProject(t, changelogOn, map[string]string{
		"landed-changed/S01.md":       good,
		"landed-changed/entry-001.md": good,
		"landed-changed/S99.md":       good,
		"landed-changed/S02.md":       "no category\n",
		"landed-changed/.hidden.md":   "garbage\n",
		"landed-changed/notes.txt":    "garbage\n",
		"landed-changed/Bad.md":       "\xff\xfe\n",
	})
	got, err := ChangelogProblems(st)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"landed-changed/Bad.md: names no item; an entry file is named for its item id, or `entry-NNN` when `slicer changelog import` made it",
		"landed-changed/Bad.md: not valid UTF-8: 'utf-8' codec can't decode byte 0xff in position 0: invalid start byte",
		"landed-changed/S02.md:1: the first line must be `category: NAME` with NAME one of Added, Fixed",
		"landed-changed/S99.md: names no item; an entry file is named for its item id, or `entry-NNN` when `slicer changelog import` made it",
	}
	if !slices.Equal(got, want) {
		t.Errorf("problems:\n%q\nwant:\n%q", got, want)
	}

	off := changelogProject(t, `{}`, map[string]string{"landed-changed/S99.md": "garbage\n"})
	if got, err := ChangelogProblems(off); err != nil || len(got) != 0 {
		t.Errorf("problems with the feature off = %q, %v; want none", got, err)
	}
	none := changelogProject(t, changelogOn, nil)
	if got, err := ChangelogProblems(none); err != nil || len(got) != 0 {
		t.Errorf("problems with no entries folder = %q, %v; want none", got, err)
	}
}

// TestMissingGitignoreLines: the lines init writes that .slicer/.gitignore
// does not list, in init's order. A line counts only whole, at Python's
// splitlines boundaries.
func TestMissingGitignoreLines(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, store.DirName)
	if err := os.MkdirAll(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	all := []string{"feedback.md", "feedback-reported.json", "relay-runs.jsonl", "lock"}
	for _, c := range []struct {
		text *string
		want []string
	}{
		{nil, all},
		{ptr(""), all},
		{ptr("lock\n relay-runs.jsonl\nfeedback.md "), []string{"feedback.md", "feedback-reported.json", "relay-runs.jsonl"}},
		{ptr("lock\r\nfeedback-reported.json feedback.md\x0crelay-runs.jsonl"), nil},
		{ptr("feedback.md\nfeedback-reported.json\nrelay-runs.jsonl\nlock\n"), nil},
	} {
		path := filepath.Join(dir, ".gitignore")
		os.Remove(path)
		if c.text != nil {
			if err := os.WriteFile(path, []byte(*c.text), 0o666); err != nil {
				t.Fatal(err)
			}
		}
		got, err := MissingGitignoreLines(root)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("MissingGitignoreLines(%v) = %q, %v; want %q", c.text, got, err, c.want)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("\xff\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	if _, err := MissingGitignoreLines(root); err == nil {
		t.Error("MissingGitignoreLines on a file that is not UTF-8 = nil error; want one, which check drops")
	}
}

func ptr(s string) *string { return &s }

// TestChangelogProblems_CaseCollision: two entry files whose ids differ only in
// case are one problem. A case-insensitive disk (macOS, Windows) cannot hold
// both files, so the test is skipped there.
func TestChangelogProblems_CaseCollision(t *testing.T) {
	good := "category: Added\n\ntext\n"
	st := changelogProject(t, changelogOn, map[string]string{"landed-changed/Case.md": good})
	if _, err := os.Stat(filepath.Join(st.Root, "landed-changed", "case.md")); err == nil {
		t.Skip("the file system is case-insensitive")
	}
	if err := os.WriteFile(filepath.Join(st.Root, "landed-changed", "case.md"), []byte(good), 0o666); err != nil {
		t.Fatal(err)
	}
	got, err := ChangelogProblems(st)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"landed-changed/Case.md and landed-changed/case.md are two entries for one item (ids that differ only in case); keep one",
	}
	if !slices.Equal(got, want) {
		t.Errorf("problems:\n%q\nwant:\n%q", got, want)
	}
}
