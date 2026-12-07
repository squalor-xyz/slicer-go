// Package legacy reads a hand-written markdown slice tree, as Python's
// slicer.legacy: the index (README.md) and the slice files beside and below
// it. It is pure: text in, structured values out, no I/O.
//
// Each Parse has an inverse Emit, and the RoundTrip functions refuse a
// document unless emitting what was parsed reproduces it byte for byte, so a
// document slicer cannot reproduce is never half-imported. The emitters exist
// for that proof; they are not a command.
package legacy

import (
	"fmt"
	"regexp"
	"strings"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
)

// The two lines that open an index table.
const (
	TableHeader = "| # | Slice | Size | Trees | Findings | Status |"
	TableSep    = "|---|---|---|---|---|---|"
)

const (
	space    = `[` + pytext.SpaceClass + `]`
	nonSpace = `[^` + pytext.SpaceClass + `]`
	metaMark = "**Findings:**"
)

var (
	h1RE      = regexp.MustCompile(`^# (` + nonSpace + `+) — (.+)$`)
	itemRowRE = regexp.MustCompile(`^\[([^\]]+)\]\([^)]+\)$`)
	// The middot also occurs inside a field value, so the metadata line is
	// anchored on its bold keys and never split on the separator.
	metaRE = regexp.MustCompile(`^\*\*Findings:\*\*(.*?)` +
		space + `*·` + space + `*\*\*Size:` + space + `*([A-Z]+)\*\*(.*?)` +
		space + `*·` + space + `*\*\*(Trees?):\*\*(.*)$`)
	flagRE = regexp.MustCompile("`\\[([^\\]]+)\\]`")
)

func refuse(format string, args ...any) error {
	return &serr.SlicerError{Code: "legacy_format", Message: fmt.Sprintf(format, args...)}
}

// Flags returns the names of the `[NAME]` flags in s.
func Flags(s string) []string {
	var flags []string
	for _, m := range flagRE.FindAllStringSubmatch(s, -1) {
		flags = append(flags, m[1])
	}
	return flags
}

// StripFlags returns s without its `[NAME]` flags.
func StripFlags(s string) string { return flagRE.ReplaceAllString(s, "") }

// Row is one line of an index table: six cells, either a slice row or a
// phase-group label row.
type Row struct{ Cells []string }

// Item returns the id of a slice row, whose first cell is [ID](link); a
// group row has none.
func (r Row) Item() (string, bool) {
	m := itemRowRE.FindStringSubmatch(r.Cells[0])
	if m == nil {
		return "", false
	}
	return m[1], true
}

// emit writes an empty cell as "| |", as the source format spells it.
func (r Row) emit() string {
	var b strings.Builder
	b.WriteByte('|')
	for _, cell := range r.Cells {
		if cell != "" {
			b.WriteString(" " + cell)
		}
		b.WriteString(" |")
	}
	return b.String()
}

// Table is the rows under one table header.
type Table struct{ Rows []Row }

// Chunk is a run of the index: a table, or (Table nil) lines of prose.
type Chunk struct {
	Table *Table
	Lines []string
}

// Index is the index document as an ordered run of prose and tables.
type Index struct{ Chunks []Chunk }

// Tables returns the tables in document order.
func (ix *Index) Tables() []Table {
	var tables []Table
	for _, chunk := range ix.Chunks {
		if chunk.Table != nil {
			tables = append(tables, *chunk.Table)
		}
	}
	return tables
}

// Emit writes the document back.
func (ix *Index) Emit() string {
	var lines []string
	for _, chunk := range ix.Chunks {
		if chunk.Table == nil {
			lines = append(lines, chunk.Lines...)
			continue
		}
		lines = append(lines, TableHeader, TableSep)
		for _, row := range chunk.Table.Rows {
			lines = append(lines, row.emit())
		}
	}
	return strings.Join(lines, "\n")
}

// Section is a "## " heading of a slice file and its body.
type Section struct{ Heading, Body string }

// Slice is one slice file: the heading, the paragraphs before and after the
// metadata line, and the sections in order.
type Slice struct {
	ID, Title     string
	Lead          []string
	Meta, Depends string
	Notes         []string
	Sections      []Section
}

