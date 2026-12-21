// Package refs finds `path:line` references in slice text and says whether
// they still hold, as Python's refs.py.
//
// Slice specs cite code as `path:N` or `path:A-B`. A reference is checkable
// when a backticked identifier stands next to it on the same line, for
// example "`OpenAsync` (`Open.cs:60`)": if the cited line still names that
// identifier the reference is fine, and if not, a search of the file can
// usually say where it went. A reference inside a fenced code block, or on a
// line marked `<!-- example -->`, is an example and is not checked. A path
// that leaves the project root is never read: it is reported as outside_root,
// which needs no attention (adj 18).
//
// Find is the pure half, text in and references out, like the outline
// parser. Checker is the half that reads the project's files. Neither
// mutates anything: rewriting a slice goes through ops.FixRefs.
//
// Python's regular expressions use lookbehind and lookahead, which Go's
// regexp lacks, so the reference pattern is matched by hand here with the
// same backtracking outcome. Python's \w and \d are Unicode classes: \w is a
// letter, a number or an underscore, and \d a decimal digit (category Nd).
// Offsets (Ref.Begin, Ref.Stop) are byte offsets into the text, where Python
// counts code points; they are only used to rewrite that same text.
package refs

import (
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
)

// The statuses a check reaches.
const (
	OK              = "ok"
	Unanchored      = "unanchored"
	MissingFile     = "missing_file"
	AmbiguousPath   = "ambiguous_path"
	OutOfRange      = "out_of_range"
	Moved           = "moved"
	AmbiguousSymbol = "ambiguous_symbol"
	SymbolGone      = "symbol_gone"
	OutsideRoot     = "outside_root"
)

// Statuses is every status in a fixed order: the key order of a report's
// counts.
var Statuses = []string{OK, Unanchored, MissingFile, AmbiguousPath, OutOfRange, Moved, AmbiguousSymbol, SymbolGone, OutsideRoot}

// Clean reports whether a reference in status needs no attention; every
// other status is drift. A reference that leaves the root is not checked, so
// it needs no attention either (adj 18).
func Clean(status string) bool {
	return status == OK || status == Unanchored || status == OutsideRoot
}

// example marks a line whose references are examples, not references.
const example = "<!-- example -->"

var (
	// extension is a real file extension: it keeps `12:30` and `v1.2:3` out.
	extension = regexp.MustCompile(`\.[A-Za-z0-9]*[A-Za-z][A-Za-z0-9]*$`)
	span      = regexp.MustCompile("`([^`\n]+)`")
	// identifier is Python's _IDENTIFIER with \w as a Unicode word character.
	identifier = regexp.MustCompile(`^[A-Za-z_][\p{L}\p{N}_]*(?:(?:\.|::|#)[A-Za-z_][\p{L}\p{N}_]*)*(?:\(\))?$`)
	component  = regexp.MustCompile(`\.|::|#`)
	// joinedGap is the text that joins a backticked name to a reference: spaces,
	// parentheses, commas and colons, with at most one whole word at or in.
	joinedGap = regexp.MustCompile(`^[ (),:]*(?:(?:at|in)[ (),:]*)?$`)
	// fileExtensions end a dotted span that is a file name, not a qualified
	// symbol; a bare multi-dot name must end in one of them to be a path.
	fileExtensions = strings.Fields("c cc cpp cs css csv go h hpp html java js json jsx kt md php py rb rs sh sql swift toml " +
		"ts tsx txt xml yaml yml")
)

// isWord is Python's \w for a str pattern.
func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) }

// isDigit is Python's \d for a str pattern: a Unicode decimal digit.
func isDigit(r rune) bool { return unicode.IsDigit(r) }

// isPathRune is a character of a path component, Python's [\w.+@-].
func isPathRune(r rune) bool { return isWord(r) || strings.ContainsRune(".+@-", r) }

// digitValue is a decimal digit's value. Unicode lays each decimal digit set
// out as ten consecutive code points, zero first, and consecutive sets
// follow one another whole, so the offset from the start of the run of
// digits, modulo ten, is the value.
func digitValue(r rune) int {
	start := r
	for start > 0 && isDigit(start-1) {
		start--
	}
	return int(r-start) % 10
}

