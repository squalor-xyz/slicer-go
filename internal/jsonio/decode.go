package jsonio

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Decode parses one JSON document as Python's json.loads does, keeping what a
// round trip needs: objects keep their key order, and numbers keep their text
// as Number. A repeated key keeps its first position and takes its last value,
// as in a Python dict. The literals NaN, Infinity and -Infinity decode to
// Float. Whitespace is space, tab, newline and carriage return.
//
// Unlike json.loads, Decode rejects a \u escape that is a lone UTF-16
// surrogate: Go strings hold UTF-8, and Python could not write such a string
// as UTF-8 either. Input that is not valid UTF-8, including a byte order
// mark, is an error.
//
// The text of a syntax error is Python's json.JSONDecodeError text, such as
// "Expecting value: line 1 column 1 (char 0)": the same message, and the line,
// column and character (counted in code points) Python reports.
func Decode(data []byte) (Value, error) {
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("jsonio: input is not valid UTF-8")
	}
	d := decoder{s: string(data)}
	if strings.HasPrefix(d.s, "\xef\xbb\xbf") { // U+FEFF
		return nil, d.failAt(0, "Unexpected UTF-8 BOM (decode using utf-8-sig)")
	}
	d.skipSpace()
	v, err := d.value()
	if err != nil {
		return nil, err
	}
	d.skipSpace()
	if d.pos != len(d.s) {
		return nil, d.fail("Extra data")
	}
	return v, nil
}

// syntaxError is a Decode failure worded as Python's json.JSONDecodeError.
type syntaxError struct {
	msg                string
	line, column, char int
}

func (e *syntaxError) Error() string {
	return fmt.Sprintf("%s: line %d column %d (char %d)", e.msg, e.line, e.column, e.char)
}

type decoder struct {
	s   string
	pos int
}

func (d *decoder) fail(msg string) error { return d.failAt(d.pos, msg) }

// failAt reports msg at byte offset off, converted to Python's 1-based line
// and column and 0-based character index, all counted in code points.
func (d *decoder) failAt(off int, msg string) error {
	before := d.s[:off]
	char := utf8.RuneCountInString(before)
	column := char + 1
	if nl := strings.LastIndexByte(before, '\n'); nl >= 0 {
		column = char - utf8.RuneCountInString(before[:nl])
	}
	return &syntaxError{msg: msg, line: strings.Count(before, "\n") + 1, column: column, char: char}
}

func (d *decoder) skipSpace() {
	for d.pos < len(d.s) {
		switch d.s[d.pos] {
		case ' ', '\t', '\n', '\r':
			d.pos++
		default:
			return
		}
	}
}

// literal consumes word if the input continues with it.
func (d *decoder) literal(word string) bool {
	if strings.HasPrefix(d.s[d.pos:], word) {
		d.pos += len(word)
		return true
	}
	return false
}

func (d *decoder) value() (Value, error) {
	if d.pos >= len(d.s) {
		return nil, d.fail("Expecting value")
	}
	switch c := d.s[d.pos]; {
	case c == '{':
		return d.object()
	case c == '[':
		return d.array()
	case c == '"':
		s, err := d.str()
		return String(s), err
	case d.literal("null"):
		return Null{}, nil
	case d.literal("true"):
		return Bool(true), nil
	case d.literal("false"):
		return Bool(false), nil
	}
	if n, _ := numberLen(d.s[d.pos:]); n > 0 {
		text := d.s[d.pos : d.pos+n]
		d.pos += n
		return Number(text), nil
	}
	switch {
	case d.literal("NaN"):
		return Float(math.NaN()), nil
	case d.literal("Infinity"):
		return Float(math.Inf(1)), nil
	case d.literal("-Infinity"):
		return Float(math.Inf(-1)), nil
	}
	return nil, d.fail("Expecting value")
}

func (d *decoder) object() (Value, error) {
	d.pos++ // '{'
	o := Object{}
	d.skipSpace()
	if d.literal("}") {
		return o, nil
	}
	for {
		if d.pos >= len(d.s) || d.s[d.pos] != '"' {
			return nil, d.fail("Expecting property name enclosed in double quotes")
		}
		key, err := d.str()
		if err != nil {
			return nil, err
		}
		d.skipSpace()
		if !d.literal(":") {
			return nil, d.fail("Expecting ':' delimiter")
		}
		d.skipSpace()
		v, err := d.value()
		if err != nil {
			return nil, err
		}
		o.set(key, v)
		d.skipSpace()
		if d.literal("}") {
			return o, nil
		}
		if !d.literal(",") {
			return nil, d.fail("Expecting ',' delimiter")
		}
		d.skipSpace()
	}
}

func (d *decoder) array() (Value, error) {
	d.pos++ // '['
	a := Array{}
	d.skipSpace()
	if d.literal("]") {
		return a, nil
	}
	for {
		v, err := d.value()
		if err != nil {
			return nil, err
		}
		a = append(a, v)
		d.skipSpace()
		if d.literal("]") {
			return a, nil
		}
		if !d.literal(",") {
			return nil, d.fail("Expecting ',' delimiter")
		}
		d.skipSpace()
	}
}

// str reads a string starting at its opening quote.
func (d *decoder) str() (string, error) {
	start := d.pos
	d.pos++ // '"'
	var b strings.Builder
	for {
		if d.pos >= len(d.s) {
			return "", d.failAt(start, "Unterminated string starting at")
		}
		c := d.s[d.pos]
		switch {
		case c == '"':
			d.pos++
			return b.String(), nil
		case c < 0x20:
			return "", d.fail("Invalid control character at")
		case c != '\\':
			b.WriteByte(c)
			d.pos++
			continue
		}
		d.pos++ // '\\'
		if d.pos >= len(d.s) {
			return "", d.failAt(start, "Unterminated string starting at")
		}
		e := d.s[d.pos]
		d.pos++
		switch e {
		case '"', '\\', '/':
			b.WriteByte(e)
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'u':
			r, err := d.unicodeEscape()
			if err != nil {
				return "", err
			}
			b.WriteRune(r)
		default:
			return "", d.failAt(d.pos-2, "Invalid \\escape") // at the backslash
		}
	}
}

// unicodeEscape reads the hex digits after \u, and a second escape when the
// first is a high surrogate.
func (d *decoder) unicodeEscape() (rune, error) {
	r, err := d.hex4()
	if err != nil {
		return 0, err
	}
	if !utf16.IsSurrogate(r) {
		return r, nil
	}
	if r < 0xdc00 && strings.HasPrefix(d.s[d.pos:], `\u`) {
		d.pos += 2
		r2, err := d.hex4()
		if err != nil {
			return 0, err
		}
		if pair := utf16.DecodeRune(r, r2); pair != utf8.RuneError {
			return pair, nil
		}
	}
	return 0, d.fail("Lone surrogate in \\u escape")
}

// hex4 reads the four hex digits after a \u; an error points at the u, as
// Python's does.
func (d *decoder) hex4() (rune, error) {
	if d.pos+4 > len(d.s) {
		return 0, d.failAt(d.pos-1, "Invalid \\uXXXX escape")
	}
	h := d.s[d.pos : d.pos+4]
	for i := range len(h) {
		if !strings.ContainsRune("0123456789abcdefABCDEF", rune(h[i])) {
			return 0, d.failAt(d.pos-1, "Invalid \\uXXXX escape")
		}
	}
	n, _ := strconv.ParseUint(h, 16, 32)
	d.pos += 4
	return rune(n), nil
}
