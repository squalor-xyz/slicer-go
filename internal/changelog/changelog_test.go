package changelog

import "testing"

var categories = []string{"Added", "Changed", "Fixed"}

// TestParseEntry: an entry is `category: NAME`, one blank line and the text;
// a project with no categories writes the text alone. Every refusal names the
// file and the line, as `where:line: message`.
func TestParseEntry(t *testing.T) {
	for _, c := range []struct {
		name, text string
		cats       []string
		want       Entry
		err        string
	}{
		{"s01", "category: Added\n\nbody\n", categories, Entry{"s01", "Added", "body"}, ""},
		{"s01", "category: Fixed\r\n\r\nline one\r\nline two\r\n\r\n", categories, Entry{"s01", "Fixed", "line one\nline two"}, ""},
		{"s01", "plain text\n", nil, Entry{"s01", "", "plain text"}, ""},
		{"s01", "just text\n", categories, Entry{}, "landed-changed/s01.md:1: the first line must be `category: NAME` with NAME one of Added, Changed, Fixed"},
		{"s01", "category: Bogus\n\ntext\n", categories, Entry{}, "landed-changed/s01.md:1: the first line must be `category: NAME` with NAME one of Added, Changed, Fixed"},
		{"s01", "category: Added\ntext\n", categories, Entry{}, "landed-changed/s01.md:2: expected one blank line after the category line, then the entry text"},
		{"s01", "category: Added", categories, Entry{}, "landed-changed/s01.md:2: expected one blank line after the category line, then the entry text"},
		{"s01", "category: Added\n\n", categories, Entry{}, "landed-changed/s01.md:3: no entry text"},
		{"s01", "category: Added\n\n\n\ntext\n", categories, Entry{}, "landed-changed/s01.md:3: expected exactly one blank line before the entry text"},
		{"s01", "category: Added\n\n- bullet\n", categories, Entry{}, "landed-changed/s01.md:3: the entry text starts with a bullet marker; write the text without a leading `- `"},
		{"s01", "* bullet\n", nil, Entry{}, "landed-changed/s01.md:1: the entry text starts with a bullet marker; write the text without a leading `- `"},
		{"s01", "+ bullet\n", nil, Entry{}, "landed-changed/s01.md:1: the entry text starts with a bullet marker; write the text without a leading `- `"},
		{"s01", "-not a bullet\n", nil, Entry{"s01", "", "-not a bullet"}, ""},
		{"s01", "category: Added\n\ntext\n", nil, Entry{}, "landed-changed/s01.md:1: this project configures no changelog_categories, so there is no category line; write the entry text alone"},
		{"s01", "\n", nil, Entry{}, "landed-changed/s01.md:1: no entry text"},
		{"s01", "", nil, Entry{}, "landed-changed/s01.md:1: no entry text"},
	} {
		got, err := ParseEntry(c.name, c.text, c.cats, "landed-changed/s01.md")
		switch {
		case c.err == "" && err != nil:
			t.Errorf("ParseEntry(%q) error %q; want %+v", c.text, err, c.want)
		case c.err != "" && (err == nil || err.Error() != c.err):
			t.Errorf("ParseEntry(%q) error %v; want %q", c.text, err, c.err)
		case c.err == "" && got != c.want:
			t.Errorf("ParseEntry(%q) = %+v; want %+v", c.text, got, c.want)
		}
	}
	if _, err := ParseEntry("s01", "", nil, ""); err == nil || err.Error() != "s01.md:1: no entry text" {
		t.Errorf("ParseEntry with no where = %v; want the stem and .md", err)
	}
}

// TestIsImportedName: `entry-NNN` is the stem import gives a bullet that
// names no item, unless the stem is an item id.
func TestIsImportedName(t *testing.T) {
	ids := map[string]bool{"entry-007": true}
	for name, want := range map[string]bool{
		"entry-001": true, "entry-": false, "entry-1a": false, "Entry-001": false, "xentry-001": false,
		"entry-001x": false, "entry-007": false, "entry-٣": true,
	} {
		if got := IsImportedName(name, ids); got != want {
			t.Errorf("IsImportedName(%q) = %v; want %v", name, got, want)
		}
	}
}
