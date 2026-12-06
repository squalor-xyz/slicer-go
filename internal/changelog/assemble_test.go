package changelog

import (
	"reflect"
	"slices"
	"testing"
)

// The expected text in these tests is what Python slicer/changelog.py gives for
// the same input (its tests/test_changelog.py cases among them).

const base = "# Changelog\n\nNotes.\n\n## [Unreleased]\n\n## [1.0.0] - 2026-01-01\n\n### Added\n\n- first (s01)\n"

const mixed = "# Changelog\n\n## [Unreleased]\n\n### Added\n\n- First added (s01)\n\n- Second added,\n" +
	"  over two lines (s02)\n- Joined added, no id\n\n### Fixed\n\n- Fixed it (s03)\n- Fixed unnamed too\n\n" +
	"## [1.0.0] - 2026-01-01\n"

// TestIDHint: the id an entry ends with in parentheses, with at most one full
// stop after the closing parenthesis and any whitespace after that.
func TestIDHint(t *testing.T) {
	for text, want := range map[string]string{
		"Did it (s01).":     "s01",
		"Did it (s01)":      "s01",
		"Did it (s01).\n":   "s01",
		"Did it (s01)  \t":  "s01",
		"Did it (s01) ":     "s01", // Python's \s is every Unicode space
		"a (s.01-x_)":       "s.01-x_",
		"Did it (s01)..":    "",
		"Did it (s01) more": "",
		"(.x)":              "",
		"x (a b)":           "",
		"()":                "",
		"no id":             "",
		"two (s01) (s02)":   "s02",
		"nested ((s01))":    "",
		"é (é)":             "",
	} {
		if got := IDHint(text); got != want {
			t.Errorf("IDHint(%q) = %q; want %q", text, got, want)
		}
	}
}

// TestFormatEntry: the bytes of an entry file.
func TestFormatEntry(t *testing.T) {
	if got, want := FormatEntry("Added", "text"), "category: Added\n\ntext\n"; got != want {
		t.Errorf("FormatEntry with a category = %q; want %q", got, want)
	}
	if got, want := FormatEntry("", "text\nmore"), "text\nmore\n"; got != want {
		t.Errorf("FormatEntry without = %q; want %q", got, want)
	}
}

