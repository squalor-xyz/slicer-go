package model

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
)

func value(t *testing.T, s string) jsonio.Value {
	t.Helper()
	v, e := jsonio.Decode([]byte(s))
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func encoded(t *testing.T, v jsonio.Value) string {
	t.Helper()
	b, e := jsonio.Encode(v)
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}
func equal(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v; want %#v", got, want)
	}
}
func errorCode(t *testing.T, err error, code string) {
	t.Helper()
	var e *serr.SlicerError
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("got %v; want code %s", err, code)
	}
}
func index(t *testing.T, text string) *Index {
	t.Helper()
	i, e := IndexFromDict(value(t, text))
	if e != nil {
		t.Fatal(e)
	}
	return i
}
func slice(t *testing.T, text, marker string) *Slice {
	t.Helper()
	s, e := SliceFromDict(value(t, text), marker)
	if e != nil {
		t.Fatal(e)
	}
	return s
}

// Files under testdata/python were written by the Python slicer CLI, except
// slices/retired/S90.json, a hand-written legacy slice with no boundary key.
func readFile(t *testing.T, path string) string {
	t.Helper()
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}

func TestIndex_RoundTrip_ByteIdentical(t *testing.T) {
	b, e := os.ReadFile("testdata/python/index.json")
	if e != nil {
		t.Fatal(e)
	}
	i := index(t, string(b))
	equal(t, encoded(t, i.ToDict()), string(b))
	i.Items[0].Title = "edited"
	if !strings.Contains(encoded(t, i.ToDict()), `"title": "edited"`) {
		t.Fatal("serialization ignored model edit")
	}
}

func TestIndex_OlderSchema_LiftsWithoutWrite(t *testing.T) {
	b, e := os.ReadFile("testdata/older-index.json")
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(t.TempDir(), "index.json")
	if e = os.WriteFile(path, b, 0600); e != nil {
		t.Fatal(e)
	}
	for version := 5; version <= 11; version++ {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			i := index(t, strings.Replace(string(b), `"version": 5`, fmt.Sprintf(`"version": %d`, version), 1))
			equal(t, i.Version, version)
			equal(t, i.Catalog.ToDict(), (&Catalog{NextID: 1, IDPrefix: "C", IDWidth: 2}).ToDict())
			it := i.Items[0]
			equal(t, it.Parent, "")
			equal(t, len(it.Cites), 0)
			equal(t, it.Readiness, (*Readiness)(nil))
			equal(t, it.NoteRecords[0].RetractedAt, "")
			// A schema-5 note record without retraction or stale_after keys.
			n := i.Items[1].NoteRecords[0]
			equal(t, [5]string{n.ID, n.Text, n.RetractedBy, n.RetractedAt, n.RetractedReason}, [5]string{"n1", "before retraction fields", "", "", ""})
			equal(t, n.StaleAfter, "")
			equal(t, n.Retracted(), false)
		})
	}
	after, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	equal(t, string(after), string(b))
}

func TestIndex_NewerSchema_SchemaTooNew(t *testing.T) {
	_, e := IndexFromDict(value(t, `{"version":12,"items":false}`))
	errorCode(t, e, "schema_too_new")
}

func TestNotes_LegacyStrings_LiftToRecords(t *testing.T) {
	i := index(t, `{"items":[{"id":"S01","title":"t","status":"open","notes":["one","two"]}]}`)
	equal(t, i.Items[0].NoteRecords, []NoteRecord{{ID: "S01:legacy:0", Text: "one"}, {ID: "S01:legacy:1", Text: "two"}})
	equal(t, i.Items[0].Notes(), []string{"one", "two"})
}

func TestSpecDigest_MatchesPython(t *testing.T) {
	i := index(t, readFile(t, "testdata/python/index.json")).Items[0]
	s := slice(t, readFile(t, "testdata/python/slices/S01.json"), "")
	equal(t, SpecDigest(s), "sha256:6f7248435e5391e4b563ae92226a0067c289cf9beb363b4b0cbbae56cf83f800")
	equal(t, SpecDigest(s), i.Readiness.Digest)
	equal(t, ReadinessOf(&i, s), any(true))
	equal(t, ReadinessReason(&i, s), "checked")
}

