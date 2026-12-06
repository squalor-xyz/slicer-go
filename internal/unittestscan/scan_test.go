package unittestscan

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, text := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// one scans a lone test_x.py at the root, as `python -m unittest discover`.
func one(t *testing.T, src string) *Scan {
	t.Helper()
	scan := Discover(tree(t, map[string]string{"test_x.py": src}), ".", ".", "test*.py")
	if scan == nil {
		t.Fatal("Discover = nil for a directory under its own top")
	}
	return scan
}

func want(t *testing.T, what string, scan *Scan, ids, uncertain []string) {
	t.Helper()
	if !slices.Equal(scan.IDs, ids) || !slices.Equal(scan.Uncertain, uncertain) {
		t.Errorf("%s: ids %q, uncertain %q; want ids %q, uncertain %q", what, scan.IDs, scan.Uncertain, ids, uncertain)
	}
}

// TestSelectPattern: unittest's -k wrapping, `*VALUE*` unless the value holds a star.
func TestSelectPattern(t *testing.T) {
	for in, out := range map[string]string{"foo": "*foo*", "foo*": "foo*", "*": "*", "": "**"} {
		if got := SelectPattern(in); got != out {
			t.Errorf("SelectPattern(%q) = %q, want %q", in, got, out)
		}
	}
}

// TestDiscover_Walk: files in sorted order whose name is a module name that
// matches the pattern, directories entered only when they hold __init__.py
// (whose own module is loaded too), ids as module.Class.method in definition
// order, and start below top only when it is a package.
func TestDiscover_Walk(t *testing.T) {
	root := tree(t, map[string]string{
		"tests/__init__.py": "",
		"tests/test_a.py": "import unittest\n\n\nclass A(unittest.TestCase):\n    def test_x(self): pass\n" +
			"    def helper(self): pass\n    async def test_y(self): pass\n    @staticmethod\n    def test_z(): pass\n",
		"tests/test_b.py":         "import unittest\nclass B(unittest.TestCase):\n  def test_b(self): pass\n",
		"tests/util.py":           "import unittest\nclass U(unittest.TestCase):\n  def test_u(self): pass\n",
		"tests/9bad.py":           "import unittest\nclass N(unittest.TestCase):\n  def test_n(self): pass\n",
		"tests/sub/__init__.py":   "",
		"tests/sub/test_c.py":     "import unittest\nclass C(unittest.TestCase):\n  def test_c(self): pass\n",
		"tests/skipped/test_d.py": "import unittest\nclass D(unittest.TestCase):\n  def test_d(self): pass\n",
	})
	scan := Discover(root, "tests", ".", "test*.py")
	if scan == nil {
		t.Fatal("Discover = nil for a package")
	}
	want(t, "walk", scan, []string{
		"tests.sub.test_c.C.test_c",
		"tests.test_a.A.test_x", "tests.test_a.A.test_y", "tests.test_a.A.test_z",
		"tests.test_b.B.test_b",
	}, nil)
	// A -p pattern picks other files; `util.py` is a module name too.
	scan = Discover(root, "tests", ".", "u*.py")
	want(t, "pattern", scan, []string{"tests.util.U.test_u"}, nil)
	// A module name is matched ignoring case, extension included.
	upper := tree(t, map[string]string{"test_up.PY": "import unittest\nclass U(unittest.TestCase):\n  def test_u(self): pass\n"})
	want(t, "upper extension", Discover(upper, ".", ".", "*.PY"), []string{"test_up.U.test_u"}, nil)
	// A start that is its own top needs no __init__.py.
	scan = Discover(root, "tests/skipped", "tests/skipped", "test*.py")
	want(t, "own top", scan, []string{"test_d.D.test_d"}, nil)
	for _, c := range [][2]string{{"tests/skipped", "."}, {"nothing", "."}, {"tests/test_a.py", "."}} {
		if got := Discover(root, c[0], c[1], "test*.py"); got != nil {
			t.Errorf("Discover(start %q, top %q) = %+v, want nil", c[0], c[1], got)
		}
	}
}

