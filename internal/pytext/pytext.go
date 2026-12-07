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
	"unicode/utf8"
)

// IsSpace reports whether Python's str.isspace() is true for r.
func IsSpace(r rune) bool { return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f) }

// SpaceClass is the contents of a regexp character class holding what
// Python's re matches with \s (the IsSpace characters); Go's \s is ASCII.
// Use it as `[` + SpaceClass + `]`, or `[^` + SpaceClass + `]` for \S.
const SpaceClass = `\t-\r\x1c-\x20\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}`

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

// lineBoundaries are the characters str.splitlines splits at: \n, \r, \v,
// \f, \x1c, \x1d, \x1e, U+0085, U+2028 and U+2029.
const lineBoundaries = "\n\r\v\f\x1c\x1d\x1e\u0085  "

// SplitLines is Python's str.splitlines(): the lines of s without their
// boundaries. "\r\n" is one boundary, "" has no lines, and a final boundary
// ends the last line rather than starting an empty one.
func SplitLines(s string) []string {
	var lines []string
	for s != "" {
		i := strings.IndexAny(s, lineBoundaries)
		if i < 0 {
			lines = append(lines, s)
			break
		}
		lines = append(lines, s[:i])
		width := 1
		if strings.HasPrefix(s[i:], "\r\n") {
			width = 2
		} else if s[i] >= utf8.RuneSelf {
			_, width = utf8.DecodeRuneInString(s[i:])
		}
		s = s[i+width:]
	}
	return lines
}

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