// Emit writes the file back.
func (s *Slice) Emit() string {
	meta := s.Meta
	if s.Depends != "" {
		meta += "\n" + s.Depends
	}
	parts := []string{"# " + s.ID + " — " + s.Title}
	parts = append(parts, s.Lead...)
	if meta != "" {
		parts = append(parts, meta)
	}
	parts = append(parts, s.Notes...)
	for _, section := range s.Sections {
		part := "## " + section.Heading
		if section.Body != "" {
			part += "\n\n" + section.Body
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, "\n\n") + "\n"
}

// blocks groups lines into blank-line-separated paragraphs.
func blocks(lines []string) []string {
	var out, current []string
	for _, line := range lines {
		if pytext.Strip(line) != "" {
			current = append(current, line)
		} else if len(current) > 0 {
			out = append(out, strings.Join(current, "\n"))
			current = nil
		}
	}
	if len(current) > 0 {
		out = append(out, strings.Join(current, "\n"))
	}
	return out
}

// ParseSlice parses one slice file; path names it in the legacy_format
// errors.
func ParseSlice(text, path string) (*Slice, error) {
	if strings.Contains(text, "\r") {
		return nil, refuse("%s: CRLF line endings; convert to LF first", path)
	}
	if !strings.HasSuffix(text, "\n") {
		return nil, refuse("%s: no final newline", path)
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	h1 := h1RE.FindStringSubmatch(lines[0])
	if h1 == nil {
		return nil, refuse("%s: first line is not '# <id> — <title>'; "+
			"an em dash (U+2014) is required (see docs/migrate-format.md)", path)
	}
	first := 0
	for first < len(lines) && !strings.HasPrefix(lines[first], "## ") {
		first++
	}
	head := blocks(lines[1:first])
	at, metas := 0, 0
	for i, block := range head {
		if strings.HasPrefix(block, metaMark) {
			at, metas = i, metas+1
		}
	}
	if metas != 1 {
		return nil, refuse("%s: expected exactly one '%s' block, found %d", path, metaMark, metas)
	}
	meta := strings.Split(head[at], "\n")
	s := &Slice{ID: h1[1], Title: h1[2], Lead: head[:at], Meta: meta[0], Notes: head[at+1:]}
	allowed := 1
	if len(meta) > 1 && strings.HasPrefix(meta[1], "**Depends on:**") {
		s.Depends, allowed = meta[1], 2
	}
	if len(meta) > allowed {
		return nil, refuse("%s: unexpected extra lines in the '%s' block", path, metaMark)
	}
	for i := first; i < len(lines); {
		j := i + 1
		for j < len(lines) && !strings.HasPrefix(lines[j], "## ") {
			j++
		}
		s.Sections = append(s.Sections, Section{
			Heading: lines[i][len("## "):],
			Body:    strings.Trim(strings.Join(lines[i+1:j], "\n"), "\n"),
		})
		i = j
	}
	return s, nil
}

// ParseIndex parses the index document; path names it in the legacy_format
// errors.
func ParseIndex(text, path string) (*Index, error) {
	if strings.Contains(text, "\r") {
		return nil, refuse("%s: CRLF line endings; convert to LF first", path)
	}
	lines := strings.Split(text, "\n")
	ix := &Index{}
	var prose []string
	flush := func() {
		if len(prose) > 0 {
			ix.Chunks = append(ix.Chunks, Chunk{Lines: prose})
			prose = nil
		}
	}
	for i := 0; i < len(lines); {
		if lines[i] != TableHeader || i+1 >= len(lines) || lines[i+1] != TableSep {
			prose = append(prose, lines[i])
			i++
			continue
		}
		flush()
		table := &Table{}
		for i += 2; i < len(lines) && strings.HasPrefix(lines[i], "|"); i++ {
			row, err := parseRow(lines[i], path, i+1)
			if err != nil {
				return nil, err
			}
			table.Rows = append(table.Rows, row)
		}
		ix.Chunks = append(ix.Chunks, Chunk{Table: table})
	}
	flush()
	return ix, nil
}

func parseRow(line, path string, number int) (Row, error) {
	inner := pytext.Strip(line)
	if !strings.HasPrefix(inner, "|") || !strings.HasSuffix(inner, "|") {
		return Row{}, refuse("%s:%d: table row is not pipe-delimited", path, number)
	}
	// A lone "|" both opens and closes the row and has nothing between.
	between := ""
	if len(inner) > 1 {
		between = inner[1 : len(inner)-1]
	}
	cells := strings.Split(between, "|")
	if len(cells) != 6 {
		return Row{}, refuse("%s:%d: expected 6 cells, found %d (a cell may contain a '|')", path, number, len(cells))
	}
	for i := range cells {
		cells[i] = pytext.Strip(cells[i])
	}
	return Row{Cells: cells}, nil
}

// Meta is the bold metadata line of a slice file.
type Meta struct {
	Findings, Size string
	Flags          []string
	TreesPlural    bool
	Trees          string
}

// ParseMeta splits the metadata line; path names its slice in the error.
func ParseMeta(line, path string) (Meta, error) {
	m := metaRE.FindStringSubmatch(line)
	if m == nil {
		return Meta{}, refuse("%s: cannot parse metadata line: %s", path, pytext.Repr(line))
	}
	return Meta{
		Findings:    pytext.Strip(m[1]),
		Size:        m[2],
		Flags:       Flags(m[3]),
		TreesPlural: m[4] == "Trees",
		Trees:       pytext.Strip(m[5]),
	}, nil
}

// Mismatch is the refusal of a document that does not round-trip: the text
// read and what emitting its parse gives.
type Mismatch struct{ Path, Original, Emitted string }

func (m *Mismatch) Error() string { return m.Path + ": does not round-trip" }

// RoundTripSlice is ParseSlice, refusing with a *Mismatch a file that
// emitting would not reproduce.
func RoundTripSlice(text, path string) (*Slice, error) {
	s, err := ParseSlice(text, path)
	if err != nil {
		return nil, err
	}
	if again := s.Emit(); again != text {
		return nil, &Mismatch{Path: path, Original: text, Emitted: again}
	}
	return s, nil
}

// RoundTripIndex is ParseIndex, refusing with a *Mismatch a document that
// emitting would not reproduce.
func RoundTripIndex(text, path string) (*Index, error) {
	ix, err := ParseIndex(text, path)
	if err != nil {
		return nil, err
	}
	if again := ix.Emit(); again != text {
		return nil, &Mismatch{Path: path, Original: text, Emitted: again}
	}
	return ix, nil
}