// TestItem_PublicDict_MatchesPython compares against `slicer show --json`,
// whose leading members are the Python Item.to_dict output.
func TestItem_PublicDict_MatchesPython(t *testing.T) {
	i := index(t, readFile(t, "testdata/python/index.json")).Items[0]
	show := value(t, readFile(t, "testdata/python/show-S01.json")).(jsonio.Object)
	var want jsonio.Object
	for _, m := range show {
		want = append(want, m)
		if m.Key == "fields" {
			break
		}
	}
	equal(t, encoded(t, i.ToDict()), encoded(t, want))
}

func TestSlice_OrderedSectionsAndBoundary(t *testing.T) {
	s := slice(t, `{"id":"S01","title":"t","sections":[{"heading":"H","body":"first\n\nSTOP here\n\nlast"},{"heading":"H","body":"STOP second"}]}`, "STOP")
	equal(t, s.Boundary, "STOP here")
	equal(t, s.Sections, []Section{{"H", "first\n\nlast"}, {"H", "STOP second"}})
	equal(t, s.Section("H"), &s.Sections[0])
	equal(t, s.Section("absent"), (*Section)(nil))
	equal(t, encoded(t, s.ToDict()), encoded(t, value(t, `{"id":"S01","title":"t","lead":[],"depends_note":null,"findings_note":"","size":"","flags":[],"trees_note":"","trees_plural":false,"boundary":"STOP here","sections":[{"heading":"H","body":"first\n\nlast"},{"heading":"H","body":"STOP second"}],"notes":[]}`)))
}

func TestSlice_BoundaryPresence(t *testing.T) {
	for _, tc := range []struct{ name, text, marker, want string }{{"explicit", `"boundary":"",`, "STOP", ""}, {"disabled", "", "", ""}, {"lead", "", "STOP", "STOP body"}} {
		t.Run(tc.name, func(t *testing.T) {
			s := slice(t, `{"id":"S","title":"t",`+tc.text+`"lead":["STOP lead"],"sections":[{"heading":"H","body":"STOP body"}]}`, tc.marker)
			equal(t, s.Boundary, tc.want)
			equal(t, s.Lead, []string{"STOP lead"})
			if tc.name != "lead" {
				equal(t, s.Sections[0].Body, "STOP body")
			} else {
				equal(t, s.Boundary, "STOP body")
			}
		})
	}
	_, e := SliceFromDict(value(t, `{"id":"S","title":"t","boundary":null}`), "STOP")
	errorCode(t, e, "corrupt")
}

func TestItem_PublicAndPersistence(t *testing.T) {
	i := index(t, `{"items":[{"id":"S","title":"t","status":"open","claim":{"owner":"Ada","at":"now"},"readiness":{"by":"Ada","digest":"d"},"note_records":[{"id":"n","kind":"check","text":"date — text","created_at":"now","attempt":2,"verified_by":"human:Ada","retracted_at":"later"}],"fields":{"pass":"v1","wave":2}}]}`).Items[0]
	equal(t, i.Notes(), []string{"date — [retracted] [check] text"})
	pub := encoded(t, i.ToDict())
	stored := encoded(t, i.PersistedDict())
	for _, part := range []string{`"notes": [`, `"trust": "human-reviewed"`, `"release_target": "v1"`, `"wave": 2`} {
		if !strings.Contains(pub, part) {
			t.Fatalf("public missing %s", part)
		}
	}
	for _, part := range []string{`"notes":`, `"trust":`, `"release_target":`} {
		if strings.Contains(stored, part) {
			t.Fatalf("stored derived %s", part)
		}
	}
	equal(t, strings.Contains(stored, `"wave": 2`), true)
	i.Wave = nil
	equal(t, strings.Contains(encoded(t, i.PersistedDict()), `"wave":`), false)
}

