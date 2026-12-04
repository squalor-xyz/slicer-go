package jsonio

import (
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
)

// writeFile writes data to name in a new temporary directory and returns the
// path. The fixtures live here rather than in testdata/, which holds exactly
// what testdata/gen.py writes.
func fixture(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// wantCorrupt fails unless err is a *SlicerError with code corrupt and
// exactly the message want.
func wantCorrupt(t *testing.T, err error, want string) {
	t.Helper()
	var e *serr.SlicerError
	if !errors.As(err, &e) {
		t.Fatalf("error = %#v, want a *SlicerError", err)
	}
	if e.Code != "corrupt" {
		t.Errorf("code = %q, want corrupt", e.Code)
	}
	if e.Message != want {
		t.Errorf("message = %q\n         want %q", e.Message, want)
	}
}

func TestRead_InvalidJSON_Corrupt(t *testing.T) {
	path := fixture(t, "index.json", []byte("{"))
	v, err := Read(path)
	if v != nil {
		t.Errorf("value = %#v, want nil", v)
	}
	wantCorrupt(t, err, path+": not valid JSON: Expecting property name enclosed in double quotes: line 1 column 2 (char 1)")

	// Python counts lines and columns in code points, not bytes.
	path = fixture(t, "multi.json", []byte("{\"\u00e9\": 1,\n  x}"))
	_, err = Read(path)
	wantCorrupt(t, err, path+": not valid JSON: Expecting property name enclosed in double quotes: line 2 column 3 (char 11)")

	// Python's read_text turns \r\n and \r into \n before json.loads sees
	// the text, so the char index counts each break once.
	path = fixture(t, "crlf.json", []byte("{\r\n\r\n  x}"))
	_, err = Read(path)
	wantCorrupt(t, err, path+": not valid JSON: Expecting property name enclosed in double quotes: line 3 column 3 (char 5)")
	path = fixture(t, "cr.json", []byte("{\r x}"))
	_, err = Read(path)
	wantCorrupt(t, err, path+": not valid JSON: Expecting property name enclosed in double quotes: line 2 column 2 (char 3)")

	path = fixture(t, "good.json", []byte("{\"a\": [1, \"b\"]}\n"))
	v, err = Read(path)
	if err != nil {
		t.Fatalf("Read(good) error = %v", err)
	}
	want := Object{{Key: "a", Value: Array{Number("1"), String("b")}}}
	if !reflect.DeepEqual(v, want) {
		t.Errorf("Read(good) = %#v, want %#v", v, want)
	}
}

// TestRead_NotUTF8OrMissing checks that bytes that are not UTF-8 give corrupt
// "not valid JSON" with the UnicodeDecodeError text, as Python's read catches
// both errors together, and that a missing file gives the read error itself
// rather than corrupt.
func TestRead_NotUTF8OrMissing(t *testing.T) {
	path := fixture(t, "index.json", []byte("{\"a\": \"\xe2\x82\"}"))
	_, err := Read(path)
	wantCorrupt(t, err, path+": not valid JSON: 'utf-8' codec can't decode bytes in position 7-8: invalid continuation byte")
	// Conflict markers in a file that is not UTF-8 add no note.
	path = fixture(t, "conflict.json", []byte("<<<<<<< HEAD\n\xff\n>>>>>>> topic\n"))
	_, err = Read(path)
	wantCorrupt(t, err, path+": not valid JSON: 'utf-8' codec can't decode byte 0xff in position 13: invalid start byte")

	_, err = Read(filepath.Join(t.TempDir(), "missing.json"))
	var e *serr.SlicerError
	if !errors.Is(err, fs.ErrNotExist) || errors.As(err, &e) {
		t.Errorf("Read(missing) error = %#v, want the not-exist read error", err)
	}
}

func TestRead_ConflictMarkers_Noted(t *testing.T) {
	path := fixture(t, "index.json", []byte("<<<<<<< HEAD\n{}\n=======\n[]\n>>>>>>> topic\n"))
	_, err := Read(path)
	wantCorrupt(t, err, path+": not valid JSON: Expecting value: line 1 column 1 (char 0); it holds merge conflict markers")
}

func TestHasConflictMarkers(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
		want bool
	}{
		{"both", "<<<<<<< HEAD\n{}\n=======\n[]\n>>>>>>> topic\n", true},
		{"crlf", "<<<<<<< HEAD\r\n=======\r\n>>>>>>> topic\r\n", true},
		{"line separator", "<<<<<<< HEAD\u2028>>>>>>> topic", true},
		{"only opening", "<<<<<<< HEAD\n{}\n", false},
		{"only closing", "{}\n>>>>>>> topic\n", false},
		{"no space after opening", "<<<<<<<\n>>>>>>> topic\n", false},
		{"no space after closing", "<<<<<<< HEAD\n>>>>>>>\n", false},
		{"opening not at line start", " <<<<<<< HEAD\n>>>>>>> topic\n", false},
		{"closing not at line start", "<<<<<<< HEAD\n >>>>>>> topic\n", false},
		{"not UTF-8", "<<<<<<< HEAD\n\xff\n>>>>>>> topic\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := fixture(t, "f.json", []byte(tc.data))
			if got := HasConflictMarkers(path); got != tc.want {
				t.Errorf("HasConflictMarkers(%q) = %v, want %v", tc.data, got, tc.want)
			}
		})
	}
	dir := t.TempDir()
	if HasConflictMarkers(filepath.Join(dir, "missing.json")) {
		t.Error("HasConflictMarkers(missing) = true, want false")
	}
	if HasConflictMarkers(dir) {
		t.Error("HasConflictMarkers(directory) = true, want false")
	}
}

