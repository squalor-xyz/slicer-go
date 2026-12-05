// Package pytext holds Go versions of the Python str builtins whose output
// the port must match byte for byte: str.isspace, str.strip, str.split,
// str.casefold, repr and shlex.quote. It is pure and uses only the standard library.
//
// Python's str counts the \x1c-\x1f separators as whitespace, which Go's
// unicode.IsSpace and strings.Fields do not, so code that ports a Python
// strip or split uses this package instead.
package pytext

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// IsSpace reports whether Python's str.isspace() is true for r.
func IsSpace(r rune) bool { return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f) }

// Strip is Python's str.strip() with no argument.
func Strip(s string) string { return strings.TrimFunc(s, IsSpace) }

// Casefold approximates Python's str.casefold: each code point lowered after
// uppercasing, and the sharp s expanded to "ss".
func Casefold(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == 'ß' || r == 'ẞ' {
			b.WriteString("ss")
			continue
		}
		b.WriteRune(unicode.ToLower(unicode.ToUpper(r)))
	}
	return b.String()
}

// Fields is Python's str.split() with no separator, except that it returns
// nil where Python returns an empty list.
func Fields(s string) []string { return strings.FieldsFunc(s, IsSpace) }

// Repr is Python's repr() of a str.
func Repr(s string) string {
	quote := byte('\'')
	if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
		quote = '"'
	}
	var b strings.Builder
	b.WriteByte(quote)
	for _, r := range s {
		switch {
		case r == rune(quote) || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case unicode.IsPrint(r):
			b.WriteRune(r)
		case r < 0x100:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r < 0x10000:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			fmt.Fprintf(&b, `\U%08x`, r)
		}
	}
	b.WriteByte(quote)
	return b.String()
}

// ReprList is Python's repr() of a list of str.
func ReprList(ss []string) string {
	parts := make([]string, len(ss))
	for n, s := range ss {
		parts[n] = Repr(s)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// shlexUnsafe is shlex's _find_unsafe. Python compiles it with re.ASCII, and
// Go's \w is ASCII too.
var shlexUnsafe = regexp.MustCompile(`[^\w@%+=:,./-]`)

// ShlexQuote is Python's shlex.quote.
func ShlexQuote(s string) string {
	if s == "" {
		return "''"
	}
	if !shlexUnsafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}
