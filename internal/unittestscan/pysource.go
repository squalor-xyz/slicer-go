package unittestscan

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// token is one Python token that matters to the scan: a name, a number, a
// string or an operator. Comments and whitespace are dropped.
type token struct {
	kind byte // 'n' name, 'd' number, 's' string, 'o' operator
	text string
}

func (t token) is(kind byte, text string) bool { return t.kind == kind && t.text == text }

// logicalLine is one logical line of a module: its indentation column and its
// tokens, with bracketed and backslash-joined physical lines made one.
type logicalLine struct {
	indent int
	toks   []token
}

var pyKeywords = map[string]bool{
	"False": true, "None": true, "True": true, "and": true, "as": true, "assert": true, "async": true,
	"await": true, "break": true, "class": true, "continue": true, "def": true, "del": true, "elif": true,
	"else": true, "except": true, "finally": true, "for": true, "from": true, "global": true, "if": true,
	"import": true, "in": true, "is": true, "lambda": true, "nonlocal": true, "not": true, "or": true,
	"pass": true, "raise": true, "return": true, "try": true, "while": true, "with": true, "yield": true,
}

var (
	operators3 = []string{"**=", "//=", ">>=", "<<=", "..."}
	operators2 = []string{
		"**", "//", ">>", "<<", "<=", ">=", "==", "!=", "->", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=",
		"@=", ":=",
	}
	operators1 = "+-*/%&|^~<>()[]{},:.;@="
	prefixes   = map[string]bool{"r": true, "u": true, "b": true, "f": true, "br": true, "rb": true, "fr": true, "rf": true}
)

type indentLevel struct{ col, alt int }

type lexer struct {
	src       string
	i         int
	lines     []logicalLine
	cur       *logicalLine
	stack     []indentLevel
	brackets  []byte
	prevColon bool // the previous logical line ends in a colon: a block must follow
}

// logicalLines splits Python source into logical lines. It reports false when
// the source cannot be a Python module because of what the tokenizer and the
// indentation rules alone can tell: a string or bracket left open, a bracket
// of the wrong kind, a character no token starts with, a dedent to no level,
// inconsistent tabs, an indented block that is missing or unexpected, a
// backslash that continues nothing, invalid UTF-8 or a NUL byte. The grammar
// above that is not checked.
func logicalLines(src string) ([]logicalLine, bool) {
	if !utf8.ValidString(src) || strings.IndexByte(src, 0) >= 0 {
		return nil, false
	}
	src = strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\r", "\n") // universal newlines
	lx := &lexer{src: src, stack: []indentLevel{{}}}
	return lx.run()
}

func (lx *lexer) run() ([]logicalLine, bool) {
	n := len(lx.src)
	for lx.i < n {
		if lx.cur == nil {
			ok, blank := lx.startLine()
			if !ok {
				return nil, false
			}
			if blank {
				continue
			}
		}
		if !lx.step() {
			return nil, false
		}
	}
	if len(lx.brackets) > 0 {
		return nil, false
	}
	lx.endLine()
	if lx.prevColon {
		return nil, false
	}
	return lx.lines, true
}

// endLine closes the logical line being read.
func (lx *lexer) endLine() {
	if lx.cur == nil {
		return
	}
	if len(lx.cur.toks) > 0 {
		lx.lines = append(lx.lines, *lx.cur)
		lx.prevColon = lx.cur.toks[len(lx.cur.toks)-1].is('o', ":")
	}
	lx.cur = nil
}

// startLine reads the indentation of the physical line at lx.i. blank is true
// for a line with no tokens, which is consumed whole and has no indentation.
func (lx *lexer) startLine() (ok, blank bool) {
	src, n := lx.src, len(lx.src)
	col, alt := 0, 0 // the column with tabs to multiples of 8, and with tabs of width 1
	j := lx.i
scan:
	for j < n {
		switch src[j] {
		case ' ':
			col++
			alt++
		case '\t':
			col = (col/8 + 1) * 8
			alt++
		case '\f':
			col, alt = 0, 0
		default:
			break scan
		}
		j++
	}
	if j >= n {
		lx.i = j
		return true, true
	}
	switch src[j] {
	case '\n':
		lx.i = j + 1
		return true, true
	case '#':
		for j < n && src[j] != '\n' {
			j++
		}
		lx.i = min(j+1, n)
		return true, true
	}
	top := lx.stack[len(lx.stack)-1]
	switch {
	case col == top.col:
		if alt != top.alt || lx.prevColon {
			return false, false
		}
	case col > top.col:
		if alt <= top.alt || !lx.prevColon {
			return false, false
		}
		lx.stack = append(lx.stack, indentLevel{col, alt})
	default:
		if lx.prevColon {
			return false, false
		}
		for len(lx.stack) > 1 && col < lx.stack[len(lx.stack)-1].col {
			lx.stack = lx.stack[:len(lx.stack)-1]
		}
		if top = lx.stack[len(lx.stack)-1]; col != top.col || alt != top.alt {
			return false, false
		}
	}
	lx.prevColon = false
	lx.cur = &logicalLine{indent: col}
	lx.i = j
	return true, false
}

