package render

import (
	"slices"
	"strings"
	"unicode"
)

// pyWS is a regexp class body for Python's str whitespace, which is also
// what Python's re \s matches in a str pattern. Go's \s is ASCII only and
// unicode.IsSpace leaves out the \x1c-\x1f separators.
const pyWS = `\t\n\v\f\r \x{1c}-\x{1f}\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}`

// pyWord is a regexp class body for Python's re \w in a str pattern: letters,
// numbers and the underscore.
const pyWord = `\p{L}\p{N}_`

// isPySpace reports whether Python's str.isspace() is true for r.
func isPySpace(r rune) bool { return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f) }

// pyFields is Python's str.split() with no separator.
func pyFields(s string) []string { return strings.FieldsFunc(s, isPySpace) }

// pyStrip is Python's str.strip() with no argument.
func pyStrip(s string) string { return strings.TrimFunc(s, isPySpace) }

// pyRstrip is Python's str.rstrip() with no argument.
func pyRstrip(s string) string { return strings.TrimRightFunc(s, isPySpace) }

// escapeHTML is Python's html.escape with quote=True; Go's html package
// spells the quotes differently.
var htmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#x27;")

func escapeHTML(s string) string { return htmlEscaper.Replace(s) }

// digitValue returns the value of a Unicode decimal digit. Unicode encodes
// each set of decimal digits as a contiguous run from zero to nine.
func digitValue(r rune) int {
	start := r
	for unicode.IsDigit(start - 1) {
		start--
	}
	return int(r-start) % 10
}

// pyDigits converts a run of Unicode decimal digits to ASCII, as Python's
// int() reads them, with leading zeros removed ("0" stays).
func pyDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		b.WriteByte(byte('0' + digitValue(r)))
	}
	out := strings.TrimLeft(b.String(), "0")
	if out == "" {
		return "0"
	}
	return out
}

// compareNumbers orders two pyDigits results numerically, whatever their
// length, as Python's unbounded int does.
func compareNumbers(a, b string) int {
	if len(a) != len(b) {
		return len(a) - len(b)
	}
	return strings.Compare(a, b)
}

// comparePaths orders slash paths as Python orders pathlib paths: part by
// part, so "a/b" sorts before "a-b".
func comparePaths(a, b string) int {
	return slices.Compare(strings.Split(a, "/"), strings.Split(b, "/"))
}