// TestDiscover_Inheritance: a test class counts under its defining module's
// name wherever it is imported, with the methods it inherits after its own.
func TestDiscover_Inheritance(t *testing.T) {
	root := tree(t, map[string]string{
		"tests/__init__.py": "",
		"tests/base.py":     "import unittest\nclass Base(unittest.TestCase):\n    def test_base(self): pass\n",
		"tests/test_b.py":   "from .base import Base\nclass B(Base):\n    def test_b(self): pass\n",
	})
	want(t, "inheritance", Discover(root, "tests", ".", "test*.py"), []string{
		"tests.base.Base.test_base", "tests.test_b.B.test_b", "tests.test_b.B.test_base",
	}, nil)
}

// TestDiscover_Uncertain: what the source cannot settle is listed, so the
// caller stays silent: a base that is not in the tree, a test name bound by
// assignment, load_tests, a file that does not parse.
func TestDiscover_Uncertain(t *testing.T) {
	scan := one(t, "from somewhere import Mixin\nimport unittest\nclass C(Mixin):\n    def test_c(self): pass\n"+
		"class D(object):\n    def test_d(self): pass\nclass E(unittest.TestCase):\n    test_dyn = make()\n"+
		"    def test_e(self): pass\nclass F(unittest.TestCase):\n    test_f: int\nclass G(Mixin):\n    pass\n"+
		"class H(unittest.TestCase):\n    test_a = test_b = 1\nclass I(unittest.TestCase):\n    test_t, test_u = 1, 2\n"+
		"    helper = 1\n    test_aug += 1\nclass J(unittest.TestCase):\n    def test_j(self): pass\n")
	want(t, "uncertain", scan, []string{"test_x.J.test_j"}, []string{"test_x.C", "test_x.E", "test_x.F", "test_x.H"})

	want(t, "load_tests", one(t, "import unittest\ndef load_tests(loader, tests, pattern):\n    return tests\n"+
		"class L(unittest.TestCase):\n    def test_l(self): pass\n"), nil, []string{"test_x"})

	root := tree(t, map[string]string{
		"tests/__init__.py":      "import unittest\n",
		"tests/pkg/__init__.py":  "def load_tests(*a): pass\n",
		"tests/pkg/test_in.py":   "import unittest\nclass A(unittest.TestCase):\n  def test_a(self): pass\n",
		"tests/test_after.py":    "import unittest\nclass B(unittest.TestCase):\n  def test_b(self): pass\n",
		"tests/test_broken.py":   "class A(:\n",
		"tests/test_encoding.py": "\xff\n",
	})
	want(t, "package load_tests", Discover(root, "tests", ".", "test*.py"),
		[]string{"tests.test_after.B.test_b"}, []string{"tests.pkg", "tests.test_broken", "tests.test_encoding"})
	root = tree(t, map[string]string{"tests/__init__.py": "def load_tests(*a): pass\n", "tests/test_a.py": "x = 1\n"})
	want(t, "start load_tests", Discover(root, "tests", ".", "test*.py"), nil, []string{"tests"})
}