// step reads one token, or one piece of whitespace, a comment, a line end or a
// continuation, of the logical line being read.
func (lx *lexer) step() bool {
	src, n, i := lx.src, len(lx.src), lx.i
	c := src[i]
	switch {
	case c == ' ' || c == '\t' || c == '\f':
		lx.i++
	case c == '\n':
		lx.i++
		if len(lx.brackets) == 0 {
			lx.endLine()
		}
	case c == '#':
		for lx.i < n && src[lx.i] != '\n' {
			lx.i++
		}
	case c == '\\':
		if i+1 >= n || src[i+1] != '\n' {
			return false
		}
		lx.i += 2
	case c == '\'' || c == '"':
		return lx.str(i, i)
	case c >= '0' && c <= '9' || c == '.' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9':
		j := i
		for j < n {
			d := src[j]
			if isASCIIAlnum(d) || d == '_' || d == '.' || (d == '+' || d == '-') && j > i && (src[j-1] == 'e' || src[j-1] == 'E') {
				j++
				continue
			}
			break
		}
		lx.add('d', src[i:j])
		lx.i = j
	default:
		r, _ := utf8.DecodeRuneInString(src[i:])
		if isIdentStart(r) {
			j := identEnd(src, i)
			if j < n && (src[j] == '\'' || src[j] == '"') && prefixes[strings.ToLower(src[i:j])] {
				return lx.str(i, j)
			}
			lx.add('n', src[i:j])
			lx.i = j
			return true
		}
		return lx.operator()
	}
	return true
}

func (lx *lexer) add(kind byte, text string) {
	lx.cur.toks = append(lx.cur.toks, token{kind, text})
}

// str reads the string literal whose prefix starts at from and whose opening
// quote is at quote.
func (lx *lexer) str(from, quote int) bool {
	src := lx.src
	q := src[quote]
	triple := quote+2 < len(src) && src[quote+1] == q && src[quote+2] == q
	body := quote + 1
	if triple {
		body = quote + 3
	}
	end := lx.stringEnd(body, q, triple, strings.ContainsAny(src[from:quote], "fF"))
	if end < 0 {
		return false
	}
	lx.add('s', src[from:end])
	lx.i = end
	return true
}

// stringEnd returns the index after the closing quote of the string whose body
// starts at j, or -1 when it is not closed. A backslash protects the next
// character, in a raw string too. In an f-string a { opens a replacement field
// (read by fieldEnd) unless doubled.
func (lx *lexer) stringEnd(j int, q byte, triple, fstring bool) int {
	src, n := lx.src, len(lx.src)
	for j < n {
		c := src[j]
		switch {
		case c == '\\':
			if j+1 >= n {
				return -1
			}
			j += 2
		case c == q:
			if !triple {
				return j + 1
			}
			if j+2 < n && src[j+1] == q && src[j+2] == q {
				return j + 3
			}
			j++
		case c == '\n' && !triple:
			return -1
		case fstring && c == '{':
			if j+1 < n && src[j+1] == '{' {
				j += 2
				continue
			}
			if j = lx.fieldEnd(j+1, q, triple); j < 0 {
				return -1
			}
		case fstring && c == '}':
			if j+1 < n && src[j+1] == '}' {
				j += 2
				continue
			}
			return -1 // a single } is not allowed
		default:
			j++
		}
	}
	return -1
}

