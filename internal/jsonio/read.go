package jsonio

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
)

func corrupt(message string) error {
	return &serr.SlicerError{Code: "corrupt", Message: message}
}

// Read loads the JSON state file at path as Python's
// json.loads(path.read_text(encoding="utf-8")) does. Text that is not JSON,
// and bytes that are not UTF-8, give a SlicerError with code corrupt and the
// message "{path}: not valid JSON: {detail}", where detail is the text of
// Python's json.JSONDecodeError or UnicodeDecodeError; when the file holds
// merge conflict markers, "; it holds merge conflict markers" follows. An
// error reading the file is returned as it is.
func Read(path string) (Value, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	v, err := loadText(data)
	if err != nil {
		note := ""
		if hasConflictMarkers(data) {
			note = "; it holds merge conflict markers"
		}
		return nil, corrupt(path + ": not valid JSON: " + err.Error() + note)
	}
	return v, nil
}

// universalNewlines turns \r\n and \r into \n, as Python's read_text does.
var universalNewlines = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// UniversalNewlines is Python's text-mode reading of s: "\r\n" and "\r"
// become "\n".
func UniversalNewlines(s string) string { return universalNewlines.Replace(s) }

// loadText parses file bytes as json.loads(path.read_text(encoding="utf-8"))
// does: bytes that are not UTF-8 give the UnicodeDecodeError text, and line
// breaks are translated before the JSON is parsed.
func loadText(data []byte) (Value, error) {
	if detail := utf8Error(data); detail != "" {
		return nil, errors.New(detail)
	}
	return Decode([]byte(universalNewlines.Replace(string(data))))
}

// HasConflictMarkers reports whether the file at path has a line starting
// with "<<<<<<< " and a line starting with ">>>>>>> ", lines split as Python's
// str.splitlines() splits them. A file that cannot be read or is not UTF-8
// has none.
func HasConflictMarkers(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return hasConflictMarkers(data)
}

func hasConflictMarkers(data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}
	open, closing := false, false
	for _, line := range splitLines(string(data)) {
		open = open || strings.HasPrefix(line, "<<<<<<< ")
		closing = closing || strings.HasPrefix(line, ">>>>>>> ")
	}
	return open && closing
}

// ReadJSONL reads one JSON value per line of the file at path. A missing file
// gives an empty list. Lines split as Python's str.splitlines() splits them,
// and a line that is empty after Python's str.strip() is skipped. Bytes that
// are not UTF-8 give corrupt "{path}: not valid UTF-8: {detail}"; a line that
// is not JSON gives corrupt "{path}:{n}: not valid JSON: {detail}", n counting
// lines from 1.
func ReadJSONL(path string) ([]Value, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return []Value{}, nil
	}
	if err != nil {
		return nil, err
	}
	if detail := utf8Error(data); detail != "" {
		return nil, corrupt(path + ": not valid UTF-8: " + detail)
	}
	records := []Value{}
	for i, line := range splitLines(string(data)) {
		if strings.TrimFunc(line, isPythonSpace) == "" {
			continue
		}
		v, err := Decode([]byte(line))
		if err != nil {
			return nil, corrupt(fmt.Sprintf("%s:%d: not valid JSON: %v", path, i+1, err))
		}
		records = append(records, v)
	}
	return records, nil
}

// splitLines splits s as Python's str.splitlines() does: at \n, \r, \r\n,
// \v, \f, \x1c, \x1d, \x1e, U+0085, U+2028 and U+2029, with no empty last
// line after a final break.
func splitLines(s string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch r {
		case '\n', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
		case '\r':
			if strings.HasPrefix(s[i+1:], "\n") {
				size = 2
			}
		default:
			i += size
			continue
		}
		lines = append(lines, s[start:i])
		i += size
		start = i
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}

// isPythonSpace reports what Python's str.isspace() reports for one
// character: Go's unicode.IsSpace plus the separators \x1c to \x1f.
func isPythonSpace(r rune) bool {
	return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
}

// UTF8Error returns "" for valid UTF-8, and otherwise the text of the
// UnicodeDecodeError Python's bytes.decode("utf-8") raises for data.
func UTF8Error(data []byte) string { return utf8Error(data) }

func utf8Error(data []byte) string {
	i := 0
	for i < len(data) {
		r, size := utf8.DecodeRune(data[i:])
		if r == utf8.RuneError && size == 1 {
			break
		}
		i += size
	}
	if i == len(data) {
		return ""
	}
	s := data[i:]
	reason, n := "invalid start byte", 1
	if s[0] >= 0xc2 && s[0] <= 0xf4 {
		want := 2
		if s[0] >= 0xe0 {
			want = 3
		}
		if s[0] >= 0xf0 {
			want = 4
		}
		// The second byte's range excludes overlong forms, surrogates and
		// code points past U+10FFFF.
		lo, hi := byte(0x80), byte(0xbf)
		switch s[0] {
		case 0xe0:
			lo = 0xa0
		case 0xed:
			hi = 0x9f
		case 0xf0:
			lo = 0x90
		case 0xf4:
			hi = 0x8f
		}
		for n = 1; n < want; n++ {
			if n == len(s) {
				reason = "unexpected end of data"
				break
			}
			if n > 1 {
				lo, hi = 0x80, 0xbf
			}
			if s[n] < lo || s[n] > hi {
				reason = "invalid continuation byte"
				break
			}
		}
	}
	if n == 1 {
		return fmt.Sprintf("'utf-8' codec can't decode byte 0x%02x in position %d: %s", s[0], i, reason)
	}
	return fmt.Sprintf("'utf-8' codec can't decode bytes in position %d-%d: %s", i, i+n-1, reason)
}