// number is Python's int() of a run of decimal digits; one too large for an
// int saturates, which the range checks then report as out of range.
func number(digits string) int {
	n := 0
	for _, r := range digits {
		d := digitValue(r)
		if n > (math.MaxInt-d)/10 {
			return math.MaxInt
		}
		n = n*10 + d
	}
	return n
}

// Ref is one `path:N` or `path:A-B` found in a text. Begin and Stop bound
// the numbers (`~60-75`) in that text, so a rewrite changes only them and
// leaves the path as the author spelled it.
type Ref struct {
	Path   string
	Start  int
	End    *int
	Approx bool
	// Anchor is the backticked identifier the reference follows, or nil.
	Anchor *string
	// Line is the 1-based line of the text the reference is on.
	Line        int
	Begin, Stop int
}

// Symbol is what a check searches for: the last component of a qualified
// anchor, or "" without one.
func (r *Ref) Symbol() string {
	if r.Anchor == nil {
		return ""
	}
	parts := component.Split(strings.TrimSuffix(*r.Anchor, "()"), -1)
	return parts[len(parts)-1]
}

// Numbers is the numbers as written, or moved so the range starts at start
// when start is not nil.
func (r *Ref) Numbers(start *int) string {
	first := r.Start
	if start != nil {
		first = *start
	}
	text := strconv.Itoa(first)
	if r.Approx {
		text = "~" + text
	}
	if r.End != nil {
		text += "-" + strconv.Itoa(*r.End+first-r.Start)
	}
	return text
}

// Written is the reference as path:numbers, moved as Numbers says.
func (r *Ref) Written(start *int) string { return r.Path + ":" + r.Numbers(start) }

// identifierSpan reports whether a backticked span can anchor a reference:
// an identifier, and not a dotted file name.
func identifierSpan(s string) bool {
	if !identifier.MatchString(s) {
		return false
	}
	parts := component.Split(s, -1)
	return !(strings.Contains(s, ".") && slices.Contains(fileExtensions, parts[len(parts)-1]))
}

// isPath reports whether path can name a file. It needs a real extension,
// and a bare name with several dots (`api.example.com`, `DataBall.Open.cs`)
// needs a known file extension, which keeps `host.name:port` out while
// `Foo.Bar.cs:60` stays in.
func isPath(path string) bool {
	name := path[strings.LastIndex(path, "/")+1:]
	if !extension.MatchString(name) {
		return false
	}
	ext := strings.ToLower(name[strings.LastIndex(name, ".")+1:])
	return strings.Contains(path, "/") || strings.Count(name, ".") < 2 || slices.Contains(fileExtensions, ext)
}

// match is one reference pattern match in a line, as byte offsets: the
// path, the tilde (-1 when absent), the start and end digits (end -1 when
// absent), and the match end.
type match struct {
	start, pathEnd, tilde, digits, digitsEnd, endDigits, endDigitsEnd, stop int
}

// runeAt decodes the rune at i, or utf8.RuneError with width 0 at the end.
func runeAt(s string, i int) (rune, int) {
	if i >= len(s) {
		return utf8.RuneError, 0
	}
	return utf8.DecodeRuneInString(s[i:])
}

// digitsFrom returns the end of the run of decimal digits starting at i.
func digitsFrom(s string, i int) int {
	for {
		r, w := runeAt(s, i)
		if w == 0 || !isDigit(r) {
			return i
		}
		i += w
	}
}

// notFollowed is the lookahead (?!\w|:\d) at i.
func notFollowed(s string, i int) bool {
	r, w := runeAt(s, i)
	if w == 0 {
		return true
	}
	if isWord(r) {
		return false
	}
	if r == ':' {
		if next, nw := runeAt(s, i+w); nw > 0 && isDigit(next) {
			return false
		}
	}
	return true
}

