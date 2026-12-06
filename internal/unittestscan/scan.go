// Package unittestscan is the Go port of Python slicer/unittest_scan.py: the
// tests `python -m unittest discover -k` would select, read without running
// them. check compares the test count a Check line states for a unittest -k
// command with what that command selects. Importing a project's test modules
// would run its code, so this package mirrors unittest.TestLoader.discover
// over the source instead: the same files, the same module names, the same
// classes and methods. What the source alone cannot settle is listed as
// uncertain, so the caller can stay silent.
//
// Python reads the source with ast. Go has no Python parser, so pysource.go
// tokenizes the module and reads the statements the scan needs: the top-level
// classes, functions and imports, and the direct statements of each class
// body. A file the tokenizer or the indentation rules reject is uncertain, as
// Python's SyntaxError is; a file that is invalid only in its grammar (a
// missing operand, a keyword in the wrong place) is read as far as it goes,
// where Python would call it uncertain.
package unittestscan

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/squalor-xyz/slicer-go/internal/pytext"
)

// Scan holds the full ids `module.Class.method` in load order, and what the
// scan cannot settle.
type Scan struct {
	IDs       []string
	Uncertain []string
}

// SelectPattern is unittest's -k wrapping (main._convert_select_pattern):
// `*VALUE*` when the value holds no `*`.
func SelectPattern(value string) string {
	if strings.Contains(value, "*") {
		return value
	}
	return "*" + value + "*"
}

const testPrefix = "test" // TestLoader.testMethodPrefix

// class is a top-level class of a module.
type class struct {
	module, name string
	bases        []base
	own          []string // test methods defined in the body, in order
	assigned     bool     // a test* name bound by assignment in the body
}

// base is one base-class expression of a class; ok is false when it is not a
// name or a dotted attribute chain (Python's _dotted returns None).
type base struct {
	dotted string
	ok     bool
}

// binding is a top-level name a module binds: a class, or a `from` import
// that may be one, or an `import` of a module.
type binding struct {
	kind         string // "class" or "module"
	module, name string
}

// bindings is a dict in insertion order: a name keeps its first position when
// it is bound again, and a name removed and bound again goes last.
type bindings struct {
	keys []string
	m    map[string]binding
}

func (b *bindings) set(name string, v binding) {
	if _, ok := b.m[name]; !ok {
		b.keys = append(b.keys, name)
	}
	b.m[name] = v
}

func (b *bindings) pop(name string) {
	if _, ok := b.m[name]; ok {
		delete(b.m, name)
		b.keys = slices.DeleteFunc(b.keys, func(k string) bool { return k == name })
	}
}

type module struct {
	name      string
	classes   map[string]*class
	bindings  *bindings
	loadTests bool
}

type ref [2]string // module, class

type scanner struct {
	top    string
	parsed map[string]*module // a nil entry is a module that is not a file under top or does not parse
}