// TestDiscover_Imports: how a base names TestCase, and what a binding does.
func TestDiscover_Imports(t *testing.T) {
	want(t, "imports", one(t, "import unittest as ut\nfrom unittest import TestCase as TC\nfrom unittest import *\n"+
		"class A(ut.TestCase):\n    def test_a(self): pass\nclass B(TC):\n    def test_b(self): pass\n"+
		"class C(unittest.TestCase):\n    def test_c(self): pass\n"), []string{"test_x.A.test_a", "test_x.B.test_b", "test_x.C.test_c"}, nil)

	// A name keeps its first position when a class is redefined, and a
	// function of the same name takes the binding away.
	want(t, "redefined", one(t, "import unittest\nclass A(unittest.TestCase):\n    def test_first(self): pass\n"+
		"class B(unittest.TestCase):\n    def test_b(self): pass\nclass A(unittest.TestCase):\n    def test_second(self): pass\n"),
		[]string{"test_x.A.test_second", "test_x.B.test_b"}, nil)
	want(t, "shadowed", one(t, "import unittest\nclass A(unittest.TestCase):\n    def test_a(self): pass\ndef A(): pass\n"+
		"class B(unittest.TestCase):\n    def test_b(self): pass\n"), []string{"test_x.B.test_b"}, nil)

	// Two modules that subclass each other end in unknown, not in a loop.
	root := tree(t, map[string]string{
		"test_x.py": "from test_y import Y\nclass X(Y):\n    def test_x(self): pass\n",
		"test_y.py": "from test_x import X\nclass Y(X):\n    def test_y(self): pass\n",
	})
	want(t, "cycle", Discover(root, ".", ".", "test*.py"), nil,
		[]string{"test_y.Y", "test_x.X", "test_x.X", "test_y.Y"})
}

// TestDiscover_Source: what reads as a statement. A string or comment holds
// no class, a bracketed base spans lines, a semicolon separates statements, a
// nested class or a def under an if is not a test of its class, and a
// backslash continues a line.
func TestDiscover_Source(t *testing.T) {
	want(t, "strings", one(t, "\"\"\"class Fake(unittest.TestCase):\n    def test_fake(self): pass\"\"\"\n"+
		"s = '''\nclass Hidden(unittest.TestCase):\n    def test_hidden(self): pass\n'''\n"+
		"t = f\"{'a'}class Hidden2(unittest.TestCase):\"\n# class Gone(unittest.TestCase):\n"+
		"import unittest\nclass A(unittest.TestCase):\n    def test_a(self): pass\n"), []string{"test_x.A.test_a"}, nil)

	want(t, "shape", one(t, "import unittest as ut\nclass M(\n    ut.TestCase,  # c\n    metaclass=type,\n):  # trailing\n"+
		"    def test_one(self): pass; x = 1\n    if True:\n        def test_nested(self): pass\n"+
		"    def test_two(self):\n        class Inner(ut.TestCase):\n            def test_inner(self): pass\n"+
		"    lam = lambda a=1: a\n    def\\\n test_cont(self): pass\n"+
		"    def test_one(self): pass\n"), []string{"test_x.M.test_one", "test_x.M.test_two", "test_x.M.test_cont"}, nil)

	want(t, "tabs", one(t, "import unittest\nclass T(unittest.TestCase):\n\tdef test_t(self):\n\t\tpass\n"),
		[]string{"test_x.T.test_t"}, nil)
	want(t, "crlf", one(t, "import unittest\r\nclass T(unittest.TestCase):\r\n    def test_t(self):\r\n        pass\r\n"),
		[]string{"test_x.T.test_t"}, nil)
	want(t, "one line", one(t, "import unittest\nclass O(unittest.TestCase): def_x = 1; test_o = 2\n"+
		"class P(unittest.TestCase): pass\nclass Q(unittest.TestCase):\n    pass\n"), nil, []string{"test_x.O"})
	want(t, "generics and keywords", one(t, "import unittest\nclass G[T](unittest.TestCase):\n    def test_g(self): pass\n"+
		"class K(unittest.TestCase, metaclass=type, **opts):\n    def test_k(self): pass\n"+
		"class S(*bases):\n    def test_s(self): pass\nclass W((unittest.TestCase)):\n    def test_w(self): pass\n"+
		"class X(a.b().TestCase):\n    def test_x(self): pass\n"),
		[]string{"test_x.G.test_g", "test_x.K.test_k", "test_x.W.test_w"}, []string{"test_x.S", "test_x.X"})
	want(t, "empty and comments", one(t, ""), nil, nil)
	want(t, "comment only", one(t, "# nothing\n\n   \n"), nil, nil)
	want(t, "no final newline", one(t, "import unittest\nclass A(unittest.TestCase):\n    def test_a(self): pass"),
		[]string{"test_x.A.test_a"}, nil)
	want(t, "numbers and operators", one(t, "import unittest\nx = 1e-5 + 0x1F_0 - .5j ** 2 // 3 >> 1\ny = x if x != 1 else x <= 2\n"+
		"class A(unittest.TestCase):\n    z = {1: 2}[1]\n    def test_a(self, d={'k': 1}): return [d for d in x if d]\n"),
		[]string{"test_x.A.test_a"}, nil)
	want(t, "f-strings", one(t, "import unittest\nx = f\"{y!r:>{w}} {{ {z['k']} }}\" + rf'{a}\\\\' + f'''{\n b }'''\n"+
		"w = f\"{x:'>10}\"\nclass A(unittest.TestCase):\n    def test_a(self): pass\n"), []string{"test_x.A.test_a"}, nil)
}