// matchAt tries Python's _REF at byte offset i of line, after the lookbehind
// passed: a path, ':', an optional '~', digits, and an optional '-' and
// digits, not followed by a word character or ':' and a digit. A path is
// components of [\w.+@-] joined by '/'.
func matchAt(line string, i int) (match, bool) {
	j := i
	for {
		seg := j
		for {
			r, w := runeAt(line, j)
			if w == 0 || !isPathRune(r) {
				break
			}
			j += w
		}
		if j == seg {
			// An empty component: back off the '/' that led here.
			if seg == i {
				return match{}, false
			}
			j = seg - 1
			break
		}
		if r, _ := runeAt(line, j); r != '/' {
			break
		}
		j++
	}
	m := match{start: i, pathEnd: j, tilde: -1, endDigits: -1, endDigitsEnd: -1}
	if r, _ := runeAt(line, j); r != ':' {
		return match{}, false
	}
	j++
	if r, _ := runeAt(line, j); r == '~' {
		m.tilde = j
		j++
	}
	m.digits = j
	m.digitsEnd = digitsFrom(line, j)
	if m.digitsEnd == j {
		return match{}, false
	}
	if r, _ := runeAt(line, m.digitsEnd); r == '-' {
		if end := digitsFrom(line, m.digitsEnd+1); end > m.digitsEnd+1 && notFollowed(line, end) {
			m.endDigits, m.endDigitsEnd, m.stop = m.digitsEnd+1, end, end
			return m, true
		}
	}
	if !notFollowed(line, m.digitsEnd) {
		return match{}, false
	}
	m.stop = m.digitsEnd
	return m, true
}

// refMatches is Python's _REF.finditer over one line: a match may start only
// where the character before it is none of [\w.+@/:~-].
func refMatches(line string) []match {
	var out []match
	prev := rune(-1)
	for i := 0; i < len(line); {
		r, w := runeAt(line, i)
		if prev < 0 || !(isPathRune(prev) || strings.ContainsRune("/:~", prev)) {
			if m, ok := matchAt(line, i); ok {
				out = append(out, m)
				last, _ := utf8.DecodeLastRuneInString(line[:m.stop])
				prev, i = last, m.stop
				continue
			}
		}
		prev = r
		i += w
	}
	return out
}

// fenceOpen is Python's _FENCE: up to three spaces, then three or more
// backticks with no backtick after the run, or three or more tildes. It
// returns the run, or "".
func fenceOpen(line string) string {
	i := 0
	for i < 3 && i < len(line) && line[i] == ' ' {
		i++
	}
	if i >= len(line) || (line[i] != '`' && line[i] != '~') {
		return ""
	}
	c, j := line[i], i
	for j < len(line) && line[j] == c {
		j++
	}
	if j-i < 3 || (c == '`' && strings.Contains(line[j:], "`")) {
		return ""
	}
	return line[i:j]
}

// fenceClose is Python's _CLOSE: up to three spaces, three or more backticks
// or tildes, then only spaces and tabs. It returns the run, or "".
func fenceClose(line string) string {
	i := 0
	for i < 3 && i < len(line) && line[i] == ' ' {
		i++
	}
	if i >= len(line) || (line[i] != '`' && line[i] != '~') {
		return ""
	}
	c, j := line[i], i
	for j < len(line) && line[j] == c {
		j++
	}
	if j-i < 3 || strings.Trim(line[j:], " \t") != "" {
		return ""
	}
	return line[i:j]
}

// Find returns every reference in text, in order, with the anchor each one
// has.
//
// The anchor is the nearest backticked identifier before the reference on
// the same line, when the text between them is joined: once the one backtick
// that opens the reference's own code span is dropped, that text holds only
// spaces, parentheses, commas and colons, plus at most one whole word that is
// at or in. An empty gap is joined. So "`Box` (`a.py:1`)" anchors a.py:1 to
// Box, while "`Box` then `--flag` `a.py:1`" and "`Box` is a.py:1" leave the
// reference without an anchor. A joined name is always checked, so an author
// who does not mean a backticked name as an anchor drops its backticks or
// marks the line as an example. A reference written inside backticks never
// anchors itself: its span holds a `:` and so is not an identifier.
//
// An example is not a reference, so it is not returned. A fenced code block
// is skipped whole: it opens on a run of three or more backticks or tildes
// (up to three spaces of indent; a backtick run's info string holds no
// backtick) and closes on a line of the same character, at least as long,
// with no text after the run. A fence that never closes runs to the end of
// text. Each line containing `<!-- example -->` is skipped too. Skipped
// lines still advance Line, Begin and Stop.
func Find(text string) []Ref {
	found := []Ref{}
	offset := 0
	fence := ""
	for number0, line := range strings.Split(text, "\n") {
		lineStart := offset
		offset += len(line) + 1
		if fence != "" {
			if closing := fenceClose(line); closing != "" && closing[0] == fence[0] && len(closing) >= len(fence) {
				fence = ""
			}
			continue
		}
		if opening := fenceOpen(line); opening != "" {
			fence = opening
			continue
		}
		if strings.Contains(line, example) {
			continue
		}
		var spans [][]int
		for _, loc := range span.FindAllStringSubmatchIndex(line, -1) {
			if identifierSpan(line[loc[2]:loc[3]]) {
				spans = append(spans, loc)
			}
		}
		for _, m := range refMatches(line) {
			path := line[m.start:m.pathEnd]
			if !isPath(path) {
				continue
			}
			var nearest []int
			for _, s := range spans {
				if s[1] <= m.start {
					nearest = s
				}
			}
			var anchor *string
			if nearest != nil && joinedGap.MatchString(strings.TrimSuffix(line[nearest[1]:m.start], "`")) {
				a := line[nearest[2]:nearest[3]]
				anchor = &a
			}
			ref := Ref{Path: path, Start: number(line[m.digits:m.digitsEnd]), Approx: m.tilde >= 0, Anchor: anchor,
				Line: number0 + 1, Begin: lineStart + m.digits, Stop: lineStart + m.stop}
			if m.tilde >= 0 {
				ref.Begin = lineStart + m.tilde
			}
			if m.endDigits >= 0 {
				end := number(line[m.endDigits:m.endDigitsEnd])
				ref.End = &end
			}
			found = append(found, ref)
		}
	}
	return found
}