func (s *scanner) modulePath(name string) string {
	rel := filepath.Join(strings.Split(name, ".")...)
	for _, path := range []string{filepath.Join(s.top, rel+".py"), filepath.Join(s.top, rel, "__init__.py")} {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

// module returns the parsed module name, or nil when it is not a file under
// top or does not parse. path is the file when the caller knows it.
func (s *scanner) module(name, path string) *module {
	if m, ok := s.parsed[name]; ok {
		return m
	}
	s.parsed[name] = nil // an import cycle resolves to nothing
	if path == "" {
		if path = s.modulePath(name); path == "" {
			return nil
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	lines, ok := logicalLines(string(data))
	if !ok {
		return nil
	}
	m, ok := readModule(name, filepath.Base(path) == "__init__.py", lines)
	if !ok {
		return nil
	}
	s.parsed[name] = m
	return m
}

// resolve returns the (module, class) a base names when it is a class in a
// module file under top.
func (s *scanner) resolve(m *module, b base) (ref, bool) {
	if !b.ok {
		return ref{}, false
	}
	parts := strings.Split(b.dotted, ".")
	bound, ok := m.bindings.m[parts[0]]
	if !ok {
		return ref{}, false
	}
	rest := parts[1:]
	if len(rest) == 0 {
		if bound.kind == "class" {
			return ref{bound.module, bound.name}, true
		}
		return ref{}, false
	}
	// `M.C` after `import M`, or after `from P import M` when M is a module of P.
	prefix := bound.module
	if bound.kind != "module" {
		prefix = bound.module + "." + bound.name
	}
	target := strings.Join(append([]string{prefix}, rest[:len(rest)-1]...), ".")
	if s.module(target, "") == nil {
		return ref{}, false
	}
	return ref{target, rest[len(rest)-1]}, true
}

func (s *scanner) lookup(r ref) (*module, *class) {
	m := s.module(r[0], "")
	if m == nil {
		return nil, nil
	}
	return m, m.classes[r[1]] // nil when the module has no such class
}

// follow is the class a base names, unless it is on the way already.
func (s *scanner) follow(m *module, b base, seen []ref) (r ref, found *class, owner *module, isRef bool) {
	if r, isRef = s.resolve(m, b); isRef && !slices.Contains(seen, r) {
		owner, found = s.lookup(r)
	}
	return
}

// kind is "testcase", "plain" or "unknown": whether the class derives from a
// TestCase.
func (s *scanner) kind(m *module, cls *class, seen []ref) string {
	key := ref{cls.module, cls.name}
	unknown := false
	for _, b := range cls.bases {
		if b.ok && strings.HasSuffix(b.dotted[strings.LastIndex(b.dotted, ".")+1:], "TestCase") {
			return "testcase"
		}
		r, found, owner, isRef := s.follow(m, b, seen)
		if isRef && strings.HasSuffix(r[1], "TestCase") {
			return "testcase" // `from unittest import TestCase as TC`
		}
		if found != nil {
			sub := s.kind(owner, found, append(slices.Clone(seen), key))
			if sub == "testcase" {
				return "testcase"
			}
			unknown = unknown || sub == "unknown"
		} else if !(b.ok && !strings.Contains(b.dotted, ".") && builtinNames[b.dotted]) {
			unknown = true
		}
	}
	if unknown {
		return "unknown"
	}
	return "plain"
}

// testMethods returns the own and inherited test* methods, each name once, own
// ones first.
func (s *scanner) testMethods(m *module, cls *class, seen []ref) []string {
	key := ref{cls.module, cls.name}
	names := slices.Clone(cls.own)
	for _, b := range cls.bases {
		_, found, owner, _ := s.follow(m, b, seen)
		if found == nil {
			continue
		}
		for _, name := range s.testMethods(owner, found, append(slices.Clone(seen), key)) {
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	return names
}

func (s *scanner) assigned(m *module, cls *class, seen []ref) bool {
	if cls.assigned {
		return true
	}
	key := ref{cls.module, cls.name}
	for _, b := range cls.bases {
		_, found, owner, _ := s.follow(m, b, seen)
		if found != nil && s.assigned(owner, found, append(slices.Clone(seen), key)) {
			return true
		}
	}
	return false
}

// Discover returns the ids `python -m unittest discover -s START -t TOP -p
// PATTERN` loads, without importing. It mirrors TestLoader.discover: files
// under root/start in sorted order whose name is a module name matching the
// pattern, directories entered only when they hold __init__.py (whose own
// module is loaded too), and every TestCase class a module binds, an imported
// one included under its defining module's name. It returns nil when start is
// not a directory, or is below top and not a package (unittest refuses both).
func Discover(root, start, top, pattern string) *Scan {
	startDir, topDir := absPath(root, start), absPath(root, top)
	if info, err := os.Stat(startDir); err != nil || !info.IsDir() {
		return nil
	}
	if startDir != topDir && !isFile(filepath.Join(startDir, "__init__.py")) {
		return nil
	}
	s := &scanner{top: topDir, parsed: map[string]*module{}}
	scan := &Scan{}
	if startDir != topDir && !s.load(scan, filepath.Join(startDir, "__init__.py")) {
		return scan
	}
	s.walk(scan, startDir, pattern)
	return scan
}

func absPath(root, rel string) string {
	if !filepath.IsAbs(rel) {
		rel = filepath.Join(root, rel)
	}
	abs, err := filepath.Abs(rel)
	if err != nil {
		return filepath.Clean(rel)
	}
	return abs
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func (s *scanner) walk(scan *Scan, dir, pattern string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries { // sorted by name, as Python's sorted(os.listdir())
		name := e.Name()
		path := filepath.Join(dir, name)
		info, err := os.Stat(path)
		switch {
		case err != nil:
		case info.Mode().IsRegular():
			if moduleFile(name) && pytext.FnMatch(name, pattern) {
				s.load(scan, path)
			}
		case info.IsDir() && isFile(filepath.Join(path, "__init__.py")):
			if s.load(scan, filepath.Join(path, "__init__.py")) {
				s.walk(scan, path, pattern)
			}
		}
	}
}

// moduleFile is unittest.loader.VALID_MODULE_NAME: the files discovery may
// import, `[_a-z]\w*\.py$` ignoring case.
func moduleFile(name string) bool {
	stem := name[:max(0, len(name)-3)]
	if len(name) < 4 || !strings.EqualFold(name[len(name)-3:], ".py") || stem == "" {
		return false
	}
	first, size := utf8.DecodeRuneInString(stem)
	if first != '_' && !(first >= 'a' && first <= 'z' || first >= 'A' && first <= 'Z') {
		return false
	}
	for _, r := range stem[size:] {
		if r != '_' && !unicode.IsLetter(r) && !unicode.IsNumber(r) {
			return false
		}
	}
	return true
}

// moduleName is the dotted name of the module at path under top.
func (s *scanner) moduleName(path string) string {
	rel, err := filepath.Rel(s.top, path)
	if err != nil {
		rel = path
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if last := parts[len(parts)-1]; last == "__init__.py" {
		parts = parts[:len(parts)-1]
	} else {
		parts[len(parts)-1] = last[:max(0, len(last)-len(".py"))]
	}
	return strings.Join(parts, ".")
}

// load adds one module's tests. It returns false when the module's
// load_tests stops the walk below a package.
func (s *scanner) load(scan *Scan, path string) bool {
	name := s.moduleName(path)
	m := s.module(name, path)
	if m == nil {
		scan.Uncertain = append(scan.Uncertain, name)
		return true
	}
	if m.loadTests {
		scan.Uncertain = append(scan.Uncertain, name)
		return false
	}
	for _, key := range m.bindings.keys { // loadTestsFromModule reads every bound name
		b := m.bindings.m[key]
		if b.kind != "class" {
			continue
		}
		owner, cls := s.lookup(ref{b.module, b.name})
		if cls == nil {
			continue
		}
		kind := s.kind(owner, cls, nil)
		methods := s.testMethods(owner, cls, nil)
		switch {
		case kind == "unknown":
			if len(methods) > 0 {
				scan.Uncertain = append(scan.Uncertain, cls.module+"."+cls.name)
			}
		case kind != "testcase":
		case s.assigned(owner, cls, nil):
			scan.Uncertain = append(scan.Uncertain, cls.module+"."+cls.name)
		default:
			for _, method := range methods {
				scan.IDs = append(scan.IDs, cls.module+"."+cls.name+"."+method)
			}
		}
	}
	return true
}

// absolute is the absolute name a `from` import names, level dots up from
// module; "" when there is none.
func absolute(module string, pkg bool, level int, name string) string {
	if level == 0 {
		return name
	}
	parts := strings.Split(module, ".")
	if !pkg {
		parts = parts[:len(parts)-1]
	}
	if level-1 > len(parts) {
		return ""
	}
	out := slices.Clone(parts[:len(parts)-(level-1)])
	if name != "" {
		out = append(out, name)
	}
	return strings.Join(out, ".")
}

var compoundKeywords = map[string]bool{
	"class": true, "if": true, "for": true, "while": true, "try": true, "with": true, "else": true,
	"elif": true, "except": true, "finally": true, "async": true,
}

// readModule reads the statements of a module's top level: its classes,
// functions and imports, in source order. It reports false for a statement it
// cannot read (a malformed class header, import or def).
func readModule(name string, pkg bool, lines []logicalLine) (*module, bool) {
	m := &module{name: name, classes: map[string]*class{}, bindings: &bindings{m: map[string]binding{}}}
	for i := 0; i < len(lines); i++ {
		toks := lines[i].toks
		if lines[i].indent != 0 {
			continue // inside the block of an earlier statement
		}
		switch {
		case toks[0].is('n', "class"):
			end := i + 1
			for end < len(lines) && lines[end].indent > 0 {
				end++
			}
			cls, ok := readClass(name, toks, lines[i+1:end])
			if !ok {
				return nil, false
			}
			m.classes[cls.name] = cls
			m.bindings.set(cls.name, binding{"class", name, cls.name})
		case toks[0].is('n', "def") || len(toks) > 1 && toks[0].is('n', "async") && toks[1].is('n', "def"):
			at := 1
			if toks[0].is('n', "async") {
				at = 2
			}
			if len(toks) <= at || toks[at].kind != 'n' || pyKeywords[toks[at].text] {
				return nil, false
			}
			m.loadTests = m.loadTests || toks[at].text == "load_tests"
			m.bindings.pop(toks[at].text)
		case toks[0].kind == 'o' && toks[0].text == "@" || toks[0].kind == 'n' && compoundKeywords[toks[0].text]:
		default:
			for _, stmt := range depthSplit(toks, ";") {
				if len(stmt) == 0 {
					continue
				}
				var ok bool
				switch {
				case stmt[0].is('n', "import"):
					ok = readImport(m, stmt)
				case stmt[0].is('n', "from"):
					ok = readFrom(m, pkg, stmt)
				default:
					ok = true
				}
				if !ok {
					return nil, false
				}
			}
		}
	}
	return m, true
}

// readClass reads a class header and the direct statements of its body.
func readClass(module string, header []token, body []logicalLine) (*class, bool) {
	if len(header) < 2 || header[1].kind != 'n' || pyKeywords[header[1].text] {
		return nil, false
	}
	cls := &class{module: module, name: header[1].text}
	at := 2
	if at < len(header) && header[at].is('o', "[") { // type parameters
		if at = closing(header, at); at < 0 {
			return nil, false
		}
		at++
	}
	if at < len(header) && header[at].is('o', "(") {
		end := closing(header, at)
		if end < 0 {
			return nil, false
		}
		cls.bases = readBases(header[at+1 : end])
		at = end + 1
	}
	if at >= len(header) || !header[at].is('o', ":") {
		return nil, false
	}
	cls.readStatements(header[at+1:])
	if len(body) > 0 {
		for _, line := range body {
			if line.indent == body[0].indent {
				cls.readLine(line.toks)
			}
		}
	}
	return cls, true
}

// readLine reads one line at the class body's own indentation.
func (cls *class) readLine(toks []token) {
	first := toks[0]
	switch {
	case first.is('n', "def"):
		cls.addMethod(toks, 1)
	case first.is('n', "async") && len(toks) > 1 && toks[1].is('n', "def"):
		cls.addMethod(toks, 2)
	case first.is('o', "@") || first.kind == 'n' && compoundKeywords[first.text]:
	default:
		cls.readStatements(toks)
	}
}

func (cls *class) addMethod(toks []token, at int) {
	if len(toks) <= at || toks[at].kind != 'n' {
		return
	}
	if name := toks[at].text; strings.HasPrefix(name, testPrefix) && !slices.Contains(cls.own, name) {
		cls.own = append(cls.own, name)
	}
}

// readStatements reads the simple statements of toks, split at semicolons: an
// assignment that binds a test* name sets assigned.
func (cls *class) readStatements(toks []token) {
	for _, stmt := range depthSplit(toks, ";") {
		if len(stmt) > 0 && assignsTest(stmt) {
			cls.assigned = true
		}
	}
}

// assignsTest reports whether a simple statement binds a name that starts with
// test: `test_x = ...` (a plain name among the targets of a chain, so not a
// tuple, attribute or subscript) or `test_x: T [= ...]`.
func assignsTest(stmt []token) bool {
	named := func(t token) bool {
		return t.kind == 'n' && !pyKeywords[t.text] && strings.HasPrefix(t.text, testPrefix)
	}
	if len(stmt) >= 2 && stmt[1].is('o', ":") && stmt[0].kind == 'n' && !pyKeywords[stmt[0].text] {
		return named(stmt[0])
	}
	targets := depthSplit(stmt, "=")
	for _, target := range targets[:len(targets)-1] {
		if len(target) == 1 && named(target[0]) {
			return true
		}
	}
	return false
}

// readBases reads the base-class list of a class header: the positional
// arguments, not the keywords and not **mappings. A starred one is a base that
// is not a dotted name.
func readBases(toks []token) []base {
	var out []base
	for _, arg := range depthSplit(toks, ",") {
		switch {
		case len(arg) == 0:
		case arg[0].is('o', "**"):
		case arg[0].is('o', "*"):
			out = append(out, base{})
		case len(arg) >= 2 && arg[0].kind == 'n' && arg[1].is('o', "="):
		default:
			out = append(out, dottedBase(arg))
		}
	}
	return out
}

// dottedBase is Python's _dotted of an expression: a name, or an attribute
// chain of names, with any parentheses around the whole of it dropped.
func dottedBase(toks []token) base {
	for len(toks) >= 2 && toks[0].is('o', "(") && closing(toks, 0) == len(toks)-1 {
		toks = toks[1 : len(toks)-1]
	}
	var parts []string
	for n := 0; n < len(toks); n += 2 {
		if toks[n].kind != 'n' || pyKeywords[toks[n].text] {
			return base{}
		}
		parts = append(parts, toks[n].text)
		if n+1 < len(toks) && !toks[n+1].is('o', ".") {
			return base{}
		}
		if n+2 == len(toks) {
			return base{} // a dot with nothing after it
		}
	}
	if len(parts) == 0 {
		return base{}
	}
	return base{strings.Join(parts, "."), true}
}

// dotted reads a dotted name at toks[at:], returning it and the index after.
func dotted(toks []token, at int) (string, int, bool) {
	var parts []string
	for {
		if at >= len(toks) || toks[at].kind != 'n' || pyKeywords[toks[at].text] {
			return "", at, false
		}
		parts = append(parts, toks[at].text)
		at++
		if at < len(toks) && toks[at].is('o', ".") {
			at++
			continue
		}
		return strings.Join(parts, "."), at, true
	}
}

type alias struct{ name, as string }

// aliases reads `NAME [as NAME], ...` (a trailing comma allowed when the list
// is parenthesised) from toks.
func aliases(toks []token, dottedNames bool) ([]alias, bool) {
	var out []alias
	for n, item := range depthSplit(toks, ",") {
		if len(item) == 0 {
			if n == len(depthSplit(toks, ","))-1 && n > 0 {
				continue // a trailing comma
			}
			return nil, false
		}
		var name string
		at := 0
		if dottedNames {
			var ok bool
			if name, at, ok = dotted(item, 0); !ok {
				return nil, false
			}
		} else {
			if item[0].kind == 'o' && item[0].text == "*" && len(item) == 1 {
				out = append(out, alias{name: "*"})
				continue
			}
			if item[0].kind != 'n' || pyKeywords[item[0].text] {
				return nil, false
			}
			name, at = item[0].text, 1
		}
		a := alias{name: name}
		if at < len(item) {
			if len(item) != at+2 || !item[at].is('n', "as") || item[at+1].kind != 'n' || pyKeywords[item[at+1].text] {
				return nil, false
			}
			a.as = item[at+1].text
		}
		out = append(out, a)
	}
	return out, true
}

// readImport reads `import a.b as c, d` into the module's bindings.
func readImport(m *module, stmt []token) bool {
	list, ok := aliases(stmt[1:], true)
	if !ok || len(list) == 0 {
		return false
	}
	for _, a := range list {
		if a.as != "" {
			m.bindings.set(a.as, binding{"module", a.name, ""})
		} else {
			head, _, _ := strings.Cut(a.name, ".")
			m.bindings.set(head, binding{"module", head, ""})
		}
	}
	return true
}

// readFrom reads `from [dots]module import names` into the module's bindings:
// each name is a class of the source module, or a module of it.
func readFrom(m *module, pkg bool, stmt []token) bool {
	at, level := 1, 0
	for at < len(stmt) && (stmt[at].is('o', ".") || stmt[at].is('o', "...")) {
		level += len(stmt[at].text)
		at++
	}
	from := ""
	if at < len(stmt) && !stmt[at].is('n', "import") {
		var ok bool
		if from, at, ok = dotted(stmt, at); !ok {
			return false
		}
	}
	if at >= len(stmt) || !stmt[at].is('n', "import") || (level == 0 && from == "") {
		return false
	}
	names := stmt[at+1:]
	if len(names) >= 2 && names[0].is('o', "(") && closing(names, 0) == len(names)-1 {
		names = names[1 : len(names)-1]
	}
	list, ok := aliases(names, false)
	if !ok || len(list) == 0 {
		return false
	}
	source := absolute(m.name, pkg, level, from)
	for _, a := range list {
		if a.name == "*" || source == "" {
			continue
		}
		key := a.as
		if key == "" {
			key = a.name
		}
		m.bindings.set(key, binding{"class", source, a.name})
	}
	return true
}

// builtinNames is dir(builtins) of Python 3.13: a base named like one is a
// plain class, not an unknown one.
var builtinNames = func() map[string]bool {
	set := map[string]bool{}
	for _, name := range strings.Fields(`ArithmeticError AssertionError AttributeError BaseException
		BaseExceptionGroup BlockingIOError BrokenPipeError BufferError BytesWarning ChildProcessError
		ConnectionAbortedError ConnectionError ConnectionRefusedError ConnectionResetError DeprecationWarning
		EOFError Ellipsis EncodingWarning EnvironmentError Exception ExceptionGroup False FileExistsError
		FileNotFoundError FloatingPointError FutureWarning GeneratorExit IOError ImportError ImportWarning
		IndentationError IndexError InterruptedError IsADirectoryError KeyError KeyboardInterrupt LookupError
		MemoryError ModuleNotFoundError NameError None NotADirectoryError NotImplemented NotImplementedError
		OSError OverflowError PendingDeprecationWarning PermissionError ProcessLookupError PythonFinalizationError
		RecursionError ReferenceError ResourceWarning RuntimeError RuntimeWarning StopAsyncIteration
		StopIteration SyntaxError SyntaxWarning SystemError SystemExit TabError TimeoutError True TypeError
		UnboundLocalError UnicodeDecodeError UnicodeEncodeError UnicodeError UnicodeTranslateError
		UnicodeWarning UserWarning ValueError Warning ZeroDivisionError __build_class__ __debug__ __doc__
		__import__ __loader__ __name__ __package__ __spec__ abs aiter all anext any ascii bin bool breakpoint
		bytearray bytes callable chr classmethod compile complex copyright credits delattr dict dir divmod
		enumerate eval exec exit filter float format frozenset getattr globals hasattr hash help hex id input
		int isinstance issubclass iter len license list locals map max memoryview min next object oct open ord
		pow print property quit range repr reversed round set setattr slice sorted staticmethod str sum super
		tuple type vars zip`) {
		set[name] = true
	}
	return set
}()
