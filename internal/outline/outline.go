// Package outline reads the markdown outline `slicer import` accepts, as
// Python's outline.py. It only parses: no I/O, no ids, no state. It turns
// text into a preamble and ItemSpecs and reports text it cannot read as code
// outline; applying the specs is ops.ApplyOutline.
//
// The shape: a `# ` line is a document title and is ignored; prose before the
// first item is the roadmap preamble; `## TITLE` opens an item; `key: value`
// lines directly under it set its keys; prose after the keys and before the
// first `###` is the slice's lead, in blank-line-separated paragraphs; each
// `### HEADING` is a section of the slice. HTML comments are stripped first.
package outline

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
)

// Keys are the keys an entry may carry, in the order an unknown-key error
// lists them. Anything else is refused: a silently ignored key is an item
// that quietly lost its size.
var Keys = []string{"key", "short_title", "size", "tree", "trees", "findings", "status", "release_target", "pass",
	"wave", "group", "depends", "discovered_from", "parent", "importance", "urgency", "effort"}

// listKeys add to a list instead of setting one value.
var listKeys = []string{"tree", "trees", "depends"}

// comment is Python's COMMENT_RE, (?s)<!--.*?-->.
var comment = regexp.MustCompile(`(?s)<!--.*?-->`)

// Section is one `###` section of an entry.
type Section struct{ Heading, Body string }

// ItemSpec is one `##` entry, before it is reconciled against state.
type ItemSpec struct {
	Title string
	// Line is the entry's heading line, counted after comments are stripped.
	Line                  int
	Key, ShortTitle, Size string
	Trees                 []string
	Findings              string
	DiscoveredFrom        string
	// Parent is an existing item id or the title of an entry; ops decides.
	Parent  string
	Status  string
	PassKey string
	// Wave is the planned wave inside the release target, >= 1, or nil.
	Wave *int
	// UsedPassKey says the release target was spelled with the deprecated
	// `pass:` key, so the importer can say so once.
	UsedPassKey bool
	Group       string
	// Depends holds one raw value per `depends:` line, in order and not yet
	// split on commas; ops resolves them against the known titles.
	Depends             []string
	Importance, Urgency int
	Effort              *int
	Lead                []string
	Sections            []Section
}

// HasSlice reports whether the entry has sections or lead prose, so import
// gives it a slice file.
func (s *ItemSpec) HasSlice() bool { return len(s.Sections) > 0 || len(s.Lead) > 0 }

// Parsed is one outline file: the roadmap preamble, then the items.
type Parsed struct {
	Preamble string
	Items    []*ItemSpec
}

func outlineError(format string, args ...any) error {
	return &serr.SlicerError{Code: "outline", Message: fmt.Sprintf(format, args...)}
}

