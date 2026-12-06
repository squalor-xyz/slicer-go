package changelog

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
)

func isIDChar(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '.' || b == '_' || b == '-'
}

func isAlnum(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
}

// IDHint is the id an entry's text ends with in parentheses, as `CHANGELOG.md`
// writes them, or "". One full stop may follow the closing parenthesis, and
// whitespace (Python's \s) after that.
func IDHint(text string) string {
	s := strings.TrimRightFunc(text, pytext.IsSpace)
	s = strings.TrimSuffix(s, ".")
	if !strings.HasSuffix(s, ")") {
		return ""
	}
	end := len(s) - 1
	start := end
	for start > 0 && isIDChar(s[start-1]) {
		start--
	}
	if start == 0 || s[start-1] != '(' || start == end || !isAlnum(s[start]) {
		return ""
	}
	return s[start:end]
}

// FormatEntry is the bytes of an entry file.
func FormatEntry(category, text string) string {
	head := ""
	if category != "" {
		head = CategoryPrefix + category + "\n\n"
	}
	return head + text + "\n"
}

// natPart is one piece of a natural sort key: a run of digits (compared as a
// number) or the casefolded text between them. A digit piece sorts after a text
// piece, as Python's (1, n, "") after (0, 0, text).
type natPart struct {
	digits bool
	num    string // the number without leading zeros, as ASCII digits
	text   string
}

// digitValue is the value of a Unicode decimal digit: its position in the run
// of ten that starts at the script's zero.
func digitValue(r rune) rune {
	if r >= '0' && r <= '9' {
		return r - '0'
	}
	zero := r
	for unicode.IsDigit(zero - 1) {
		zero--
	}
	return (r - zero) % 10
}

// natural is the sort key that puts `s9` before `s10`: digit runs compare as
// numbers however long (Python's int), the rest casefolded. Python's \d is
// every Unicode decimal digit, as unicode.IsDigit.
func natural(name string) []natPart {
	var parts []natPart
	for name != "" {
		first, _ := utf8.DecodeRuneInString(name)
		isDigit := unicode.IsDigit(first)
		end := strings.IndexFunc(name, func(r rune) bool { return unicode.IsDigit(r) != isDigit })
		if end < 0 {
			end = len(name)
		}
		run := name[:end]
		name = name[end:]
		if !isDigit {
			parts = append(parts, natPart{text: pytext.Casefold(run)})
			continue
		}
		var num strings.Builder
		for _, r := range run {
			num.WriteByte(byte('0' + digitValue(r)))
		}
		parts = append(parts, natPart{digits: true, num: strings.TrimLeft(num.String(), "0")})
	}
	return parts
}

func cmpNatural(a, b []natPart) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		x, y := a[i], b[i]
		switch {
		case x.digits != y.digits:
			if x.digits {
				return 1
			}
			return -1
		case x.digits:
			if len(x.num) != len(y.num) {
				return len(x.num) - len(y.num)
			}
			if c := strings.Compare(x.num, y.num); c != 0 {
				return c
			}
		default:
			if c := strings.Compare(x.text, y.text); c != 0 {
				return c
			}
		}
	}
	return len(a) - len(b)
}

func changelogError(message string) error {
	return &serr.SlicerError{Code: "changelog_entry", Message: message}
}