func TestReadJSONL_MissingEmptyBlankBad(t *testing.T) {
	got, err := ReadJSONL(filepath.Join(t.TempDir(), "missing.jsonl"))
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("ReadJSONL(missing) = %#v, %v; want an empty list", got, err)
	}

	got, err = ReadJSONL(fixture(t, "empty.jsonl", nil))
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("ReadJSONL(empty) = %#v, %v; want an empty list", got, err)
	}

	// Blank lines, after Python's strip(), are skipped; lines split as
	// str.splitlines() splits them.
	path := fixture(t, "log.jsonl", []byte("{\"a\": 1}\r\n   \r\n\t\n[2]\u2028\u00a0\u2029 \"x\"\x0c\x1f\n"))
	got, err = ReadJSONL(path)
	if err != nil {
		t.Fatalf("ReadJSONL(blank lines) error = %v", err)
	}
	want := []Value{Object{{Key: "a", Value: Number("1")}}, Array{Number("2")}, String("x")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ReadJSONL(blank lines) = %#v, want %#v", got, want)
	}

	path = fixture(t, "utf8.jsonl", []byte("{}\n\xff\n"))
	got, err = ReadJSONL(path)
	if got != nil {
		t.Errorf("ReadJSONL(not UTF-8) = %#v, want nil", got)
	}
	wantCorrupt(t, err, path+": not valid UTF-8: 'utf-8' codec can't decode byte 0xff in position 3: invalid start byte")

	// n counts physical lines from 1, blank ones and \r breaks included; the
	// detail keeps the line's own leading whitespace.
	path = fixture(t, "bad.jsonl", []byte("{\"a\": 1}\n\n  x\n{}\n"))
	_, err = ReadJSONL(path)
	wantCorrupt(t, err, path+":3: not valid JSON: Expecting value: line 1 column 3 (char 2)")

	path = fixture(t, "cr.jsonl", []byte("1\r\n2\r[\n"))
	_, err = ReadJSONL(path)
	wantCorrupt(t, err, path+":3: not valid JSON: Expecting value: line 1 column 2 (char 1)")
}

// pythonCheck loads each hex input as Python's jsonio.read does:
// json.loads(path.read_text(encoding="utf-8")), where read_text decodes UTF-8
// and turns \r\n and \r into \n, and both errors are caught together.
const pythonCheck = `import io, json, sys
for h in sys.argv[1:]:
    data = bytes.fromhex(h)
    try:
        json.loads(io.TextIOWrapper(io.BytesIO(data), encoding="utf-8").read())
        print("ok\t")
    except (json.JSONDecodeError, UnicodeDecodeError) as exc:
        print("error\t" + str(exc))
`

// describe is the Go side of pythonCheck.
func describe(data []byte) string {
	if _, err := loadText(data); err != nil {
		return "error\t" + err.Error()
	}
	return "ok\t"
}

// TestDetail_MatchesPython checks the {detail} text of the readers' corrupt
// messages against the local python3: json.JSONDecodeError for text that is
// not JSON, UnicodeDecodeError for bytes that are not UTF-8, after Python's
// newline translation. It skips when python3 is not on PATH.
func TestDetail_MatchesPython(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skipf("python3 not found: %v", err)
	}
	inputs := []string{
		"{", "", "  ", "x", "-", "[1,", "[1 2]", "{\"a\" 1}", "{\"a\": 1 \"b\"}",
		"1 2", "{}\n\n  ]", "{\"\u00e9\": 1,\n  x}", "\"\u00e9\u00e9\n\"",
		"\"abc", "\"ab\\", "\"a\x01\"", "\"\\x\"", "\"\\u12\"", "\"\\u12zz\"", "\"\\ud800\\u12zz\"",
		"\ufeff{}", "[nul]", "[1, 2]",
		"\xff", "{}\n\xff", "\x80", "\xc0\xaf", "\xc3", "\xe2\x82", "\xe2\x28\xa1",
		"\xe2\x82\x28", "\xe0\x80\x80", "\xed\xa0\x80", "\xf0\x9f\x98", "\xf0\x9f\x28",
		"\xf0\x80\x80\x80", "\xf0\x90\x80(", "\xf4\x90\x80\x80", "\xf5\x80", "ok\xe2",
		"{\r\n\r\n  x}", "{\r x}", "[1,\r\n\r2 3]", "\"a\r\"", "\r\n\xff",
	}
	args := []string{"-I", "-c", pythonCheck}
	for _, in := range inputs {
		args = append(args, hex.EncodeToString([]byte(in)))
	}
	out, err := exec.Command(python, args...).Output()
	if err != nil {
		t.Fatalf("python3: %v", err)
	}
	// Python writes text-mode stdout, which is CRLF on Windows.
	text := strings.ReplaceAll(string(out), "\r\n", "\n")
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(lines) != len(inputs) {
		t.Fatalf("python3 printed %d lines for %d inputs:\n%s", len(lines), len(inputs), out)
	}
	for i, in := range inputs {
		if got := describe([]byte(in)); got != lines[i] {
			t.Errorf("input %q:\n  go     %q\n  python %q", in, got, lines[i])
		}
	}
}
