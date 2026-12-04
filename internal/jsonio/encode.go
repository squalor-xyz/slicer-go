package jsonio

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Value is one JSON value: Object, Array, String, Int, Float, Number, Bool or
// Null. A nil Value is not a value; Encode rejects it.
type Value interface {
	isValue()
}

// Object is a JSON object whose members keep their order. Keys must be
// unique, as in a Python dict.
type Object []Member

// Member is one key and value of an Object.
type Member struct {
	Key   string
	Value Value
}

// Array is a JSON array.
type Array []Value

// String is a JSON string. It must be valid UTF-8.
type String string

// Int is a JSON integer, written as Python writes an int.
type Int int64

// Float is a JSON number written as Python writes a float: repr() digits,
// and NaN, Infinity and -Infinity for the non-finite values.
type Float float64

// Number is the text of a JSON number as Decode read it. Encode writes it as
// Python writes the value json.loads makes of that text: an int when the text
// has no fraction or exponent, otherwise a float.
type Number string

// Bool is a JSON boolean.
type Bool bool

// Null is the JSON null.
type Null struct{}

func (Object) isValue() {}
func (Array) isValue()  {}
func (String) isValue() {}
func (Int) isValue()    {}
func (Float) isValue()  {}
func (Number) isValue() {}
func (Bool) isValue()   {}
func (Null) isValue()   {}

// set gives key the value v. A new key goes last; an existing key keeps its
// position, as assigning to a Python dict does.
func (o *Object) set(key string, v Value) {
	for i := range *o {
		if (*o)[i].Key == key {
			(*o)[i].Value = v
			return
		}
	}
	*o = append(*o, Member{Key: key, Value: v})
}