// Finding is what a check concluded about one reference.
type Finding struct {
	Status string
	// File is the root-relative file the path resolved to, or "".
	File string
	// Found is the line the anchor moved to, or nil.
	Found *int
	// Paths are the candidates of an ambiguous path; Lines the lines of an
	// ambiguous symbol.
	Paths []string
	Lines []int
}

// WalkFiles returns the root-relative, slash-separated paths of the files
// under root, in a fixed order. It skips dot-directories, node_modules and
// symlinks. A directory's files come by name, then each of its
// subdirectories by name. A directory it cannot read is skipped.
func WalkFiles(root string) []string {
	var found []string
	var walk func(dir, rel string)
	walk = func(dir, rel string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		var dirs []string
		for _, e := range entries {
			name := e.Name()
			switch {
			case e.Type()&os.ModeSymlink != 0:
			case e.IsDir():
				if !strings.HasPrefix(name, ".") && name != "node_modules" {
					dirs = append(dirs, name)
				}
			default:
				found = append(found, rel+name)
			}
		}
		for _, name := range dirs {
			walk(filepath.Join(dir, name), rel+name+"/")
		}
	}
	walk(root, "")
	return found
}

// resolvePath makes path absolute and resolves the symlinks of the part of
// it that exists, as Python's Path.resolve().
func resolvePath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	rest := ""
	for dir := abs; ; dir = filepath.Dir(dir) {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(real, rest)
		}
		if filepath.Dir(dir) == dir {
			return abs
		}
		rest = filepath.Join(filepath.Base(dir), rest)
	}
}

// Checker resolves references against the files under a project root. Files
// and the basename index are read once per Checker, so a scan of many slices
// pays for each file and for the walk only once.
type Checker struct {
	root      string
	basenames map[string][]string
	files     map[string][]string
	unread    map[string]bool
}

// NewChecker returns a Checker for the files under root.
func NewChecker(root string) *Checker {
	return &Checker{root: resolvePath(root), files: map[string][]string{}, unread: map[string]bool{}}
}

// Resolve returns the file a path names: relative to the root, else by
// unique basename. With nothing matched, or several, the file is ""; the
// several come back as candidates. A path that leaves the root, joined
// lexically or once its symlinks are resolved, names no file and reports
// outside; nothing beyond the root is read.
func (c *Checker) Resolve(path string) (file string, candidates []string, outside bool) {
	joined := filepath.Join(c.root, filepath.FromSlash(path))
	if _, ok := relWithin(c.root, joined); !ok {
		return "", nil, true
	}
	full := resolvePath(joined)
	rel, ok := relWithin(c.root, full)
	if !ok {
		return "", nil, true
	}
	if info, err := os.Stat(full); err == nil && info.Mode().IsRegular() {
		return rel, nil, false
	}
	if strings.Contains(path, "/") {
		return "", nil, false
	}
	if c.basenames == nil {
		c.basenames = map[string][]string{}
		for _, f := range WalkFiles(c.root) {
			base := f[strings.LastIndex(f, "/")+1:]
			c.basenames[base] = append(c.basenames[base], f)
		}
	}
	matches := c.basenames[path]
	if len(matches) == 1 {
		return matches[0], nil, false
	}
	if len(matches) > 1 {
		return "", slices.Clone(matches), false
	}
	return "", nil, false
}