// Ordered is the entries in the order they are written: category order, then
// highest item id first. An imported `entry-NNN` follows the entries named for
// an item, in its own number order; a stem in itemIDs is an item's entry
// whatever it looks like. An entry whose category is not configured is an
// error; ops refuses one before this.
func Ordered(entries []Entry, categories []string, itemIDs map[string]bool) ([]Entry, error) {
	configured := categories
	if len(configured) == 0 {
		configured = []string{""}
	}
	var unknown []string
	for _, e := range entries {
		if !slices.Contains(configured, e.Category) && !slices.Contains(unknown, e.Category) {
			unknown = append(unknown, e.Category)
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		return nil, changelogError("entries use categories that are not configured: " + strings.Join(unknown, ", "))
	}
	var out []Entry
	for _, category := range configured {
		var named, imported []Entry
		for _, e := range entries {
			switch {
			case e.Category != category:
			case IsImportedName(e.Name, itemIDs):
				imported = append(imported, e)
			default:
				named = append(named, e)
			}
		}
		// Python sorts with reverse=True, which keeps equal keys in their
		// original order, as a stable sort by the reversed comparison.
		slices.SortStableFunc(named, func(a, b Entry) int { return cmpNatural(natural(b.Name), natural(a.Name)) })
		slices.SortStableFunc(imported, func(a, b Entry) int { return cmpNatural(natural(a.Name), natural(b.Name)) })
		out = append(out, named...)
		out = append(out, imported...)
	}
	return out, nil
}

// bullet is an entry's text as the lines of a Markdown list item: the first
// line after `- `, the rest indented two spaces (blank lines stay blank).
func bullet(text string) []string {
	lines := strings.Split(text, "\n")
	out := []string{"- " + lines[0]}
	for _, line := range lines[1:] {
		if line == "" {
			out = append(out, "")
		} else {
			out = append(out, "  "+line)
		}
	}
	return out
}

// FormatUnreleased is the Unreleased body for entries: subsections in category
// order, bullets joined. It is empty for no entries. Otherwise the text starts
// with the blank line that follows the heading and ends with the line break
// after the last bullet, so splitting it at "\n" gives the lines between the
// heading and the next section, the blank line before it included.
func FormatUnreleased(entries []Entry, categories []string, itemIDs map[string]bool) (string, error) {
	if len(entries) == 0 {
		return "", nil
	}
	ordered, err := Ordered(entries, categories, itemIDs)
	if err != nil {
		return "", err
	}
	var lines []string
	last := ""
	for _, e := range ordered {
		if len(categories) > 0 && (len(lines) == 0 || e.Category != last) {
			lines = append(lines, "", "### "+e.Category, "")
		} else if len(categories) == 0 && len(lines) == 0 {
			lines = append(lines, "")
		}
		last = e.Category
		lines = append(lines, bullet(e.Text)...)
	}
	return strings.Join(lines, "\n") + "\n", nil
}

// categoryHeading is the NAME of a `### NAME` line, as Python's
// re.fullmatch(r"###\s+(.+?)\s*", line): the name is what follows the
// whitespace, without trailing whitespace. A line of only whitespace after the
// hashes gives the last of it, when there is more than one.
func categoryHeading(line string) (string, bool) {
	rest, ok := strings.CutPrefix(line, "###")
	if !ok {
		return "", false
	}
	tail := strings.TrimLeftFunc(rest, pytext.IsSpace)
	if len(tail) == len(rest) {
		return "", false
	}
	if tail != "" {
		return strings.TrimRightFunc(tail, pytext.IsSpace), true
	}
	last, size := utf8.DecodeLastRuneInString(rest)
	if size == len(rest) {
		return "", false
	}
	return string(last), true
}

// SplitUnreleased splits an Unreleased body into entries, for `import`, with
// every problem as `LINE: message`. A `### NAME` line sets the category, which
// must be a configured one; a line starting `- ` or `* ` begins an entry; an
// indented line, or an unindented one straight after a bullet, continues it,
// and a blank line inside an entry stays when an indented line follows. Bullets
// may or may not be separated by blank lines. Anything else is a problem.
// firstLine is the file line of the body's first line, so the numbers name the
// file. An entry's Name is the id its text ends with in parentheses, or "".
func SplitUnreleased(body string, categories []string, firstLine int) ([]Entry, []string) {
	var entries []Entry
	var problems []string
	names := strings.Join(categories, ", ")
	category := ""
	reported := false // Python's None: under a heading already reported
	var current []string
	inEntry := false
	currentCategory := ""
	currentLine := 0
	blanks := 0

	flush := func() {
		if !inEntry {
			return
		}
		text := strings.TrimRightFunc(strings.Join(current, "\n"), pytext.IsSpace)
		if text == "" {
			problems = append(problems, strconv.Itoa(currentLine)+": an empty bullet")
		} else {
			entries = append(entries, Entry{IDHint(text), currentCategory, text})
		}
		inEntry = false
	}

	for offset, line := range strings.Split(body, "\n") {
		number := strconv.Itoa(firstLine + offset)
		if pytext.Strip(line) == "" {
			blanks++
			continue
		}
		if strings.HasPrefix(line, "#") {
			flush()
			blanks = 0
			heading, isHeading := categoryHeading(line)
			switch {
			case len(categories) == 0:
				problems = append(problems, number+": "+pytext.Repr(pytext.Strip(line))+
					" is a subsection heading, but this project configures no changelog_categories")
				reported = true
			case isHeading && slices.Contains(categories, heading):
				category, reported = heading, false
			default:
				problems = append(problems, number+": "+pytext.Repr(pytext.Strip(line))+
					" is not a `### CATEGORY` heading for one of the configured categories: "+names)
				reported = true
			}
			continue
		}
		if strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") {
			flush()
			if len(categories) > 0 && !reported && category == "" {
				problems = append(problems, number+": a bullet before any `### CATEGORY` heading")
			}
			current, inEntry, currentLine = []string{line[2:]}, true, firstLine+offset
			currentCategory = ""
			if !reported {
				currentCategory = category
			}
			blanks = 0
			continue
		}
		if inEntry && (line[0] == ' ' || line[0] == '\t' || blanks == 0) {
			for range blanks {
				current = append(current, "")
			}
			if rest, ok := strings.CutPrefix(line, "  "); ok {
				current = append(current, rest)
			} else {
				current = append(current, strings.TrimLeftFunc(line, pytext.IsSpace))
			}
			blanks = 0
			continue
		}
		flush()
		blanks = 0
		problems = append(problems, number+": "+pytext.Repr(pytext.Strip(line))+" is not a bullet or a heading")
	}
	flush()
	return entries, problems
}

