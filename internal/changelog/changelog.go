// Package changelog is the pure half of Python slicer/changelog.py: the text of
// one per-slice changelog entry file. It reads text and returns values; it
// does no I/O. An entry file is `category: NAME`, one blank line, then the
// entry text in Markdown with no leading bullet; a project that configures no
// categories writes the text alone.
//
// ParseEntry and IsImportedName are what the check gate reads. The rest of the
// package is what the `changelog` commands use (assemble.go): FormatEntry is the
// bytes of an entry file; Ordered and FormatUnreleased lay the entries out
// under the Unreleased heading (category order, highest item id first, imported
// `entry-NNN` last); UnreleasedBody and ReplaceUnreleased find and replace that
// section by its heading; SplitUnreleased and IDHint split a section back into
// entries for import. Errors carry code changelog_entry, as Python's
// ChangelogError.
package changelog

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
)

const (
	// EntrySuffix ends the name of an entry file.
	EntrySuffix = ".md"
	// CategoryPrefix starts the first line of an entry in a project with categories.
	CategoryPrefix = "category: "
)

// Entry is one changelog entry: the file stem it lives under, its category
// ("" for a project that configures none) and its text.
type Entry struct {
	Name, Category, Text string
}

// IsImportedName reports whether name is the `entry-NNN` stem import gives a
// bullet that names no item. A stem that is an item id (`entry-001` is a legal
// id) is that item's entry, not an imported one, so itemIDs takes precedence.
func IsImportedName(name string, itemIDs map[string]bool) bool {
	digits, ok := strings.CutPrefix(name, "entry-")
	if !ok || digits == "" || itemIDs[name] {
		return false
	}
	for _, r := range digits {
		if !unicode.IsDigit(r) { // Python's \d is every decimal digit
			return false
		}
	}
	return true
}

func fail(where string, line int, message string) error {
	return &serr.SlicerError{Code: "changelog_entry", Message: fmt.Sprintf("%s:%d: %s", where, line, message)}
}

// ParseEntry reads an entry file's text, or returns a changelog_entry error
// naming the file and the line. where is how the error names the file; it
// defaults to the stem and ".md".
func ParseEntry(name, text string, categories []string, where string) (Entry, error) {
	if where == "" {
		where = name + EntrySuffix
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	category := ""
	first := 0
	if len(categories) > 0 {
		names := strings.Join(categories, ", ")
		got, ok := strings.CutPrefix(lines[0], CategoryPrefix)
		if !ok || !slices.Contains(categories, got) {
			return Entry{}, fail(where, 1, "the first line must be `category: NAME` with NAME one of "+names)
		}
		category = got
		if len(lines) < 2 || lines[1] != "" {
			return Entry{}, fail(where, 2, "expected one blank line after the category line, then the entry text")
		}
		first = 2
	} else if strings.HasPrefix(lines[0], strings.TrimRight(CategoryPrefix, " ")) {
		return Entry{}, fail(where, 1, "this project configures no changelog_categories, so there is no "+
			"category line; write the entry text alone")
	}
	body := lines[first:]
	for len(body) > 0 && pytext.Strip(body[len(body)-1]) == "" {
		body = body[:len(body)-1]
	}
	if len(body) == 0 {
		return Entry{}, fail(where, first+1, "no entry text")
	}
	if pytext.Strip(body[0]) == "" {
		return Entry{}, fail(where, first+1, "expected exactly one blank line before the entry text")
	}
	if len(body[0]) >= 2 && strings.ContainsRune("-*+", rune(body[0][0])) && body[0][1] == ' ' {
		return Entry{}, fail(where, first+1, "the entry text starts with a bullet marker; "+
			"write the text without a leading `- `")
	}
	return Entry{Name: name, Category: category, Text: strings.Join(body, "\n")}, nil
}