// relWithin returns the slash-separated path of p under root, and whether p
// is root or lies under it. It judges by the text of the two paths alone.
func relWithin(root, p string) (string, bool) {
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// lines reads a file's lines once: invalid UTF-8 replaced, split on "\n"
// with a final empty line dropped and each line's "\r" removed. A file it
// cannot read is nil.
func (c *Checker) lines(file string) []string {
	if c.unread[file] {
		return nil
	}
	if lines, ok := c.files[file]; ok {
		return lines
	}
	data, err := os.ReadFile(filepath.Join(c.root, filepath.FromSlash(file)))
	if err != nil {
		c.unread[file] = true
		return nil
	}
	lines := strings.Split(strings.ToValidUTF8(string(data), "�"), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for n := range lines {
		lines[n] = strings.TrimSuffix(lines[n], "\r")
	}
	c.files[file] = lines
	return lines
}

// hasWord reports whether word occurs in line with no word character on
// either side, as Python's (?<!\w)word(?!\w).
func hasWord(line, word string) bool {
	for i := 0; i <= len(line)-len(word); {
		at := strings.Index(line[i:], word)
		if at < 0 {
			return false
		}
		at += i
		before, _ := utf8.DecodeLastRuneInString(line[:at])
		after, _ := utf8.DecodeRuneInString(line[at+len(word):])
		if (at == 0 || !isWord(before)) && (at+len(word) == len(line) || !isWord(after)) {
			return true
		}
		_, w := utf8.DecodeRuneInString(line[at:])
		i = at + w
	}
	return false
}

// Check resolves a reference and says whether it still holds.
func (c *Checker) Check(ref *Ref) Finding {
	file, candidates, outside := c.Resolve(ref.Path)
	if outside {
		return Finding{Status: OutsideRoot}
	}
	if len(candidates) > 0 {
		return Finding{Status: AmbiguousPath, Paths: candidates}
	}
	var lines []string
	if file != "" {
		lines = c.lines(file)
	}
	if file == "" || lines == nil {
		return Finding{Status: MissingFile}
	}
	last := ref.Start
	if ref.End != nil {
		last = *ref.End
	}
	if ref.Start < 1 || last < ref.Start || last > len(lines) {
		return Finding{Status: OutOfRange, File: file}
	}
	symbol := ref.Symbol()
	if symbol == "" {
		return Finding{Status: Unanchored, File: file}
	}
	var hits []int
	for n, line := range lines {
		if hasWord(line, symbol) {
			hits = append(hits, n+1)
		}
	}
	for _, hit := range hits {
		if ref.Start <= hit && hit <= last {
			return Finding{Status: OK, File: file}
		}
	}
	if len(hits) == 0 {
		return Finding{Status: SymbolGone, File: file}
	}
	distance := func(hit int) int {
		if hit > ref.Start {
			return hit - ref.Start
		}
		return ref.Start - hit
	}
	nearest := distance(hits[0])
	for _, hit := range hits {
		nearest = min(nearest, distance(hit))
	}
	var closest []int
	for _, hit := range hits {
		if distance(hit) == nearest {
			closest = append(closest, hit)
		}
	}
	if len(closest) == 1 {
		if ref.End != nil && *ref.End+closest[0]-ref.Start > len(lines) {
			// The range cannot follow its anchor.
			return Finding{Status: OutOfRange, File: file}
		}
		found := closest[0]
		return Finding{Status: Moved, File: file, Found: &found}
	}
	return Finding{Status: AmbiguousSymbol, File: file, Lines: hits}
}

// The kinds of Place.
const (
	PlaceLead     = "lead"
	PlaceBoundary = "boundary"
	PlaceSection  = "section"
	PlaceNote     = "note"
)

// Place is one piece of an item's text that is scanned: a lead paragraph,
// the boundary, a section body or a note. Index is the paragraph, section or
// note position; Base is the line before its first line within Where.
type Place struct {
	Kind, Where string
	Index       int
	Text        string
	Base        int
}

// Rewritable reports whether a fix may rewrite the place: every place but a
// note.
func (p *Place) Rewritable() bool { return p.Kind != PlaceNote }

// Places returns where an item keeps text that may cite code, in reading
// order: the lead paragraphs, the boundary when set, each section, then
// each note. sl may be nil.
func Places(it *model.Item, sl *model.Slice) []Place {
	var found []Place
	if sl != nil {
		base := 0
		for at, paragraph := range sl.Lead {
			found = append(found, Place{Kind: PlaceLead, Where: "lead", Index: at, Text: paragraph, Base: base})
			base += strings.Count(paragraph, "\n") + 2
		}
		if sl.Boundary != "" {
			found = append(found, Place{Kind: PlaceBoundary, Where: "boundary", Text: sl.Boundary})
		}
		for at, section := range sl.Sections {
			found = append(found, Place{Kind: PlaceSection, Where: "section " + section.Heading, Index: at, Text: section.Body})
		}
	}
	for at, record := range it.NoteRecords {
		found = append(found, Place{Kind: PlaceNote, Where: "note " + strconv.Itoa(at+1), Index: at, Text: record.Text})
	}
	return found
}

// Located is a reference, where it was found and what the check said.
type Located struct {
	Item    string
	Place   Place
	Ref     Ref
	Finding Finding
	Fixed   bool
}

// Drift reports whether the reference still needs attention.
func (l *Located) Drift() bool { return !Clean(l.Finding.Status) && !l.Fixed }

func intOrNull(n *int) jsonio.Value {
	if n == nil {
		return jsonio.Null{}
	}
	return jsonio.Int(*n)
}

func stringOrNull(s string, set bool) jsonio.Value {
	if !set {
		return jsonio.Null{}
	}
	return jsonio.String(s)
}

// ToDict is the reference as a report lists it, in a fixed key order.
func (l *Located) ToDict() jsonio.Object {
	f := l.Finding
	var anchor jsonio.Value = jsonio.Null{}
	if l.Ref.Anchor != nil {
		anchor = jsonio.String(*l.Ref.Anchor)
	}
	var to jsonio.Value = jsonio.Null{}
	if f.Found != nil {
		to = jsonio.String(l.Ref.Written(f.Found))
	}
	paths := jsonio.Array{}
	for _, p := range f.Paths {
		paths = append(paths, jsonio.String(p))
	}
	lines := jsonio.Array{}
	for _, n := range f.Lines {
		lines = append(lines, jsonio.Int(n))
	}
	return jsonio.Object{
		{Key: "id", Value: jsonio.String(l.Item)},
		{Key: "where", Value: jsonio.String(l.Place.Where)},
		{Key: "line", Value: jsonio.Int(l.Place.Base + l.Ref.Line)},
		{Key: "ref", Value: jsonio.String(l.Ref.Written(nil))},
		{Key: "path", Value: jsonio.String(l.Ref.Path)},
		{Key: "file", Value: stringOrNull(f.File, f.File != "")},
		{Key: "start", Value: jsonio.Int(l.Ref.Start)},
		{Key: "end", Value: intOrNull(l.Ref.End)},
		{Key: "approx", Value: jsonio.Bool(l.Ref.Approx)},
		{Key: "anchor", Value: anchor},
		{Key: "status", Value: jsonio.String(f.Status)},
		{Key: "found", Value: intOrNull(f.Found)},
		{Key: "to", Value: to},
		{Key: "paths", Value: paths},
		{Key: "lines", Value: lines},
		{Key: "fixed", Value: jsonio.Bool(l.Fixed)},
	}
}

// Scan returns every reference in one item's text, checked. sl may be nil.
func Scan(it *model.Item, sl *model.Slice, c *Checker) []*Located {
	out := []*Located{}
	for _, place := range Places(it, sl) {
		for _, ref := range Find(place.Text) {
			out = append(out, &Located{Item: it.ID, Place: place, Ref: ref, Finding: c.Check(&ref)})
		}
	}
	return out
}

// Rewrite returns text with each moved reference's numbers replaced by the
// line its anchor moved to, nothing else touched.
func Rewrite(text string, moved []*Located) string {
	sorted := slices.Clone(moved)
	slices.SortStableFunc(sorted, func(a, b *Located) int { return b.Ref.Begin - a.Ref.Begin })
	for _, loc := range sorted {
		text = text[:loc.Ref.Begin] + loc.Ref.Numbers(loc.Finding.Found) + text[loc.Ref.Stop:]
	}
	return text
}