// TestItem_UntypedTextFieldsLoadAsPython checks that short_title, fields.size
// and fields.findings load whatever JSON value is stored, as Python's
// Item.from_dict does with d.get, and are written back unchanged; missing
// ones load as "".
func TestItem_UntypedTextFieldsLoadAsPython(t *testing.T) {
	i, e := IndexFromDict(value(t, `{"items":[{"id":"S","title":"t","status":"open","short_title":5,"fields":{"size":null,"findings":["a",1]}}]}`))
	if e != nil {
		t.Fatal(e)
	}
	fields := map[string]jsonio.Value{}
	for _, m := range i.Items[0].PersistedDict() {
		fields[m.Key] = m.Value
		if m.Key == "fields" {
			for _, f := range m.Value.(jsonio.Object) {
				fields["fields."+f.Key] = f.Value
			}
		}
	}
	equal(t, fields["short_title"], jsonio.Value(jsonio.Number("5")))
	equal(t, fields["fields.size"], jsonio.Value(jsonio.Null{}))
	equal(t, fields["fields.findings"], jsonio.Value(jsonio.Array{jsonio.String("a"), jsonio.Number("1")}))

	stored := encoded(t, index(t, `{"items":[{"id":"S","title":"t","status":"open"}]}`).Items[0].PersistedDict())
	zero := encoded(t, (&Item{}).PersistedDict())
	for _, part := range []string{`"short_title": ""`, `"size": ""`, `"findings": ""`} {
		if !strings.Contains(stored, part) {
			t.Errorf("missing fields: stored item lacks %s:\n%s", part, stored)
		}
		if !strings.Contains(zero, part) {
			t.Errorf("zero Item lacks %s:\n%s", part, zero)
		}
	}
}

func TestReadiness_Derived(t *testing.T) {
	s := &Slice{Title: "t"}
	i := Item{}
	equal(t, ReadinessOf(&i, s), any(false))
	equal(t, ReadinessReason(&i, s), "no_slice")
	i.HasSlice = true
	equal(t, ReadinessReason(&i, s), "not_checked")
	i.Readiness = &Readiness{By: "Ada", Digest: SpecDigest(s)}
	equal(t, ReadinessOf(&i, s), any(true))
	equal(t, ReadinessReason(&i, s), "checked")
	s.Title = "changed"
	equal(t, ReadinessOf(&i, s), any("stale"))
	equal(t, ReadinessReason(&i, s), "spec_changed")
	equal(t, ReadinessOf(&i, nil), any("stale"))
	equal(t, ReadinessReason(&i, nil), "slice_missing")
}

func TestModel_CorruptRecords(t *testing.T) {
	for _, extra := range []string{`"claim":true`, `"claim":{"owner":"a"}`, `"readiness":null`, `"readiness":{"by":"a"}`, `"note_records":[{}]`, `"note_records":[{"id":"n","kind":"","text":"","created_at":"","by":1}]`, `"fields":{"parent":false}`, `"fields":{"cites":[1]}`, `"fields":{"key":1}`, `"fields":{"discovered_from":null}`, `"fields":{"attempts":true}`, `"fields":{"attempts":-1}`, `"fields":{"wave":"2"}`, `"fields":{"effort":4}`} {
		t.Run(extra, func(t *testing.T) {
			_, e := IndexFromDict(value(t, `{"items":[{"id":"S","title":"t","status":"open",`+extra+`}]}`))
			errorCode(t, e, "corrupt")
		})
	}
	for _, c := range []string{`false`, `{"id_prefix":""}`, `{"records":{}}`, `{"records":[{"id":"C","title":"t","kind":"bad"}]}`, `{"records":[{"id":"C","title":"t","kind":"goal","status":"bad"}]}`} {
		t.Run(c, func(t *testing.T) { _, e := IndexFromDict(value(t, `{"catalog":`+c+`}`)); errorCode(t, e, "corrupt") })
	}
}

func TestLogEntry_OrderedSerialization(t *testing.T) {
	l, e := LogEntryFromDict(value(t, `{"when":"now","item":"S","action":"start"}`))
	if e != nil {
		t.Fatal(e)
	}
	equal(t, encoded(t, l.ToDict()), encoded(t, value(t, `{"when":"now","item":"S","action":"start","from":"","to":"","note":""}`)))
	l.By = "Ada"
	equal(t, encoded(t, l.ToDict()), encoded(t, value(t, `{"when":"now","item":"S","action":"start","from":"","to":"","note":"","by":"Ada"}`)))
}

