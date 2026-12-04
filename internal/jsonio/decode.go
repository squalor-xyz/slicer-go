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
func Decode(data []byte) (Value, error) {
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("jsonio: input is not valid UTF-8")
	}
	d := decoder{s: string(data)}
	d.skipSpace()
	v, err := d.value()
	if err != nil {
		return nil, err
	}
	d.skipSpace()
	if d.pos != len(d.s) {
		return nil, d.errorf("extra data")
	}
	return v, nil
}

type decoder struct {
	s   string
	pos int
}

func (d *decoder) errorf(format string, args ...any) error {
	return fmt.Errorf("jsonio: %s at offset %d", fmt.Sprintf(format, args...), d.pos)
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
		return nil, d.errorf("expecting value")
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
	return nil, d.errorf("expecting value")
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
			return nil, d.errorf("expecting property name enclosed in double quotes")
		}
		key, err := d.str()
		if err != nil {
			return nil, err
		}
		d.skipSpace()
		if !d.literal(":") {
			return nil, d.errorf("expecting ':' delimiter")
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
			return nil, d.errorf("expecting ',' delimiter")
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
			return nil, d.errorf("expecting ',' delimiter")
		}
		d.skipSpace()
	}
}

// str reads a string starting at its opening quote.
func (d *decoder) str() (string, error) {
	d.pos++ // '"'
	var b strings.Builder
	for {
		if d.pos >= len(d.s) {
			return "", d.errorf("unterminated string")
		}
		c := d.s[d.pos]
		switch {
		case c == '"':
			d.pos++
			return b.String(), nil
		case c < 0x20:
			return "", d.errorf("invalid control character")
		case c != '\\':
			b.WriteByte(c)
			d.pos++
			continue
		}
		d.pos++ // '\\'
		if d.pos >= len(d.s) {
			return "", d.errorf("unterminated string")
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
			d.pos--
			return "", d.errorf("invalid \\escape")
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
	return 0, d.errorf("lone surrogate in \\u escape")
}

func (d *decoder) hex4() (rune, error) {
	if d.pos+4 > len(d.s) {
		return 0, d.errorf("invalid \\uXXXX escape")
	}
	h := d.s[d.pos : d.pos+4]
	for i := range len(h) {
		if !strings.ContainsRune("0123456789abcdefABCDEF", rune(h[i])) {
			return 0, d.errorf("invalid \\uXXXX escape")
		}
	}
	n, _ := strconv.ParseUint(h, 16, 32)
	d.pos += 4
	return rune(n), nil
}