// SplitList splits on commas, strips each piece and drops blank ones.
func SplitList(value string) []string {
	out := []string{}
	for _, part := range strings.Split(value, ",") {
		if p := pytext.Strip(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Blocks joins lines into blank-line-separated paragraphs, dropping blanks.
func Blocks(lines []string) []string {
	out := []string{}
	var current []string
	for _, line := range lines {
		if pytext.Strip(line) == "" {
			if len(current) > 0 {
				out = append(out, strings.Join(current, "\n"))
				current = nil
			}
			continue
		}
		current = append(current, line)
	}
	if len(current) > 0 {
		out = append(out, strings.Join(current, "\n"))
	}
	return out
}

// keyLine matches Python's KEY_RE, ^(?P<key>[a-z][a-z_-]*)\s*:\s*(?P<value>.*)$,
// where \s is Python's Unicode whitespace. The value comes back unstripped.
func keyLine(line string) (key, value string, ok bool) {
	n := 0
	for n < len(line) && (line[n] >= 'a' && line[n] <= 'z' || n > 0 && (line[n] == '_' || line[n] == '-')) {
		n++
	}
	if n == 0 {
		return "", "", false
	}
	rest := strings.TrimLeftFunc(line[n:], pytext.IsSpace)
	if !strings.HasPrefix(rest, ":") {
		return "", "", false
	}
	return line[:n], rest[1:], true
}

// fenceOpen matches an opening code fence at column 0, as check's fenceOpen.
var fenceOpen = regexp.MustCompile("^(`{3,}|~{3,})")

// fenceState is the fence after line is appended to the buffer: the opener
// when line opens one, "" when it closes the open one (a line of only its
// character, at least as long), else fence unchanged.
func fenceState(fence, line string) string {
	if fence == "" {
		return fenceOpen.FindString(line)
	}
	if text := pytext.Strip(line); strings.HasPrefix(text, fence) && strings.Trim(text, fence[:1]) == "" {
		return ""
	}
	return fence
}

// Parse turns outline markdown into a preamble and specs, or says what is
// wrong as code outline, naming path and, where there is one, the line.
func Parse(text, path string) (*Parsed, error) {
	if strings.Contains(text, "\r") {
		return nil, outlineError("%s: CRLF line endings; convert to LF first", path)
	}
	text = comment.ReplaceAllString(text, "")
	lines := strings.Split(text, "\n")

	var specs []*ItemSpec
	var preamble []string
	var current *ItemSpec
	// Keys come first, then lead prose, then sections. Once prose or a
	// section has started, a key line is just text.
	phase := "keys"
	var section *Section
	var buffer []string
	// fence is the opener of the fenced block the buffer is inside, or "".
	fence := ""

	closeSection := func() {
		if section != nil && current != nil {
			section.Body = strings.Trim(strings.Join(buffer, "\n"), "\n")
			current.Sections = append(current.Sections, *section)
		}
		section, buffer, fence = nil, nil, ""
	}
	closeLead := func() {
		if current != nil && len(buffer) > 0 {
			current.Lead = append(current.Lead, Blocks(buffer)...)
		}
		buffer, fence = nil, ""
	}

	for i, line := range lines {
		n := i + 1
		if fence != "" && current != nil {
			// Inside a fenced block every line is body text, headings included.
			buffer = append(buffer, line)
			fence = fenceState(fence, line)
			continue
		}
		if strings.HasPrefix(line, "## ") && !strings.HasPrefix(line, "### ") {
			if section != nil {
				closeSection()
			} else {
				closeLead()
			}
			title := pytext.Strip(line[3:])
			if title == "" {
				return nil, outlineError("%s:%d: '##' with no title", path, n)
			}
			current = &ItemSpec{Title: title, Line: n, Importance: 2, Urgency: 2}
			specs = append(specs, current)
			phase = "keys"
			continue
		}
		if strings.HasPrefix(line, "### ") {
			if current == nil {
				return nil, outlineError("%s:%d: '###' section before any '##' item", path, n)
			}
			if section != nil {
				closeSection()
			} else {
				closeLead()
			}
			heading := pytext.Strip(line[4:])
			if heading == "" {
				return nil, outlineError("%s:%d: '###' with no heading", path, n)
			}
			section = &Section{Heading: heading}
			phase = "sections"
			continue
		}
		if strings.HasPrefix(line, "# ") {
			// A document title, ignored so a generated outline may carry one.
			if current != nil && phase != "sections" {
				return nil, outlineError("%s:%d: '# ' heading inside item %s; use '##' for an item",
					path, n, pytext.Repr(current.Title))
			}
			continue
		}
		if current == nil {
			preamble = append(preamble, line)
			continue
		}
		if phase == "keys" {
			if pytext.Strip(line) == "" {
				continue
			}
			key, value, ok := keyLine(line)
			if !ok {
				// The key block is over; this is lead prose.
				phase = "lead"
				buffer = append(buffer, line)
				fence = fenceState(fence, line)
				continue
			}
			if !slices.Contains(Keys, key) {
				return nil, outlineError("%s:%d: unknown key %s; known: %s", path, n, pytext.Repr(key),
					strings.Join(Keys, ", "))
			}
			if err := assign(current, key, pytext.Strip(value), path, n); err != nil {
				return nil, err
			}
			continue
		}
		buffer = append(buffer, line)
		fence = fenceState(fence, line)
	}
	if section != nil {
		closeSection()
	} else {
		closeLead()
	}
	if len(specs) == 0 {
		return nil, outlineError("%s: no items; an item is a '## ' heading", path)
	}
	return &Parsed{Preamble: pytext.Strip(strings.Join(preamble, "\n")), Items: specs}, nil
}

// assign sets one key line's stripped value on spec, as Python's _assign.
func assign(spec *ItemSpec, key, value, path string, line int) error {
	if key == "depends" {
		// Kept whole: only ops knows the titles that tell a comma inside a
		// title from one between two. A line naming nothing adds nothing.
		if len(SplitList(value)) > 0 {
			spec.Depends = append(spec.Depends, value)
		}
		return nil
	}
	if slices.Contains(listKeys, key) {
		spec.Trees = append(spec.Trees, SplitList(value)...)
		return nil
	}
	if value == "" {
		return outlineError("%s:%d: %s has no value", path, line, pytext.Repr(key))
	}
	if key == "key" && spec.Key != "" {
		return outlineError("%s:%d: key may appear only once per item", path, line)
	}
	switch key {
	case "pass", "release_target":
		if spec.PassKey != "" && spec.PassKey != value {
			return outlineError("%s:%d: release_target and pass name different values (%s and %s); "+
				"`pass` is the old name for release_target, give one", path, line, pytext.Repr(spec.PassKey), pytext.Repr(value))
		}
		spec.PassKey = value
		spec.UsedPassKey = spec.UsedPassKey || key == "pass"
	case "wave":
		n, ok := asciiInt(value)
		if !ok || n < 1 {
			return outlineError("%s:%d: wave must be an integer >= 1, not %s", path, line, pytext.Repr(value))
		}
		spec.Wave = &n
	case "importance", "urgency", "effort":
		if value != "1" && value != "2" && value != "3" {
			return outlineError("%s:%d: %s must be 1, 2 or 3, not %s", path, line, key, pytext.Repr(value))
		}
		n := int(value[0] - '0')
		switch key {
		case "importance":
			spec.Importance = n
		case "urgency":
			spec.Urgency = n
		default:
			spec.Effort = &n
		}
	case "key":
		spec.Key = value
	case "short_title":
		spec.ShortTitle = value
	case "size":
		spec.Size = value
	case "findings":
		spec.Findings = value
	case "status":
		spec.Status = value
	case "group":
		spec.Group = value
	case "discovered_from":
		spec.DiscoveredFrom = value
	case "parent":
		spec.Parent = value
	}
	return nil
}

// asciiInt is Python's value.isascii() and value.isdigit() then int(value).
// A number too large for an int is not one this port can store.
func asciiInt(value string) (int, bool) {
	if value == "" {
		return 0, false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(value)
	return n, err == nil
}