// TestDiscover_Rebinding: a module's names are read in the order a dict keeps
// them. A class bound again keeps its first place and its last definition; a
// name a def removes goes last when a class takes it again.
func TestDiscover_Rebinding(t *testing.T) {
	head := "import unittest\nclass A(unittest.TestCase):\n    def test_a(self): pass\n" +
		"class B(unittest.TestCase):\n    def test_b(self): pass\n"
	want(t, "rebound", one(t, head+"class A(unittest.TestCase):\n    def test_a2(self): pass\n"),
		[]string{"test_x.A.test_a2", "test_x.B.test_b"}, nil)
	want(t, "removed", one(t, head+"def A(): pass\n"), []string{"test_x.B.test_b"}, nil)
	want(t, "removed then rebound", one(t, head+"def A(): pass\nclass A(unittest.TestCase):\n    def test_a2(self): pass\n"),
		[]string{"test_x.B.test_b", "test_x.A.test_a2"}, nil)
}

// TestDiscover_BadSource: a file that cannot be a Python module is uncertain.
func TestDiscover_BadSource(t *testing.T) {
	for _, src := range []string{
		"class A(:\n", "x = 'abc\n", "def f(:\n", "if x:\npass\n", "  x = 1\n", "x = (1,\n", "x = 1)\n", "x = (1]\n",
		"x = $\n", "def f():\n    x = 1\n  y = 2\n", "x = '''abc\n", "\ufeffx = 1\n", "x = 1 \\", "x = 1 \\ y\n",
		"if x:\n", "x = f'{'\n", "class A:\n    def f(self):\n\tpass\n", "x = \"a\nb\"\n", "x = ?\n", "x = a!\n", "x = `a`\n",
		"x\x00 = 1\n",
	} {
		scan := one(t, src)
		if len(scan.IDs) != 0 || !slices.Equal(scan.Uncertain, []string{"test_x"}) {
			t.Errorf("source %q: ids %q, uncertain %q; want it uncertain", src, scan.IDs, scan.Uncertain)
		}
	}
	// What is valid is not uncertain.
	for _, src := range []string{
		"x = 1\n", "if x:\n    pass\nelse:\n    pass\n", "x = (1,\n     2)\n", "def f(): pass\n", "x = 'a\\\nb'\n",
		"class A:\n    pass\n\n\n    # comment at deeper indent\nx = 1\n", "if x:\n\n    pass\n", "x = [\n\n1]\n",
		"s = '''a\n  b'''\n", "x = 1 # trailing\n", "@dec\nclass A: pass\n", "x = \"it's\"\n", "x = 'say \"hi\"'\n",
		"x = r'\\''\n", "x = b'a' + u'b' + Rb\"c\"\n", "lambda: 0\n", "x = a if b else c\n", "print(a, end='')\n",
		"if x:\n\tpass\n", "if x:\n \tpass\n",
	} {
		if scan := one(t, src); len(scan.Uncertain) != 0 {
			t.Errorf("source %q: uncertain %q; want none", src, scan.Uncertain)
		}
	}
}