// fieldEnd returns the index after the } that closes the replacement field
// whose expression starts at j. The expression may hold brackets and strings,
// whatever quote they use; a top-level colon starts the format spec.
func (lx *lexer) fieldEnd(j int, q byte, triple bool) int {
	src, n := lx.src, len(lx.src)
	depth := 0
	for j < n {
		c := src[j]
		switch {
		case c == '\'' || c == '"':
			if j = lx.nestedEnd(j, j); j < 0 {
				return -1
			}
		case c == '(' || c == '[' || c == '{':
			depth++
			j++
		case c == ')' || c == ']':
			if depth == 0 {
				return -1
			}
			depth--
			j++
		case c == '}':
			if depth == 0 {
				return j + 1
			}
			depth--
			j++
		case c == ':' && depth == 0:
			return lx.specEnd(j+1, q, triple)
		case c == '#':
			for j < n && src[j] != '\n' {
				j++
			}
		default:
			if r, _ := utf8.DecodeRuneInString(src[j:]); isIdentStart(r) {
				e := identEnd(src, j)
				if e < n && (src[e] == '\'' || src[e] == '"') && prefixes[strings.ToLower(src[j:e])] {
					if j = lx.nestedEnd(j, e); j < 0 {
						return -1
					}
					continue
				}
				j = e
				continue
			}
			j++
		}
	}
	return -1
}

// nestedEnd is the end of a string inside a replacement field, whose prefix
// starts at from and whose quote is at quote.
func (lx *lexer) nestedEnd(from, quote int) int {
	src := lx.src
	q := src[quote]
	triple := quote+2 < len(src) && src[quote+1] == q && src[quote+2] == q
	body := quote + 1
	if triple {
		body = quote + 3
	}
	return lx.stringEnd(body, q, triple, strings.ContainsAny(src[from:quote], "fF"))
}

// specEnd returns the index after the } that ends a replacement field whose
// format spec starts at j. The spec is text, with nested fields.
func (lx *lexer) specEnd(j int, q byte, triple bool) int {
	src, n := lx.src, len(lx.src)
	for j < n {
		switch c := src[j]; {
		case c == '{':
			if j = lx.fieldEnd(j+1, q, triple); j < 0 {
				return -1
			}
		case c == '}':
			return j + 1
		case c == '\n' && !triple:
			return -1
		case c == q && (!triple || j+2 < n && src[j+1] == q && src[j+2] == q):
			return -1 // the string ends before the field does
		case c == '\\':
			j += 2
		default:
			j++
		}
	}
	return -1
}

// operator reads one operator, the longest that starts at lx.i, and keeps
// the bracket stack.
func (lx *lexer) operator() bool {
	rest := lx.src[lx.i:]
	op := ""
	for _, set := range [][]string{operators3, operators2} {
		for _, candidate := range set {
			if strings.HasPrefix(rest, candidate) {
				op = candidate
				break
			}
		}
		if op != "" {
			break
		}
	}
	if op == "" {
		if !strings.ContainsRune(operators1, rune(rest[0])) {
			return false // $, ?, !, a backtick or a character no name holds
		}
		op = rest[:1]
	}
	switch op {
	case "(", "[", "{":
		lx.brackets = append(lx.brackets, op[0])
	case ")", "]", "}":
		want := map[string]byte{")": '(', "]": '[', "}": '{'}[op]
		if len(lx.brackets) == 0 || lx.brackets[len(lx.brackets)-1] != want {
			return false
		}
		lx.brackets = lx.brackets[:len(lx.brackets)-1]
	}
	lx.add('o', op)
	lx.i += len(op)
	return true
}

func isASCIIAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// isIdentStart and isIdentChar approximate XID_Start and XID_Continue.
func isIdentStart(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.Is(unicode.Nl, r) }

func isIdentChar(r rune) bool {
	return isIdentStart(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r) ||
		unicode.Is(unicode.Pc, r) || r == 0xb7
}

func identEnd(src string, i int) int {
	for i < len(src) {
		r, size := utf8.DecodeRuneInString(src[i:])
		if !isIdentChar(r) {
			break
		}
		i += size
	}
	return i
}

// depthSplit splits toks at each operator sep that is not inside brackets.
func depthSplit(toks []token, sep string) [][]token {
	var out [][]token
	depth, from := 0, 0
	for n, t := range toks {
		if t.kind != 'o' {
			continue
		}
		switch t.text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		case sep:
			if depth == 0 {
				out = append(out, toks[from:n])
				from = n + 1
			}
		}
	}
	return append(out, toks[from:])
}

// closing returns the index of the bracket that closes the one at toks[open],
// or -1.
func closing(toks []token, open int) int {
	depth := 0
	for n := open; n < len(toks); n++ {
		if toks[n].kind != 'o' {
			continue
		}
		switch toks[n].text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth--; depth == 0 {
				return n
			}
		}
	}
	return -1
}
