package ids

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
)

// idPattern is Python's ID_RE, ^[A-Za-z0-9][A-Za-z0-9._-]*$, used with
// re.match. Python's $ also matches before one final newline, so "S01\n"
// passes there; \n?\z keeps that behaviour.
var idPattern = regexp.MustCompile(`\A[A-Za-z0-9][A-Za-z0-9._-]*\n?\z`)

// IsValid reports whether id can safely be a filename and a markdown link
// target: it starts with an ASCII letter or digit, holds only ASCII letters,
// digits, '.', '-' and '_', and never contains "..".
func IsValid(id string) bool {
	return idPattern.MatchString(id) && !strings.Contains(id, "..")
}

// RequireValid refuses an id IsValid rejects, with code bad_id.
func RequireValid(id string) error {
	if IsValid(id) {
		return nil
	}
	return &serr.SlicerError{Code: "bad_id", Message: repr(id) +
		" is not a usable id: an id must start with a letter or digit and contain only letters, digits, '.', '-' and '_', and never '..'"}
}

// repr returns s as Python repr() writes a str.
func repr(s string) string {
	quote := byte('\'')
	if strings.Contains(s, "'") && !strings.Contains(s, "\"") {
		quote = '"'
	}
	b := []byte{quote}
	for _, r := range s {
		switch {
		case r == '\\':
			b = append(b, `\\`...)
		case r == rune(quote):
			b = append(b, '\\', quote)
		case r == '\t':
			b = append(b, `\t`...)
		case r == '\n':
			b = append(b, `\n`...)
		case r == '\r':
			b = append(b, `\r`...)
		case unicode.IsPrint(r):
			b = utf8.AppendRune(b, r)
		case r < 0x100:
			b = fmt.Appendf(b, `\x%02x`, r)
		case r < 0x10000:
			b = fmt.Appendf(b, `\u%04x`, r)
		default:
			b = fmt.Appendf(b, `\U%08x`, r)
		}
	}
	return string(append(b, quote))
}