func TestRoundTrip_PythonCheckoutState(t *testing.T) {
	src := os.Getenv("SLICER_PY_SRC")
	if src == "" {
		t.Skip("SLICER_PY_SRC not set")
	}
	if !filepath.IsAbs(src) {
		src = filepath.Join("..", "..", src)
	}
	indexes, slices, decoded := roundTripState(t, filepath.Join(filepath.Dir(src), ".slicer"))
	t.Logf("compared %d index files and %d slice files; decoded %d legacy slice files only", indexes, slices, decoded)
	if e := comparedEnough(indexes, slices); e != nil {
		t.Fatal(e)
	}
}

// comparedEnough requires the byte comparison to have covered at least one
// index file and one slice file, so an all-legacy checkout cannot pass.
func comparedEnough(indexes, slices int) error {
	if indexes < 1 || slices < 1 {
		return fmt.Errorf("compared %d index and %d slice files; want at least 1 each", indexes, slices)
	}
	return nil
}

func TestRoundTrip_CheckoutNeedsComparedFiles(t *testing.T) {
	for _, tc := range []struct{ indexes, slices int }{{0, 1}, {1, 0}, {0, 0}} {
		if comparedEnough(tc.indexes, tc.slices) == nil {
			t.Fatalf("compared %d index and %d slice files accepted", tc.indexes, tc.slices)
		}
	}
	if e := comparedEnough(1, 1); e != nil {
		t.Fatal(e)
	}
}

// testdata/python/slices/done/S01.json was written by Python `slicer done`;
// slices/retired/S90.json is a hand-written legacy slice with no boundary key.
func TestRoundTrip_PythonFixtureState(t *testing.T) {
	indexes, slices, decoded := roundTripState(t, "testdata/python")
	equal(t, [3]int{indexes, slices, decoded}, [3]int{1, 2, 1})
}

// sliceKeys are the members Slice.ToDict writes; a slice file missing any of
// them predates schema 11 and is only decoded.
var sliceKeys = []string{"id", "title", "lead", "depends_note", "findings_note", "size", "flags", "trees_note", "trees_plural", "boundary", "sections", "notes"}

func hasSliceKeys(v jsonio.Value) bool {
	o, _ := v.(jsonio.Object)
	for _, k := range sliceKeys {
		found := false
		for _, m := range o {
			found = found || m.Key == k
		}
		if !found {
			return false
		}
	}
	return true
}

// roundTripState copies root/index.json and every *.json under root/slices
// (subdirectories such as done/ included) into a temp directory and decodes
// each copy. The index and every slice file carrying all schema-11 keys must
// re-encode to identical bytes; legacy slice files are decoded only.
func roundTripState(t *testing.T, root string) (indexes, slices, decoded int) {
	t.Helper()
	var paths []string
	e := filepath.WalkDir(filepath.Join(root, "slices"), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && filepath.Ext(path) == ".json" {
			paths = append(paths, path)
		}
		return err
	})
	if e != nil {
		t.Fatal(e)
	}
	files := append([]string{filepath.Join(root, "index.json")}, paths...)
	if len(paths) == 0 {
		t.Fatal("no slice files found")
	}
	dir := t.TempDir()
	counts := map[string]int{}
	for n, path := range files {
		name, _ := filepath.Rel(root, path)
		t.Run(name, func(t *testing.T) {
			b, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			copyPath := filepath.Join(dir, fmt.Sprintf("%d.json", n))
			if e = os.WriteFile(copyPath, b, 0600); e != nil {
				t.Fatal(e)
			}
			copied, e := os.ReadFile(copyPath)
			if e != nil {
				t.Fatal(e)
			}
			var out jsonio.Value
			if n == 0 {
				out = index(t, string(copied)).ToDict()
				counts["index"]++
			} else {
				s := slice(t, string(copied), "")
				if !hasSliceKeys(value(t, string(copied))) {
					counts["decoded"]++
					return
				}
				out = s.ToDict()
				counts["slice"]++
			}
			if got := []byte(encoded(t, out)); !bytes.Equal(got, copied) {
				t.Fatalf("not byte-identical: %s (got %d bytes, want %d)", path, len(got), len(copied))
			}
		})
	}
	return counts["index"], counts["slice"], counts["decoded"]
}