// Encode returns v as Python's json.dumps(v, ensure_ascii=False, indent=2)
// writes it, followed by one newline. Strings must be valid UTF-8 and object
// keys unique; Encode returns an error otherwise.
func Encode(v Value) ([]byte, error) {
	b, err := appendValue(nil, v, 0, pretty)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// encodeLine returns v as Python's json.dumps(v, ensure_ascii=False) writes
// it, followed by one newline: one line, ", " between items and ": " after
// keys, the format of a JSONL log record. Strings are escaped as Encode
// escapes them, so the line holds no raw newline.
func encodeLine(v Value) ([]byte, error) {
	b, err := appendValue(nil, v, 0, spaced)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

const indentUnit = "  "

type encodingMode uint8

const (
	pretty encodingMode = iota
	spaced
	compact
)

// EncodeCompact returns v as Python json.dumps(v, ensure_ascii=False,
// separators=(",", ":")), followed by one newline. It shares Encode's
// ordering, validation, string escaping and number formatting.
func EncodeCompact(v Value) ([]byte, error) {
	b, err := appendValue(nil, v, 0, compact)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func appendNewline(b []byte, depth int) []byte {
	b = append(b, '\n')
	for range depth {
		b = append(b, indentUnit...)
	}
	return b
}

// appendItemStart writes what goes before item i of a non-empty container at
// depth: with indent, "," after an earlier item and a newline with the item's
// indent; otherwise a comma after an earlier item, with a space in spaced mode.
func appendItemStart(b []byte, i, depth int, mode encodingMode) []byte {
	if mode == pretty {
		if i > 0 {
			b = append(b, ',')
		}
		return appendNewline(b, depth+1)
	}
	if i > 0 {
		b = append(b, ',')
		if mode == spaced {
			b = append(b, ' ')
		}
	}
	return b
}

// appendClose writes the closing bracket c of a non-empty container at depth,
// on its own line with indent.
func appendClose(b []byte, depth int, mode encodingMode, c byte) []byte {
	if mode == pretty {
		b = appendNewline(b, depth)
	}
	return append(b, c)
}

func appendValue(b []byte, v Value, depth int, mode encodingMode) ([]byte, error) {
	switch v := v.(type) {
	case Object:
		return appendObject(b, v, depth, mode)
	case Array:
		return appendArray(b, v, depth, mode)
	case String:
		return appendString(b, string(v))
	case Int:
		return strconv.AppendInt(b, int64(v), 10), nil
	case Float:
		return appendFloat(b, float64(v)), nil
	case Number:
		return appendNumber(b, v)
	case Bool:
		if v {
			return append(b, "true"...), nil
		}
		return append(b, "false"...), nil
	case Null:
		return append(b, "null"...), nil
	case nil:
		return nil, errors.New("jsonio: nil value")
	default:
		return nil, fmt.Errorf("jsonio: unsupported value type %T", v)
	}
}

func appendObject(b []byte, o Object, depth int, mode encodingMode) ([]byte, error) {
	if len(o) == 0 {
		return append(b, "{}"...), nil
	}
	seen := make(map[string]struct{}, len(o))
	b = append(b, '{')
	var err error
	for i, m := range o {
		if _, dup := seen[m.Key]; dup {
			return nil, fmt.Errorf("jsonio: duplicate object key %q", m.Key)
		}
		seen[m.Key] = struct{}{}
		b = appendItemStart(b, i, depth, mode)
		if b, err = appendString(b, m.Key); err != nil {
			return nil, err
		}
		b = append(b, ':')
		if mode != compact {
			b = append(b, ' ')
		}
		if b, err = appendValue(b, m.Value, depth+1, mode); err != nil {
			return nil, err
		}
	}
	return appendClose(b, depth, mode, '}'), nil
}

func appendArray(b []byte, a Array, depth int, mode encodingMode) ([]byte, error) {
	if len(a) == 0 {
		return append(b, "[]"...), nil
	}
	b = append(b, '[')
	var err error
	for i, v := range a {
		b = appendItemStart(b, i, depth, mode)
		if b, err = appendValue(b, v, depth+1, mode); err != nil {
			return nil, err
		}
	}
	return appendClose(b, depth, mode, ']'), nil
}

const hexDigits = "0123456789abcdef"

// appendString quotes s as Python's json module does with ensure_ascii=False:
// quote and backslash are escaped, the control characters U+0000 to U+001F
// use the short forms \b \f \n \r \t or else \u00xx with lowercase hex, and
// every other character is written as it is.
func appendString(b []byte, s string) ([]byte, error) {
	b = append(b, '"')
	for i := 0; i < len(s); {
		c := s[i]
		if c >= utf8.RuneSelf {
			r, size := utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && size == 1 {
				return nil, fmt.Errorf("jsonio: string %q is not valid UTF-8", s)
			}
			b = append(b, s[i:i+size]...)
			i += size
			continue
		}
		switch c {
		case '"':
			b = append(b, `\"`...)
		case '\\':
			b = append(b, `\\`...)
		case '\b':
			b = append(b, `\b`...)
		case '\f':
			b = append(b, `\f`...)
		case '\n':
			b = append(b, `\n`...)
		case '\r':
			b = append(b, `\r`...)
		case '\t':
			b = append(b, `\t`...)
		default:
			if c < 0x20 {
				b = append(b, '\\', 'u', '0', '0', hexDigits[c>>4], hexDigits[c&0xf])
			} else {
				b = append(b, c)
			}
		}
		i++
	}
	return append(b, '"'), nil
}

// appendFloat writes f as Python's json module does: repr(f) for finite
// values, NaN, Infinity and -Infinity otherwise.
func appendFloat(b []byte, f float64) []byte {
	switch {
	case math.IsNaN(f):
		return append(b, "NaN"...)
	case math.IsInf(f, 1):
		return append(b, "Infinity"...)
	case math.IsInf(f, -1):
		return append(b, "-Infinity"...)
	case f == 0:
		if math.Signbit(f) {
			return append(b, "-0.0"...)
		}
		return append(b, "0.0"...)
	}
	// The shortest digits that round-trip, as repr uses, in the form
	// [-]d[.ddd]e±XX.
	s := strconv.FormatFloat(f, 'e', -1, 64)
	if s[0] == '-' {
		b = append(b, '-')
		s = s[1:]
	}
	e := strings.IndexByte(s, 'e')
	digits := strings.Replace(s[:e], ".", "", 1)
	exp, _ := strconv.Atoi(s[e+1:])
	// decpt is the position of the decimal point relative to the digits.
	// repr switches to exponent form when decpt <= -4 or decpt > 16.
	decpt := exp + 1
	switch {
	case decpt <= -4 || decpt > 16:
		b = append(b, digits[0])
		if len(digits) > 1 {
			b = append(b, '.')
			b = append(b, digits[1:]...)
		}
		b = append(b, 'e')
		if exp < 0 {
			b = append(b, '-')
			exp = -exp
		} else {
			b = append(b, '+')
		}
		if exp < 10 {
			b = append(b, '0')
		}
		return strconv.AppendInt(b, int64(exp), 10)
	case decpt <= 0:
		b = append(b, "0."...)
		b = append(b, strings.Repeat("0", -decpt)...)
		return append(b, digits...)
	case decpt >= len(digits):
		b = append(b, digits...)
		b = append(b, strings.Repeat("0", decpt-len(digits))...)
		return append(b, ".0"...)
	default:
		b = append(b, digits[:decpt]...)
		b = append(b, '.')
		return append(b, digits[decpt:]...)
	}
}

// appendNumber writes n as Python writes json.loads(n): integer text as the
// int it denotes, other text as the nearest float.
func appendNumber(b []byte, n Number) ([]byte, error) {
	s := string(n)
	isInt, ok := scanNumber(s)
	if !ok {
		return nil, fmt.Errorf("jsonio: %q is not a JSON number", s)
	}
	if isInt {
		// JSON integers have no leading zeros, so "-0" is the only text
		// whose int prints differently.
		if s == "-0" {
			s = "0"
		}
		return append(b, s...), nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return nil, fmt.Errorf("jsonio: number %q: %w", s, err)
	}
	// Out of range, ParseFloat returns ±Inf or ±0 as Python's float() does.
	return appendFloat(b, f), nil
}

// scanNumber reports whether s is exactly one JSON number, and whether it is
// an integer (no fraction or exponent).
func scanNumber(s string) (isInt, ok bool) {
	n, isInt := numberLen(s)
	return isInt, n > 0 && n == len(s)
}

// numberLen returns the length of the JSON number at the start of s, or 0
// when s does not start with one, and whether that number is an integer. It
// follows the grammar -?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][-+]?[0-9]+)?.
func numberLen(s string) (n int, isInt bool) {
	i := 0
	if i < len(s) && s[i] == '-' {
		i++
	}
	switch {
	case i < len(s) && s[i] == '0':
		i++
	case i < len(s) && s[i] >= '1' && s[i] <= '9':
		for i < len(s) && isDigit(s[i]) {
			i++
		}
	default:
		return 0, false
	}
	isInt = true
	if i+1 < len(s) && s[i] == '.' && isDigit(s[i+1]) {
		i += 2
		for i < len(s) && isDigit(s[i]) {
			i++
		}
		isInt = false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		if j < len(s) && isDigit(s[j]) {
			for j < len(s) && isDigit(s[j]) {
				j++
			}
			i = j
			isInt = false
		}
	}
	return i, isInt
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