// TestOrdered: category order, then named entries with the highest item id
// first (digit runs compare as numbers), then imported entry-NNN in number
// order. A stem that is an item id is that item's entry.
func TestOrdered(t *testing.T) {
	names := func(es []Entry) []string {
		var out []string
		for _, e := range es {
			out = append(out, e.Category+":"+e.Name)
		}
		return out
	}
	in := []Entry{
		{"s9", "Added", "a"}, {"s10", "Added", "a"}, {"entry-002", "Added", "a"}, {"entry-001", "Added", "a"},
		{"S2", "Fixed", "a"}, {"s02", "Added", "a"}, {"s2", "Added", "a"},
	}
	got, err := Ordered(in, []string{"Added", "Fixed"}, map[string]bool{"s9": true})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Added:s10", "Added:s9", "Added:s02", "Added:s2", "Added:entry-001", "Added:entry-002", "Fixed:S2"}
	if g := names(got); !slices.Equal(g, want) {
		t.Errorf("Ordered = %q; want %q", g, want)
	}

	// An item that is called entry-005 sorts as an item, before the imported ones.
	got, err = Ordered([]Entry{{"entry-001", "", "a"}, {"entry-005", "", "a"}}, nil, map[string]bool{"entry-005": true})
	if err != nil {
		t.Fatal(err)
	}
	if g, w := names(got), []string{":entry-005", ":entry-001"}; !slices.Equal(g, w) {
		t.Errorf("Ordered with an item named entry-005 = %q; want %q", g, w)
	}

	// Digit runs are numbers however long, and Unicode digits count.
	got, err = Ordered([]Entry{{"s99999999999999999999", "", "a"}, {"s100000000000000000000", "", "a"}, {"s٣", "", "a"}, {"s2", "", "a"}},
		nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if g, w := names(got), []string{":s100000000000000000000", ":s99999999999999999999", ":s٣", ":s2"}; !slices.Equal(g, w) {
		t.Errorf("Ordered with long numbers = %q; want %q", g, w)
	}

	_, err = Ordered([]Entry{{"s1", "Zed", "a"}, {"s2", "Bogus", "a"}, {"s3", "Zed", "a"}}, []string{"Added"}, nil)
	if err == nil || err.Error() != "entries use categories that are not configured: Bogus, Zed" {
		t.Errorf("Ordered with unknown categories error = %v", err)
	}
}

// TestFormatUnreleased: subsections in category order, one bullet per entry,
// continuation lines indented; the text starts with the blank line after the
// heading and ends with one line break. No entries is empty.
func TestFormatUnreleased(t *testing.T) {
	cats := []string{"Added", "Changed", "Fixed"}
	for _, c := range []struct {
		name    string
		entries []Entry
		cats    []string
		want    string
	}{
		{"none", nil, cats, ""},
		{"grouped", []Entry{{"s01", "Fixed", "fix one (s01)"}, {"s03", "Changed", "change three (s03)"}, {"s02", "Changed", "change two (s02)"}}, cats,
			"\n### Changed\n\n- change three (s03)\n- change two (s02)\n\n### Fixed\n\n- fix one (s01)\n"},
		{"flat", []Entry{{"s01", "", "a (s01)"}, {"s02", "", "b (s02)"}}, nil, "\n- b (s02)\n- a (s01)\n"},
		{"multiline", []Entry{{"s01", "Added", "line one\nline two\n\nline four"}}, cats,
			"\n### Added\n\n- line one\n  line two\n\n  line four\n"},
	} {
		got, err := FormatUnreleased(c.entries, c.cats, nil)
		if err != nil || got != c.want {
			t.Errorf("%s: FormatUnreleased = %q, %v; want %q", c.name, got, err, c.want)
		}
	}
	if _, err := FormatUnreleased([]Entry{{"s01", "Bogus", "a"}}, cats, nil); err == nil {
		t.Error("FormatUnreleased with an unconfigured category = nil error")
	}
}

// TestUnreleasedBody: the heading matches a whole line (a trailing carriage
// return aside); the section runs to the next heading of the same or a higher
// level, or to the end; the line number is the body's first line in the file.
func TestUnreleasedBody(t *testing.T) {
	for _, c := range []struct {
		name, text, heading string
		body                string
		first               int
		found               bool
	}{
		{"empty", base, "## [Unreleased]", "", 6, true},
		{"last", "# Changelog\n\n## [Unreleased]\n", "## [Unreleased]", "", 4, true},
		{"whole line", "# Changes\n\n## Unreleased\n\n## Unreleased work\n\nnot this\n\n## 1.0\n", "## Unreleased", "", 4, true},
		{"prefix is no match", "## Unreleased work\n\n## 1.0\n", "## Unreleased", "", 0, false},
		{"deeper heading stays", "## U\n\n### Added\n\n- a\n\n## 1\n", "## U", "\n### Added\n\n- a\n", 2, true},
		{"higher heading ends it", "## U\n\n- a\n# Top\n- b\n", "## U", "\n- a", 2, true},
		{"hash without space is text", "## U\n#nope\n##x\n## 1\n", "## U", "#nope\n##x", 2, true},
		{"bare hashes end it", "## U\n- a\n##\n", "## U", "- a", 2, true},
		{"four hashes do not end ## ", "## U\n- a\n#### d\n", "## U", "- a\n#### d\n", 2, true},
		{"carriage return", "## U\r\n\r\n- a\r\n## 1\r\n", "## U", "\r\n- a\r", 2, true},
		{"first of two", "## U\n- a\n## U\n- b\n", "## U", "- a", 2, true},
		{"none", "# Changelog\n", "## U", "", 0, false},
	} {
		body, first, found := UnreleasedBody(c.text, c.heading)
		if found != c.found || body != c.body || first != c.first {
			t.Errorf("%s: UnreleasedBody = %q, %d, %v; want %q, %d, %v", c.name, body, first, found, c.body, c.first, c.found)
		}
	}
}

// TestReplaceUnreleased: the body between the heading and the next section is
// replaced by the formatted one; an empty body leaves one blank line.
func TestReplaceUnreleased(t *testing.T) {
	got, err := ReplaceUnreleased(base, "## [Unreleased]", "\n### Added\n\n- a\n")
	want := "# Changelog\n\nNotes.\n\n## [Unreleased]\n\n### Added\n\n- a\n\n## [1.0.0] - 2026-01-01\n\n### Added\n\n- first (s01)\n"
	if err != nil || got != want {
		t.Errorf("ReplaceUnreleased = %q, %v; want %q", got, err, want)
	}
	got, err = ReplaceUnreleased("# Changelog\n\n## [Unreleased]\n", "## [Unreleased]", "\n### Added\n\n- a\n")
	if want := "# Changelog\n\n## [Unreleased]\n\n### Added\n\n- a\n"; err != nil || got != want {
		t.Errorf("ReplaceUnreleased at the end = %q, %v; want %q", got, err, want)
	}
	got, err = ReplaceUnreleased(mixed, "## [Unreleased]", "")
	if want := "# Changelog\n\n## [Unreleased]\n\n## [1.0.0] - 2026-01-01\n"; err != nil || got != want {
		t.Errorf("ReplaceUnreleased with an empty body = %q, %v; want %q", got, err, want)
	}
	if _, err := ReplaceUnreleased("# Changelog\n", "## [Unreleased]", ""); err == nil ||
		err.Error() != "no line is exactly '## [Unreleased]'" {
		t.Errorf("ReplaceUnreleased with no heading error = %v", err)
	}
}

// TestSplitUnreleased: `### NAME` sets the category, `- ` and `* ` start an
// entry, an indented line or an unindented one straight after a bullet
// continues it, and every problem comes back as `LINE: message`.
func TestSplitUnreleased(t *testing.T) {
	cats := []string{"Added", "Fixed"}
	body, first, _ := UnreleasedBody(mixed, "## [Unreleased]")
	entries, problems := SplitUnreleased(body, cats, first)
	want := []Entry{
		{"s01", "Added", "First added (s01)"},
		{"s02", "Added", "Second added,\nover two lines (s02)"},
		{"", "Added", "Joined added, no id"},
		{"s03", "Fixed", "Fixed it (s03)"},
		{"", "Fixed", "Fixed unnamed too"},
	}
	if !reflect.DeepEqual(entries, want) || len(problems) != 0 {
		t.Errorf("SplitUnreleased(mixed) = %+v, %q; want %+v and no problems", entries, problems, want)
	}

	for _, c := range []struct {
		name, body string
		cats       []string
		entries    []Entry
		problems   []string
	}{
		{"star bullet", "### Added\n* a\n", cats, []Entry{{"", "Added", "a"}}, nil},
		{"continuations", "### Fixed\n- a\nb\n\n  c\n\td\n", cats, []Entry{{"", "Fixed", "a\nb\n\nc\nd"}}, nil},
		{"unindented after a blank", "### Fixed\n- a\n\nb\n", cats, []Entry{{"", "Fixed", "a"}},
			[]string{"12: 'b' is not a bullet or a heading"}},
		{"prose", "### Added\n\nSome prose.\n- a\n", cats, []Entry{{"", "Added", "a"}},
			[]string{"11: 'Some prose.' is not a bullet or a heading"}},
		{"bullet before heading", "- a\n### Added\n- b\n", cats, []Entry{{"", "", "a"}, {"", "Added", "b"}},
			[]string{"9: a bullet before any `### CATEGORY` heading"}},
		{"unknown heading", "### Other\n- a\n### Added\n- b\n", cats, []Entry{{"", "", "a"}, {"", "Added", "b"}},
			[]string{"9: '### Other' is not a `### CATEGORY` heading for one of the configured categories: Added, Fixed"}},
		{"not three hashes", "###Added\n#### Added\n", cats, nil, []string{
			"9: '###Added' is not a `### CATEGORY` heading for one of the configured categories: Added, Fixed",
			"10: '#### Added' is not a `### CATEGORY` heading for one of the configured categories: Added, Fixed"}},
		{"heading with spaces", "###   Added  \r\n- a\n", cats, []Entry{{"", "Added", "a"}}, nil},
		{"empty bullet", "### Added\n- \n- b\n", cats, []Entry{{"", "Added", "b"}}, []string{"10: an empty bullet"}},
		{"no categories", "- a\n### Added\n- b\n", nil, []Entry{{"", "", "a"}, {"", "", "b"}},
			[]string{"10: '### Added' is a subsection heading, but this project configures no changelog_categories"}},
		{"id hint", "- Did it (s01).\n", nil, []Entry{{"s01", "", "Did it (s01)."}}, nil},
		{"blank lines only", "\n \n\t\n", cats, nil, nil},
	} {
		got, probs := SplitUnreleased(c.body, c.cats, 9)
		if !reflect.DeepEqual(got, c.entries) || !slices.Equal(probs, c.problems) {
			t.Errorf("%s: SplitUnreleased = %+v, %q; want %+v, %q", c.name, got, probs, c.entries, c.problems)
		}
	}
}
