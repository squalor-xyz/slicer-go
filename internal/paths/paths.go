package paths

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

var (
	// span is Python's _SPAN: one backticked run on a single line.
	span = regexp.MustCompile("`([^`\n]+)`")
	// token is Python's _TOKEN, [\w.@+\-/]+, under fullmatch. Python's str \w
	// is a letter, a number or '_'.
	token = regexp.MustCompile(`\A[\p{L}\p{N}_.@+\-/]+\z`)
	// lineSuffix is Python's _LINE_SUFFIX, :~?\d+(?:-\d+)?$, with \d any
	// decimal digit as in Python. The word is stripped first, so $ is the end.
	lineSuffix = regexp.MustCompile(`:~?\p{Nd}+(?:-\p{Nd}+)?\z`)
	// extension is Python's _EXTENSION: a dot and a letter-led name at the end.
	extension = regexp.MustCompile(`\.[A-Za-z][A-Za-z0-9]*\z`)
	// anchored is an exact :N or :N-M suffix, the anchors that cite lines.
	anchored = regexp.MustCompile(`:([0-9]+)(?:-([0-9]+))?\z`)
)

// Anchor is one span BadAnchors reports, with the path its anchor drops.
type Anchor struct{ Span, Path string }

// AnchoredSpan is one span AnchoredSpans reports: a path and the lines its
// anchor cites.
type AnchoredSpan struct {
	Path     string
	From, To int
}

// AnchoredSpans returns each backticked span of line that is a path with a :N or
// :N-M anchor (N <= M), in order of appearance; :N gives From == To. Spans are
// trimmed as PathToken trims them. No filesystem I/O.
func AnchoredSpans(line string, topLevel []string) []AnchoredSpan {
	var found []AnchoredSpan
	for _, m := range span.FindAllStringSubmatch(line, -1) {
		s := strings.TrimFunc(m[1], isPythonSpace)
		a := anchored.FindStringSubmatch(s)
		if a == nil {
			continue
		}
		path, ok := PathToken(s, topLevel)
		from, err := strconv.Atoi(a[1])
		to := from
		if err == nil && a[2] != "" {
			to, err = strconv.Atoi(a[2])
		}
		if ok && err == nil && from <= to {
			found = append(found, AnchoredSpan{path, from, to})
		}
	}
	return found
}

// Extract returns the backticked paths in body, first appearance first, each
// once, by PathToken's rule. No filesystem I/O.
func Extract(body string, topLevel []string) []string {
	found := []string{}
	for _, m := range span.FindAllStringSubmatch(body, -1) {
		if tok, ok := PathToken(m[1], topLevel); ok && !slices.Contains(found, tok) {
			found = append(found, tok)
		}
	}
	return found
}

// BadAnchors returns each backticked span that names no path, holds a ':',
// and whose text before its first ':' is a path: a comma list of ranges,
// ":12:30", ":L12" or "::Cls". A URL is not reported, since its head is no
// path. Spans are trimmed as PathToken trims them; first appearance first,
// each once. No filesystem I/O.
func BadAnchors(body string, topLevel []string) []Anchor {
	found := []Anchor{}
	for _, m := range span.FindAllStringSubmatch(body, -1) {
		s := strings.TrimFunc(m[1], isPythonSpace)
		if !strings.Contains(s, ":") {
			continue
		}
		if _, ok := PathToken(s, topLevel); ok {
			continue
		}
		head, _, _ := strings.Cut(s, ":")
		path, ok := PathToken(head, topLevel)
		if ok && !slices.ContainsFunc(found, func(a Anchor) bool { return a.Span == s }) {
			found = append(found, Anchor{s, path})
		}
	}
	return found
}

// PathToken returns the path one word names, and false when it names none.
// The word is trimmed, a :N, :N-M, :~N or :~N-M suffix dropped and a leading
// "./" removed. The rest must be name characters and slashes, and needs a
// slash plus a file extension, a trailing slash, or a first component in
// topLevel together with a slash or an extension; a leading "./" marks a path
// outright. No filesystem I/O.
func PathToken(word string, topLevel []string) (string, bool) {
	tok := lineSuffix.ReplaceAllString(strings.TrimFunc(word, isPythonSpace), "")
	if !token.MatchString(tok) {
		return "", false
	}
	marked := strings.HasPrefix(tok, "./")
	if marked {
		tok = tok[2:]
	}
	if strings.Trim(tok, "/") == "" {
		return "", false
	}
	first, _, _ := strings.Cut(tok, "/")
	slash := strings.Contains(tok, "/")
	ext := extension.MatchString(tok)
	if marked || (slash && ext) || strings.HasSuffix(tok, "/") || (slices.Contains(topLevel, first) && (slash || ext)) {
		return tok, true
	}
	return "", false
}

// isPythonSpace reports what Python's str.isspace() reports for one
// character: Go's unicode.IsSpace plus the separators \x1c to \x1f.
func isPythonSpace(r rune) bool {
	return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
}
