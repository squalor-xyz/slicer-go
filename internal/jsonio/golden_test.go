package jsonio

import (
	"bytes"
	"flag"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the generated testdata by running testdata/gen.py with python3")

// goldenCases mirrors CASES in testdata/gen.py: each value here must equal the
// Python object there, so that Encode(value) equals testdata/NAME.json.
// Characters that are hard to see are written as UTF-8 byte escapes.
var goldenCases = map[string]Value{
	"unicode_control": Object{
		{"ascii", String("plain text")},
		{"control", String(controlChars())},
		{"del", String("\x7f")},
		{"quote_backslash_slash", String("\"\\/")},
		{"html", String("<a href='x'>&amp;</a>")},
		{"latin", String("café naïve")},
		{"cjk", String("日本語")},
		{"emoji", String("\U0001F600\U0001F44D\U0001F3FD")},
		{"line_separators", String("\xe2\x80\xa8\xe2\x80\xa9")}, // U+2028 U+2029
		{"bom_nbsp", String("\xef\xbb\xbf\xc2\xa0")},            // U+FEFF U+00A0
		{"keys", Object{
			{"tab\tkey", Int(1)},
			{"ключ", Int(2)},
			{"", Int(3)},
			{"nl\n", Int(4)},
		}},
	},
	"empty_containers": Object{
		{"object", Object{}},
		{"array", Array{}},
		{"nested", Array{Object{}, Array{}, Array{Array{}}, Object{{"a", Object{}}}}},
		{"string", String("")},
	},
	"empty_object": Object{},
	"empty_array":  Array{},
	"floats": Array{
		Float(0.0),
		Float(math.Copysign(0, -1)),
		Float(1.0),
		Float(-1.5),
		Float(0.1),
		Float(0.30000000000000004),
		Float(100.0),
		Float(3.141592653589793),
		Float(1234.5678),
		Float(0.001),
		Float(1e-4),
		Float(1e-5),
		Float(2.5e-7),
		Float(1e15),
		Float(9999999999999998.0),
		Float(1e16),
		Float(123456789012345678.0),
		Float(1e22),
		Float(1e100),
		Float(1.7976931348623157e308),
		Float(2.2250738585072014e-308),
		Float(5e-324),
		Float(math.NaN()),
		Float(math.Inf(1)),
		Float(math.Inf(-1)),
	},
	"structure": Object{
		{"zeta", Int(1)},
		{"alpha", Array{Bool(true), Bool(false), Null{}}},
		{"ints", Array{Int(0), Int(-1), Int(math.MaxInt64), Int(math.MinInt64)}},
		{"mixed", Array{
			Object{{"b", String("x")}, {"a", Array{Int(1), Object{{"c", Null{}}}}}},
			String("s"),
			Float(2.5),
		}},
	},
}

// loadsCases mirrors LOADS_CASES in testdata/gen.py: NAME.json is Python's
// dump of json.loads(NAME.input.txt).
var loadsCases = []string{"roundtrip"}

// jsonlCases mirrors JSONL_CASES in testdata/gen.py: AppendJSONL(value) to a
// new file must give testdata/NAME.jsonl.
var jsonlCases = map[string]Value{
	"log_record": Object{
		{"at", String("2026-12-04T15:15:23Z")},
		{"op", String("start")},
		{"id", String("S05")},
		{"by", String("Jöhn Röbbins 日本")},
		{"fields", Object{
			{"status", Object{{"from", String("open")}, {"to", String("started")}}},
			{"tags", Array{String("a"), String("b")}},
			{"empty_object", Object{}},
			{"empty_array", Array{}},
		}},
		{"note", String("line1\nline2\ttab \xe2\x80\xa8 \"q\" \\")}, // U+2028
		{"n", Int(1)},
		{"x", Float(2.5)},
		{"ok", Bool(true)},
		{"nil", Null{}},
	},
}

func controlChars() string {
	var b strings.Builder
	for c := rune(0); c < 0x20; c++ {
		b.WriteRune(c)
	}
	return b.String()
}

func readGolden(t *testing.T, name string) []byte {
	t.Helper()
	want, err := os.ReadFile(filepath.Join("testdata", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return want
}

func assertGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	want := readGolden(t, name)
	if bytes.Equal(got, want) {
		return
	}
	gotLines := strings.SplitAfter(string(got), "\n")
	wantLines := strings.SplitAfter(string(want), "\n")
	for i := 0; i < max(len(gotLines), len(wantLines)); i++ {
		var g, w string
		if i < len(gotLines) {
			g = gotLines[i]
		}
		if i < len(wantLines) {
			w = wantLines[i]
		}
		if g != w {
			t.Fatalf("%s: line %d differs from Python\n got: %q\nwant: %q", name, i+1, g, w)
		}
	}
	t.Fatalf("%s: output differs from Python", name)
}

func encodeGolden(t *testing.T, name string) {
	t.Helper()
	got, err := Encode(goldenCases[name])
	if err != nil {
		t.Fatalf("%s: Encode: %v", name, err)
	}
	assertGolden(t, name, got)
}

func TestEncode_UnicodeAndControlChars_MatchPython(t *testing.T) {
	encodeGolden(t, "unicode_control")
}

func TestEncode_EmptyContainers_MatchPython(t *testing.T) {
	for _, name := range []string{"empty_containers", "empty_object", "empty_array"} {
		encodeGolden(t, name)
	}
}

func TestEncode_Floats_MatchPython(t *testing.T) {
	encodeGolden(t, "floats")
}

func TestEncode_Structure_MatchPython(t *testing.T) {
	encodeGolden(t, "structure")
}

func TestAppendJSONL_Record_MatchPython(t *testing.T) {
	for _, name := range slices.Sorted(maps.Keys(jsonlCases)) {
		path := filepath.Join(t.TempDir(), "log.jsonl")
		if err := AppendJSONL(path, jsonlCases[name]); err != nil {
			t.Fatalf("%s: AppendJSONL: %v", name, err)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(filepath.Join("testdata", name+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s: record differs from Python\n got: %q\nwant: %q", name, got, want)
		}
	}
}

func TestDecode_RoundTrip_MatchPython(t *testing.T) {
	for _, name := range loadsCases {
		input, err := os.ReadFile(filepath.Join("testdata", name+".input.txt"))
		if err != nil {
			t.Fatal(err)
		}
		v, err := Decode(input)
		if err != nil {
			t.Fatalf("%s: Decode: %v", name, err)
		}
		got, err := Encode(v)
		if err != nil {
			t.Fatalf("%s: Encode: %v", name, err)
		}
		assertGolden(t, name, got)
	}
}

func TestDecode_GoldensRoundTripByteIdentical(t *testing.T) {
	names := append(slices.Sorted(maps.Keys(goldenCases)), loadsCases...)
	for _, name := range names {
		want := readGolden(t, name)
		v, err := Decode(want)
		if err != nil {
			t.Fatalf("%s: Decode: %v", name, err)
		}
		got, err := Encode(v)
		if err != nil {
			t.Fatalf("%s: Encode: %v", name, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s: decode then encode changed the bytes\n got: %q\nwant: %q", name, got, want)
		}
	}
}

// generatedFiles lists the files in dir that gen.py writes: every file but
// gen.py itself.
func generatedFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if e.Name() != "gen.py" {
			names = append(names, e.Name())
		}
	}
	return names
}

// TestGoldens_MatchPythonGenerator checks that the committed testdata is what
// testdata/gen.py produces with the local python3. With -update it rewrites
// the testdata instead. It skips when python3 is not on PATH. It checks the
// testdata, not the product code.
// ork:passes-on-base
func TestGoldens_MatchPythonGenerator(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skipf("python3 not found: %v", err)
	}
	outdir := t.TempDir()
	if *update {
		outdir = "testdata"
	}
	cmd := exec.Command(python, "-I", filepath.Join("testdata", "gen.py"), outdir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("gen.py: %v\n%s", err, out)
	}
	if *update {
		return
	}
	generated := generatedFiles(t, outdir)
	committed := generatedFiles(t, "testdata")
	if !slices.Equal(generated, committed) {
		t.Fatalf("gen.py writes %v, testdata holds %v", generated, committed)
	}
	if want := len(goldenCases) + 2*len(loadsCases) + len(jsonlCases); len(generated) != want {
		t.Fatalf("gen.py writes %d files, the Go cases need %d", len(generated), want)
	}
	for _, name := range generated {
		got, err := os.ReadFile(filepath.Join(outdir, name))
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("testdata/%s is stale; rerun with -update", name)
		}
	}
}