// span is the index of the heading line and of the line its section ends at.
// The heading matches a whole line (a trailing carriage return aside). The
// section runs to the next heading of the same or a higher level, or to the end
// of the text.
func span(lines []string, heading string) (at, end int, ok bool) {
	level := len(heading) - len(strings.TrimLeft(heading, "#"))
	for at, line := range lines {
		if strings.TrimRight(line, "\r") != heading {
			continue
		}
		for end := at + 1; end < len(lines); end++ {
			if endsSection(lines[end], level) {
				return at, end, true
			}
		}
		return at, len(lines), true
	}
	return 0, 0, false
}

// endsSection is Python's re.match(r"#{1,LEVEL}(\s|$)", line).
func endsSection(line string, level int) bool {
	hashes := len(line) - len(strings.TrimLeft(line, "#"))
	if hashes < 1 || hashes > level {
		return false
	}
	rest := line[hashes:]
	if rest == "" {
		return true
	}
	r, _ := utf8.DecodeRuneInString(rest)
	return pytext.IsSpace(r)
}

// UnreleasedBody is the text between the Unreleased heading and the next
// section, and the file line of its first line; ok is false when no line is
// the heading.
func UnreleasedBody(text, heading string) (body string, firstLine int, ok bool) {
	lines := strings.Split(text, "\n")
	at, end, ok := span(lines, heading)
	if !ok {
		return "", 0, false
	}
	return strings.Join(lines[at+1:end], "\n"), at + 2, true
}

// ReplaceUnreleased is text with the Unreleased body replaced by body (from
// FormatUnreleased).
func ReplaceUnreleased(text, heading, body string) (string, error) {
	lines := strings.Split(text, "\n")
	at, end, ok := span(lines, heading)
	if !ok {
		return "", changelogError("no line is exactly " + pytext.Repr(heading))
	}
	out := slices.Concat(lines[:at+1], strings.Split(body, "\n"), lines[end:])
	return strings.Join(out, "\n"), nil
}
