package merge

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
)

// three writes base, ours and theirs into a fresh directory.
func three(t *testing.T, base, ours, theirs string) (string, string, string) {
	t.Helper()
	dir := t.TempDir()
	paths := [3]string{}
	for i, f := range []struct{ name, text string }{{"base", base}, {"ours", ours}, {"theirs", theirs}} {
		paths[i] = filepath.Join(dir, f.name)
		if err := os.WriteFile(paths[i], []byte(f.text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return paths[0], paths[1], paths[2]
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// mergeIndex runs Index and returns its result and the file it left in ours.
func mergeIndex(t *testing.T, base, ours, theirs string) (IndexResult, string) {
	t.Helper()
	b, o, th := three(t, base, ours, theirs)
	res, err := Index(b, o, th)
	if err != nil {
		t.Fatal(err)
	}
	return res, read(t, o)
}

// compact drops the indentation and line breaks of the pretty encoder, so a
// test can name a fragment of the merged document.
func compact(s string) string {
	var b strings.Builder
	for _, line := range strings.Split(s, "\n") {
		b.WriteString(strings.TrimSpace(line))
	}
	return strings.ReplaceAll(b.String(), `": `, `":`)
}

func TestMergeIndex_ReadinessConflict_ReportsPath(t *testing.T) {
	base := `{"version":11,"next_id":2,"items":[{"id":"S01","title":"a","status":"open"}]}`
	ours := `{"version":11,"next_id":2,"items":[{"id":"S01","title":"a","status":"open","readiness":{"by":"kim","at":"","note":"","digest":"d1"}}]}`
	theirs := `{"version":11,"next_id":3,"items":[{"id":"S01","title":"a","status":"open","readiness":{"by":"lee","at":"","note":"","digest":"d2"}},{"id":"S02","title":"b","status":"open"}]}`
	res, got := mergeIndex(t, base, ours, theirs)
	if want := []string{"items/S01/readiness"}; !slices.Equal(res.Conflicts, want) || res.Unreadable {
		t.Errorf("result = %+v; want conflicts %q", res, want)
	}
	want := `{
  "version": 11,
  "next_id": 3,
  "items": [
    {
      "id": "S01",
      "title": "a",
      "status": "open",
      "readiness": {
<<<<<<< ours
        "by": "kim",
=======
        "by": "lee",
>>>>>>> theirs
        "at": "",
        "note": "",
<<<<<<< ours
        "digest": "d1"
=======
        "digest": "d2"
>>>>>>> theirs
      }
    },
    {
      "id": "S02",
      "title": "b",
      "status": "open"
    }
  ]
}
`
	if got != want {
		t.Errorf("ours =\n%s\nwant\n%s", got, want)
	}
}

// Independent edits merge, next_id takes the largest value of the three, and
// claim and fields merge key by key.
func TestMergeIndex_IndependentEdits(t *testing.T) {
	for _, c := range []struct{ name, base, ours, theirs, want string }{
		{"fields of one item",
			`{"items":[{"id":"A","title":"a","status":"open","fields":{"x":1,"y":1}}]}`,
			`{"items":[{"id":"A","title":"b","status":"open","fields":{"x":2,"y":1}}]}`,
			`{"items":[{"id":"A","title":"a","status":"done","fields":{"x":1,"y":2}}]}`,
			`{"items":[{"id":"A","title":"b","status":"done","fields":{"x":2,"y":2}}]}`},
		{"next_id keeps the largest, even below the base",
			`{"next_id":10,"items":[]}`, `{"next_id":3,"items":[]}`, `{"next_id":3,"items":[]}`,
			`{"next_id":10,"items":[]}`},
		{"catalog next_id without one in the base",
			`{"items":[],"catalog":{"records":[]}}`,
			`{"items":[],"catalog":{"records":[],"next_id":4}}`,
			`{"items":[],"catalog":{"records":[],"next_id":7}}`,
			`{"items":[],"catalog":{"records":[],"next_id":7}}`},
		{"dicts absent from the base merge",
			`{"items":[]}`, `{"items":[],"x":{"a":1}}`, `{"items":[],"x":{"b":2}}`,
			`{"items":[],"x":{"a":1,"b":2}}`},
		{"delete of an unchanged item",
			`{"items":[{"id":"A","title":"a","status":"open"},{"id":"B","title":"b","status":"open"}]}`,
			`{"items":[{"id":"B","title":"b","status":"open"}]}`,
			`{"items":[{"id":"A","title":"a","status":"open"},{"id":"B","title":"c","status":"open"}]}`,
			`{"items":[{"id":"B","title":"c","status":"open"}]}`},
	} {
		res, got := mergeIndex(t, c.base, c.ours, c.theirs)
		if len(res.Conflicts) != 0 || res.Unreadable {
			t.Errorf("%s: result = %+v; want clean", c.name, res)
		}
		if compact(got) != c.want {
			t.Errorf("%s: merged %s; want %s", c.name, compact(got), c.want)
		}
	}
}

func TestMergeIndex_ConflictPaths(t *testing.T) {
	item := func(id, title string) string { return `{"id":"` + id + `","title":"` + title + `","status":"open"}` }
	index := func(items ...string) string { return `{"items":[` + strings.Join(items, ",") + `]}` }
	record := func(id, text string) string { return `{"id":"` + id + `","kind":"goal","title":"` + text + `"}` }
	catalog := func(records ...string) string {
		return `{"items":[],"catalog":{"records":[` + strings.Join(records, ",") + `]}}`
	}
	for _, c := range []struct {
		name, base, ours, theirs string
		want                     []string
	}{
		{"delete against edit", index(item("A", "a")), index(), index(item("A", "x")), []string{"items/A"}},
		{"one id added twice", index(), index(item("A", "a")), index(item("A", "b")), []string{"items/A"}},
		{"one record added twice", catalog(), catalog(record("C02", "a")), catalog(record("C02", "b")),
			[]string{"catalog/records/C02"}},
		{"both reorder differently",
			index(item("A", "a"), item("B", "b"), item("C", "c")),
			index(item("B", "b"), item("A", "o"), item("C", "c")),
			index(item("C", "c"), item("A", "t"), item("B", "b")),
			[]string{"items/A/title", "items/order"}},
		{"catalog next_id of another type",
			`{"items":[],"catalog":{"records":[],"next_id":"1"}}`,
			`{"items":[],"catalog":{"records":[],"next_id":2}}`,
			`{"items":[],"catalog":{"records":[],"next_id":3}}`,
			[]string{"catalog/next_id"}},
		{"other lists are one value",
			`{"items":[{"id":"A","title":"a","status":"open","depends_on":["x"]}]}`,
			`{"items":[{"id":"A","title":"a","status":"open","depends_on":["x","y"]}]}`,
			`{"items":[{"id":"A","title":"a","status":"open","depends_on":["x","z"]}]}`,
			[]string{"items/A/depends_on"}},
		{"int and float differ",
			`{"items":[],"x":0}`, `{"items":[],"x":1}`, `{"items":[],"x":1.0}`, []string{"x"}},
		{"claim set on both sides",
			`{"items":[{"id":"A","title":"a","status":"open","claim":null}]}`,
			`{"items":[{"id":"A","title":"a","status":"open","claim":{"owner":"k","at":"1"}}]}`,
			`{"items":[{"id":"A","title":"a","status":"open","claim":{"owner":"l","at":"1"}}]}`,
			[]string{"items/A/claim"}},
	} {
		res, got := mergeIndex(t, c.base, c.ours, c.theirs)
		if !slices.Equal(res.Conflicts, c.want) {
			t.Errorf("%s: conflicts = %q; want %q", c.name, res.Conflicts, c.want)
		}
		if !strings.Contains(got, "<<<<<<< ours\n") || !strings.Contains(got, ">>>>>>> theirs\n") {
			t.Errorf("%s: no markers in\n%s", c.name, got)
		}
	}
}

// Only the side that reordered decides the order of the records all three
// hold. Every other record stays behind the one of those it follows on its
// side, ours before theirs; a record on both sides takes the earlier place.
func TestMergeIndex_Order(t *testing.T) {
	index := func(ids string) string {
		var items []string
		for _, id := range strings.Fields(ids) {
			items = append(items, `{"id":"`+id+`","title":"t","status":"open"}`)
		}
		return `{"items":[` + strings.Join(items, ",") + `]}`
	}
	for _, c := range []struct{ base, ours, theirs, want string }{
		{"A B", "A O B", "A T B U", "A O T B U"},
		{"A B", "X A B", "Y B A Z", "X Y B A Z"},
		{"A B C", "A B C O", "C B A", "C O B A"},
		{"A", "A X Y", "Y X A", "Y X A"},
		{"A", "O A P", "P T A", "O P T A"},
		{"A", "A Q S", "A R Q T", "A Q S R T"},
	} {
		res, got := mergeIndex(t, index(c.base), index(c.ours), index(c.theirs))
		if len(res.Conflicts) != 0 || compact(got) != compact(index(c.want)) {
			t.Errorf("%v: conflicts %q, merged %s", c, res.Conflicts, compact(got))
		}
	}
}

// Note records merge by id as whole records, in their written-out form.
func TestMergeIndex_NoteRecords(t *testing.T) {
	note := func(id, text string) string {
		return `{"id":"` + id + `","kind":"progress","text":"` + text + `","created_at":""}`
	}
	full := func(id, text string) string {
		return `{"id":"` + id + `","kind":"progress","text":"` + text + `","created_at":"","attempt":null,"by":"","verified_by":"","verified_at":"","stale_after":"","retracted_by":"","retracted_at":"","retracted_reason":""}`
	}
	index := func(notes ...string) string {
		return `{"items":[{"id":"A","title":"a","status":"open","note_records":[` + strings.Join(notes, ",") + `]}]}`
	}
	res, got := mergeIndex(t, index(note("n1", "1")), index(note("n1", "1"), note("o", "o")), index(note("n1", "1"), note("t", "t")))
	if want := index(full("n1", "1"), full("o", "o"), full("t", "t")); len(res.Conflicts) != 0 || compact(got) != want {
		t.Errorf("both add: conflicts %q, merged %s; want %s", res.Conflicts, compact(got), want)
	}
	res, _ = mergeIndex(t, index(note("n1", "1"), note("n2", "2")), index(note("n1", "o"), note("n2", "o")), index(note("n1", "t"), note("n2", "t")))
	if want := []string{"items/A/note_records", "items/A/note_records"}; !slices.Equal(res.Conflicts, want) {
		t.Errorf("both edit: conflicts = %q; want %q", res.Conflicts, want)
	}
}

// A merge without conflicts is still refused when it would leave a counter at
// or below an id that one branch issued under a lower or higher counter.
func TestMergeIndex_CounterBehindID_Refuses(t *testing.T) {
	item := func(id string) string { return `{"id":"` + id + `","title":"a","status":"open"}` }
	index := func(next string, ids ...string) string {
		var items []string
		for _, id := range ids {
			items = append(items, item(id))
		}
		return `{` + next + `"items":[` + strings.Join(items, ",") + `]}`
	}
	next := func(n string) string { return `"next_id":` + n + `,` }
	catalog := func(next string, ids ...string) string {
		var records []string
		for _, id := range ids {
			records = append(records, `{"id":"`+id+`","kind":"goal","title":"a"}`)
		}
		return `{"items":[],"catalog":{"next_id":` + next + `,"records":[` + strings.Join(records, ",") + `]}}`
	}
	const items = "next_id 3 is at or below an id in use"
	for _, c := range []struct{ name, base, ours, theirs, want string }{
		{"id equal to the merged counter", index(next("1")), index(next("2"), "S3"), index(next("3")), items},
		{"id below the merged counter", index(next("1")), index(next("2"), "s2"), index(next("3")), ""},
		{"prefix without case", index(next("1")), index(next("2"), "s9"), index(next("3")), items},
		{"another form of id", index(next("1")), index(next("2"), "S9-1", "X9"), index(next("3")), ""},
		{"number already in the base", index(next("1"), "S9"), index(next("2"), "S09"), index(next("3"), "S9"), ""},
		{"the side with the merged counter holds it", index(next("1")), index(next("4"), "S09"), index(next("3"), "S09"), ""},
		{"no side with the merged counter holds it", index(next("10")), index(next("3"), "S20"), index(next("4"), "S20"),
			"next_id 10 is at or below an id in use"},
		{"counter dropped on one side", index(next("3")), index(next("3"), "S09"), index(""),
			"next_id 1 is at or below an id in use"},
		{"catalog", catalog("1"), catalog("2", "C9"), catalog("3"), "catalog next_id 3 is at or below an id in use"},
		{"a side already says the same of another id", index(next("1")), index(next("3"), "S05"), index(next("2"), "S07"), ""},
	} {
		res, got := mergeIndex(t, c.base, c.ours, c.theirs)
		var want []string
		if c.want != "" {
			want = []string{c.want}
		}
		if !slices.Equal(res.Problems, want) || len(res.Conflicts) != 0 || res.Unreadable {
			t.Errorf("%s: result = %+v; want problems %q", c.name, res, want)
		}
		whole := "<<<<<<< ours\n" + c.ours + "\n=======\n" + c.theirs + "\n>>>>>>> theirs\n"
		if refused := got == whole; refused != (c.want != "") {
			t.Errorf("%s: ours =\n%s", c.name, got)
		}
	}
}

// Conflicts are listed as found walking ours and then what only theirs has,
// whatever order the merged file puts them in.
func TestMergeIndex_Conflicts_ListedInOursOrder(t *testing.T) {
	for _, c := range []struct {
		name, base, ours, theirs string
		want                     []string
	}{
		{"records",
			`{"items":[{"id":"P","title":"p","status":"open"},{"id":"Q","title":"q","status":"open"}]}`,
			`{"items":[{"id":"Q","title":"q1","status":"open"}]}`,
			`{"items":[{"id":"P","title":"p2","status":"open"},{"id":"Q","title":"q2","status":"open"}]}`,
			[]string{"items/Q/title", "items/P"}},
		{"keys",
			`{"k1":1,"items":[],"k2":1,"k3":1}`,
			`{"items":[],"k3":2,"k2":2}`,
			`{"k1":3,"k2":3,"k3":3,"items":[]}`,
			[]string{"k3", "k2", "k1"}},
	} {
		res, _ := mergeIndex(t, c.base, c.ours, c.theirs)
		if !slices.Equal(res.Conflicts, c.want) {
			t.Errorf("%s: conflicts = %q; want %q", c.name, res.Conflicts, c.want)
		}
	}
}

// A merge without conflicts that breaks a reference or a unique name is
// reported, item problems first and one id allocation problem last. The
// expected lines are the Python driver's.
func TestMergeIndex_BrokenMerge_ListsProblems(t *testing.T) {
	base := `{"items":[{"id":"A","title":"a","status":"open"},{"id":"P","title":"p","status":"open"},{"id":"Q","title":"q","status":"open"},{"id":"R","title":"r","status":"open"}],
		"catalog":{"records":[{"id":"C01","kind":"goal","title":"g"},{"id":"C03","kind":"goal","title":"g"}]}}`
	ours := `{"items":[{"id":"A","title":"a","status":"open"},{"id":"P","title":"p","status":"open"},{"id":"Q","title":"q","status":"open","depends_on":["R"]},{"id":"R","title":"r","status":"open"},
		{"id":"X1","title":"x","status":"open","depends_on":["A"],"fields":{"parent":"A","discovered_from":"A","cites":["C01"],"key":"k"}},
		{"id":"X2","title":"x","status":"open","depends_on":["A"],"fields":{"parent":"A","discovered_from":"A","cites":["C01"],"key":"it's"}},
		{"id":"K","title":"k","status":"open","fields":{"parent":"P"}},
		{"id":"xa","title":"k","status":"open"}],
		"catalog":{"records":[{"id":"C01","kind":"goal","title":"g"},{"id":"C02","kind":"goal","title":"g","successor":"C03"},{"id":"C03","kind":"goal","title":"g"}]}}`
	theirs := `{"items":[{"id":"P","title":"p","status":"open","fields":{"parent":"Q"}},{"id":"Q","title":"q","status":"open"},{"id":"R","title":"r","status":"open","depends_on":["Q"]},
		{"id":"Y1","title":"y","status":"open","fields":{"key":"k"}},
		{"id":"Y2","title":"y","status":"open","fields":{"key":"it's"}},
		{"id":"XA","title":"k","status":"open"}],
		"catalog":{"records":[]}}`
	want := []string{
		"ids xa and XA differ only in case",
		"filing key 'k' is on X1 and Y1",
		`filing key "it's" is on X2 and Y2`,
		"X1 depends on unknown id A",
		"X2 depends on unknown id A",
		"X1 was discovered from unknown id A",
		"X1 was a sliver of unknown id A",
		"X1 cites unknown id C01",
		"X2 was discovered from unknown id A",
		"X2 was a sliver of unknown id A",
		"X2 cites unknown id C01",
		"K is a sliver of P, which has a parent",
		"dependency cycle Q -> R -> Q",
		"C02 successor unknown id C03",
	}
	res, got := mergeIndex(t, base, ours, theirs)
	if !slices.Equal(res.Problems, want) || len(res.Conflicts) != 0 || res.Unreadable {
		t.Errorf("result = %q %+v; want %q", res.Problems, res, want)
	}
	// An allocation problem has no line of its own to mark, so both versions
	// are kept whole.
	if whole := "<<<<<<< ours\n" + ours + "\n=======\n" + theirs + "\n>>>>>>> theirs\n"; got != whole {
		t.Errorf("ours =\n%s", got)
	}
}

// Of the id allocation problems only the first that no version already had is
// reported.
func TestMergeIndex_BrokenCatalog_ReportsFirstNewProblem(t *testing.T) {
	doc := func(items string, records ...string) string {
		return `{"items":[` + items + `],"catalog":{"records":[` + strings.Join(records, ",") + `]}}`
	}
	rec := func(id, successor string) string {
		return `{"id":"` + id + `","kind":"goal","title":"g","successor":"` + successor + `"}`
	}
	item := func(id string) string { return `{"id":"` + id + `","title":"a","status":"open"}` }
	nonGoal := `{"id":"C05","kind":"non_goal","title":"g"}`
	for _, c := range []struct{ name, base, ours, theirs, want string }{
		{"different kind", doc("", rec("C05", "")), doc("", rec("C04", "C05"), rec("C05", "")), doc("", nonGoal),
			"C04 successor C05 is a different kind"},
		{"record order", doc("", rec("C09", "")), doc("", rec("C01", ""), rec("C02", "C09"), rec("C09", "")), doc(item("C01")),
			"C01 collides with an item id"},
		{"collision without case", doc(""), doc(item("c01")), doc("", rec("C01", "")), "C01 collides with an item id"},
		{"records before loops", doc("", rec("C01", ""), rec("C02", "")),
			doc("", rec("C01", "C02"), rec("C02", ""), rec("C03", "")), doc(item("C03"), rec("C01", ""), rec("C02", "C01")),
			"C03 collides with an item id"},
		{"case before loops", doc("", rec("C01", ""), rec("C02", "")),
			doc("", rec("c05", ""), rec("C01", "C02"), rec("C02", "")), doc("", rec("C05", ""), rec("C01", ""), rec("C02", "C01")),
			"catalog ids c05 and C05 are not unique"},
		{"loops", doc("", rec("C01", ""), rec("C02", "")),
			doc("", rec("C01", "C02"), rec("C02", "")), doc("", rec("C01", ""), rec("C02", "C01")),
			"successor cycle C01 -> C02 -> C01"},
		{"case", doc(""), doc("", rec("ab", ""), rec("Ab", "")), doc("", rec("AB", "")),
			"catalog ids ab and Ab and AB are not unique"},
		{"a known problem does not hide a new one",
			doc("", rec("C01", "C99"), rec("C03", "")),
			doc("", rec("C01", "C99"), rec("C02", "C03"), rec("C03", "")), doc("", rec("C01", "C99")),
			"C02 successor unknown id C03"},
		{"prefix", `{"items":[],"catalog":{"records":[]}}`, `{"items":[],"id_prefix":"x","catalog":{"records":[]}}`,
			`{"items":[],"catalog":{"id_prefix":"X","records":[]}}`, "catalog id prefix 'X' matches the item prefix"},
		{"item counter before the prefix", `{"items":[],"next_id":1,"catalog":{"records":[]}}`,
			`{"items":[` + item("S09") + `],"next_id":2,"catalog":{"records":[]}}`,
			`{"items":[],"next_id":3,"catalog":{"id_prefix":"S","records":[]}}`, "next_id 3 is at or below an id in use"},
	} {
		res, got := mergeIndex(t, c.base, c.ours, c.theirs)
		if !slices.Equal(res.Problems, []string{c.want}) || len(res.Conflicts) != 0 || res.Unreadable {
			t.Errorf("%s: result = %+v; want %q", c.name, res, c.want)
		}
		if whole := "<<<<<<< ours\n" + c.ours + "\n=======\n" + c.theirs + "\n>>>>>>> theirs\n"; got != whole {
			t.Errorf("%s: ours =\n%s", c.name, got)
		}
	}
}

// A problem a version already had is not the merge's, whichever version it is.
func TestMergeIndex_KnownProblem_MergesClean(t *testing.T) {
	dangling := `{"items":[{"id":"F","title":"f","status":"open","depends_on":["Z"]}]}`
	for _, c := range []struct{ name, base, ours, theirs string }{
		{"theirs", `{"items":[]}`, `{"items":[],"preamble":"p"}`, dangling},
		{"ours", `{"items":[]}`, dangling, `{"items":[],"preamble":"p"}`},
		{"base", `{"items":[{"id":"S09","title":"s","status":"open"}],"next_id":3}`,
			`{"items":[{"id":"S09","title":"s","status":"open"}],"next_id":1}`,
			`{"items":[{"id":"S09","title":"s","status":"open"}],"next_id":2}`},
	} {
		res, got := mergeIndex(t, c.base, c.ours, c.theirs)
		if len(res.Problems) != 0 || len(res.Conflicts) != 0 || strings.Contains(got, "<<<<<<<") {
			t.Errorf("%s: result = %+v, ours =\n%s", c.name, res, got)
		}
	}
}

// Item problems are marked line by line: each side keeps its own version of
// the items involved, and a marker names the problems of the items its lines
// belong to.
func TestMergeIndex_BrokenItems_MarksTheirLines(t *testing.T) {
	base := `{"items":[{"id":"A","title":"a","status":"open"},{"id":"Z","title":"z","status":"open"}],"catalog":{"records":[{"id":"C01","kind":"goal","title":"g"}]}}`
	ours := `{"items":[{"id":"F","title":"f","status":"open","fields":{"key":"k","cites":["C01"]}},{"id":"A","title":"a","status":"open"},{"id":"Z","title":"z","status":"open"},{"id":"G","title":"g","status":"open","depends_on":["A"]}],"catalog":{"records":[{"id":"C01","kind":"goal","title":"g"}]}}`
	theirs := `{"items":[{"id":"Z","title":"z","status":"open"},{"id":"H","title":"h","status":"open","fields":{"key":"k"}}],"catalog":{"records":[]}}`
	want := `{
  "items": [
<<<<<<< ours (F cites unknown id C01)
    {
      "id": "F",
      "title": "f",
      "status": "open",
      "fields": {
        "key": "k",
        "cites": [
          "C01"
        ]
      }
    },
=======
>>>>>>> theirs (F cites unknown id C01)
    {
      "id": "Z",
      "title": "z",
      "status": "open"
    },
    {
<<<<<<< ours (G depends on unknown id A; filing key 'k' is on F and H)
      "id": "G",
      "title": "g",
=======
      "id": "H",
      "title": "h",
>>>>>>> theirs (G depends on unknown id A; filing key 'k' is on F and H)
      "status": "open",
<<<<<<< ours (G depends on unknown id A; filing key 'k' is on F and H)
      "depends_on": [
        "A"
      ]
=======
      "fields": {
        "key": "k"
      }
>>>>>>> theirs (G depends on unknown id A; filing key 'k' is on F and H)
    }
  ],
  "catalog": {
    "records": []
  }
}
`
	res, got := mergeIndex(t, base, ours, theirs)
	problems := []string{"filing key 'k' is on F and H", "G depends on unknown id A", "F cites unknown id C01"}
	if !slices.Equal(res.Problems, problems) {
		t.Errorf("problems = %q; want %q", res.Problems, problems)
	}
	if got != want {
		t.Errorf("ours =\n%s\nwant\n%s", got, want)
	}
}

// Step 1. Two edited note lists are ordered by created_at; equal times keep
// ours' notes first.
func TestMergeIndex_NoteRecords_OrderedByCreation(t *testing.T) {
	note := func(id, at string) string {
		return `{"id":"` + id + `","kind":"progress","text":"x","created_at":"` + at + `"}`
	}
	index := func(notes ...string) string {
		return `{"items":[{"id":"A","title":"a","status":"open","note_records":[` + strings.Join(notes, ",") + `]}]}`
	}
	_, got := mergeIndex(t, index(note("b", "2")), index(note("b", "2"), note("o", "3"), note("p", "1")),
		index(note("b", "2"), note("t", "1")))
	var order []string
	for _, line := range strings.Split(got, "\n") {
		if id, ok := strings.CutPrefix(strings.TrimSpace(line), `"id": "`); ok {
			order = append(order, strings.TrimSuffix(id, `",`))
		}
	}
	if want := []string{"A", "p", "t", "b", "o"}; !slices.Equal(order, want) {
		t.Errorf("ids in the merged file = %q; want %q", order, want)
	}
}

// Step 1. Inside a list or object Python compares values with ==, so 1, 1.0
// and true are the same there; at the value itself the types must match.
func TestMergeIndex_NestedNumbers_CompareByValue(t *testing.T) {
	for _, c := range []struct{ base, ours, theirs, want string }{
		{`[1]`, `[1.0]`, `[2]`, `[2]`},
		{`{"a":1}`, `{"a":true}`, `{"a":2}`, `{"a":2}`},
	} {
		doc := func(v string) string { return `{"items":[],"x":` + v + `}` }
		res, got := mergeIndex(t, doc(c.base), doc(c.ours), doc(c.theirs))
		if len(res.Conflicts) != 0 || compact(got) != doc(c.want) {
			t.Errorf("%s %s %s: conflicts %q, merged %s", c.base, c.ours, c.theirs, res.Conflicts, compact(got))
		}
	}
}

// Step 1. Catalog records merge by id even when one side dropped the list.
func TestMergeIndex_RecordsMissingOnOneSide_MergeById(t *testing.T) {
	record := func(id string) string { return `{"id":"` + id + `","kind":"goal","title":"g"}` }
	res, got := mergeIndex(t,
		`{"items":[],"catalog":{"records":[`+record("C01")+`]}}`,
		`{"items":[],"catalog":{}}`,
		`{"items":[],"catalog":{"records":[`+record("C01")+`,`+record("C02")+`]}}`)
	if want := `{"items":[],"catalog":{"records":[` + record("C02") + `]}}`; len(res.Conflicts) != 0 || compact(got) != want {
		t.Errorf("conflicts %q, merged %s; want %s", res.Conflicts, compact(got), want)
	}
}

// Step 1. A record's status and reason are two fields, so a clean merge can
// pair a status with the wrong reason.
func TestMergeIndex_StatusAgainstReason_Refuses(t *testing.T) {
	doc := func(status, reason string) string {
		return `{"items":[],"catalog":{"records":[{"id":"C01","kind":"goal","title":"g","status":"` + status + `","reason":"` + reason + `"}]}}`
	}
	for _, c := range []struct{ base, ours, theirs, want string }{
		{doc("active", "a"), doc("retired", "a"), doc("active", ""), "C01 is retired without a reason"},
		{doc("retired", " "), doc("active", " "), doc("retired", "why"), "C01 is active and has a retire reason"},
	} {
		res, _ := mergeIndex(t, c.base, c.ours, c.theirs)
		if !slices.Equal(res.Problems, []string{c.want}) || len(res.Conflicts) != 0 {
			t.Errorf("result = %+v; want %q", res, c.want)
		}
	}
}

// Step 1. When the two sides agree about every item of a problem there is
// nothing to mark: both files are kept whole and no further problem is told.
func TestMergeIndex_ProblemOnAgreeingItems_KeepsBothWhole(t *testing.T) {
	item := func(id string) string { return `{"id":"` + id + `","title":"a","status":"open","fields":{"key":"k"}}` }
	p := `{"id":"P","title":"p","status":"open"}`
	d := `{"id":"D","title":"d","status":"open"}`
	e := `{"id":"E","title":"e","status":"open","depends_on":["D"]}`
	index := func(items ...string) string { return `{"items":[` + strings.Join(items, ",") + `]}` }
	ours := index(item("A"), p, item("C"), item("B"))
	theirs := index(item("B"), p, d, item("A"), item("C"), e)
	res, got := mergeIndex(t, index(p, d), ours, theirs)
	if want := []string{"filing key 'k' is on A and B and C"}; !slices.Equal(res.Problems, want) {
		t.Errorf("problems = %q; want %q", res.Problems, want)
	}
	if whole := "<<<<<<< ours\n" + ours + "\n=======\n" + theirs + "\n>>>>>>> theirs\n"; got != whole {
		t.Errorf("ours =\n%s", got)
	}
}

// Step 1. Each side loads, but the merge keeps theirs' "notes" and drops
// note_records as ours did, and that does not load: both files are kept whole.
func TestMergeIndex_MergedIndexDoesNotLoad_KeepsBothWhole(t *testing.T) {
	base := `{"items":[{"id":"A","title":"a","status":"open","note_records":[]}]}`
	ours := `{"items":[{"id":"A","title":"a","status":"open"}]}`
	theirs := `{"items":[{"id":"A","title":"a","status":"open","note_records":[],"notes":5},{"id":"B","title":"b","status":"open"}]}`
	res, got := mergeIndex(t, base, ours, theirs)
	cause := ""
	if len(res.Problems) == 1 {
		cause, _ = strings.CutPrefix(res.Problems[0], "the merged index does not load: ")
	}
	if cause == "" || len(res.Conflicts) != 0 || res.Unreadable {
		t.Errorf("result = %+v; want the one problem that the merged index does not load", res)
	}
	if whole := "<<<<<<< ours\n" + ours + "\n=======\n" + theirs + "\n>>>>>>> theirs\n"; got != whole {
		t.Errorf("ours =\n%s", got)
	}
}

// Step 1. An item with a problem is marked even when only one side changed the
// item list.
func TestMergeIndex_CitesRemovedRecord_MarksTheCitingItem(t *testing.T) {
	record := `{"id":"C01","kind":"goal","title":"g"}`
	plain := `{"id":"F","title":"f","status":"open"}`
	citing := `{"id":"F","title":"f","status":"open","fields":{"cites":["C01"]}}`
	doc := func(item string, records string) string {
		return `{"items":[` + item + `],"catalog":{"records":[` + records + `]}}`
	}
	res, got := mergeIndex(t, doc(plain, record), doc(plain, ""), doc(citing, record))
	if want := []string{"F cites unknown id C01"}; !slices.Equal(res.Problems, want) {
		t.Errorf("problems = %q; want %q", res.Problems, want)
	}
	if !strings.Contains(got, "<<<<<<< ours (F cites unknown id C01)\n") || !strings.Contains(got, `"C01"`) {
		t.Errorf("ours =\n%s", got)
	}
}

// Step 1. Before the line merge, next_id takes the largest of the three, so it
// is not a conflict of its own. It does so only when each text has one.
func TestMergeIndex_TextMerge_SettlesCounter(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	text := func(next, z string) string {
		return "{\n" + next + "  \"p\": 0,\n  \"q\": 0,\n  \"z\": " + z + "\n}\n"
	}
	next := func(n string) string { return "  \"next_id\": " + n + ",\n" }
	conflict := "<<<<<<< ours\n  \"z\": 1\n=======\n  \"z\": 2\n>>>>>>> theirs\n}\n"
	_, got := mergeIndex(t, text(next("2"), "0"), text(next("3"), "1"), text(next("12"), "2"))
	if want := "{\n  \"next_id\": 12,\n  \"p\": 0,\n  \"q\": 0,\n" + conflict; got != want {
		t.Errorf("ours = %q; want %q", got, want)
	}
	_, got = mergeIndex(t, text("", "0"), text(next("3"), "1"), text(next("12"), "2"))
	if !strings.Contains(got, next("3")) || !strings.Contains(got, next("12")) {
		t.Errorf("without a counter in the base: ours = %q", got)
	}
}

// Step 1. The line merge runs in the working directory, so the repository's
// merge.conflictStyle applies.
func TestMergeIndex_TextMerge_UsesRepositoryConfig(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	repo := t.TempDir()
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(repo, "no-global-config"))
	for _, args := range [][]string{{"init", "-q"}, {"config", "merge.conflictStyle", "diff3"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	t.Chdir(repo)
	_, got := mergeIndex(t, "a\n", "b\n", "c\n")
	if !strings.Contains(got, "\na\n=======\n") || !strings.Contains(got, "|||||||") {
		t.Errorf("ours = %q; want the base between ||||||| and =======", got)
	}
}

// An input that is not an index is merged as text, and the result is never
// reported clean.
func TestMergeIndex_UnreadableInput_MergesAsTextNeverClean(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	for _, c := range []struct{ name, base, ours, theirs, want string }{
		{"text merge conflicts", "a\n", "b\n", "c\n", "<<<<<<< ours\nb\n=======\nc\n>>>>>>> theirs\n"},
		{"text merge is clean", "x\r\n", "x\r\n", "{\"items\":1}", "<<<<<<< ours\nx\n=======\n{\"items\":1}\n>>>>>>> theirs\n"},
		{"duplicate item ids", `{"items":[]}`, `{"items":[]}`,
			`{"items":[{"id":"A","title":"a","status":"open"},{"id":"A","title":"a","status":"open"}]}`,
			"<<<<<<< ours\n{\"items\":[]}\n=======\n{\"items\":[{\"id\":\"A\",\"title\":\"a\",\"status\":\"open\"},{\"id\":\"A\",\"title\":\"a\",\"status\":\"open\"}]}\n>>>>>>> theirs\n"},
		{"no items key", `{}`, `{}`, `{}`, "<<<<<<< ours\n{}\n=======\n{}\n>>>>>>> theirs\n"},
		{"newer schema", `{"items":[]}`, `{"items":[]}`, `{"version":99,"items":[]}`,
			"<<<<<<< ours\n{\"items\":[]}\n=======\n{\"version\":99,\"items\":[]}\n>>>>>>> theirs\n"},
	} {
		res, got := mergeIndex(t, c.base, c.ours, c.theirs)
		if !res.Unreadable || len(res.Conflicts) != 0 {
			t.Errorf("%s: result = %+v; want unreadable", c.name, res)
		}
		if got != c.want {
			t.Errorf("%s: ours = %q; want %q", c.name, got, c.want)
		}
	}
}

// ork:passes-on-base
// TestMergeIndex_SplitLayout_NeverMergesClean: a split index whose item rows
// cannot be read is never reported clean. Here no merge is in progress, so the
// rows are unreadable and two edits to the index are one conflict.
func TestMergeIndex_SplitLayout_NeverMergesClean(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	base := `{"version":12,"next_id":2,"items":["S01"]}`
	ours := `{"version":12,"next_id":3,"items":["S01","S02"]}`
	theirs := `{"version":12,"next_id":4,"items":["S01"]}`
	res, got := mergeIndex(t, base, ours, theirs)
	if (!res.Unreadable && len(res.Problems) == 0) || len(res.Conflicts) != 0 {
		t.Errorf("result = %+v; want unreadable or a problem", res)
	}
	if !strings.HasPrefix(got, "<<<<<<< ours\n") || !strings.Contains(got, "\n=======\n") {
		t.Errorf("ours = %q; want one conflict holding both sides", got)
	}
}

// Step 1. In a file of 200 lines or more difflib's default drops the lines
// every item repeats; the driver compares without that, so two reorderings
// mark only the ids that differ.
func TestMergeIndex_LargeFile_MarksOnlyDifferingLines(t *testing.T) {
	doc := func(swap int) string {
		var items []string
		for i := range 40 {
			at := i
			if i == swap {
				at = i + 1
			} else if i == swap+1 {
				at = i - 1
			}
			items = append(items, fmt.Sprintf(`{"id":"Z%02d","title":"t","status":"open"}`, at))
		}
		return `{"version":11,"next_id":1,"items":[` + strings.Join(items, ",") + `]}`
	}
	res, got := mergeIndex(t, doc(-2), doc(10), doc(20))
	if want := []string{"items/order"}; !slices.Equal(res.Conflicts, want) {
		t.Errorf("conflicts = %q; want %q", res.Conflicts, want)
	}
	var marked []string
	inside := false
	for _, line := range strings.Split(got, "\n") {
		switch {
		case line == "<<<<<<< ours":
			inside = true
		case line == ">>>>>>> theirs":
			inside = false
		case inside && line != "=======":
			marked = append(marked, strings.TrimSpace(line))
		}
	}
	want := []string{`"id": "Z11",`, `"id": "Z10",`, `"id": "Z10",`, `"id": "Z11",`,
		`"id": "Z20",`, `"id": "Z21",`, `"id": "Z21",`, `"id": "Z20",`}
	if !slices.Equal(marked, want) {
		t.Errorf("marked lines = %q; want %q", marked, want)
	}
}

// TestTheirsCommit_RefusesMoreThanOneBranch: git gives the driver one GITHEAD_
// variable per branch of the merge, and a run that names two could not say whose
// rows to read.
func TestTheirsCommit_RefusesMoreThanOneBranch(t *testing.T) {
	t.Setenv("GITHEAD_1111111111111111111111111111111111111111", "a")
	t.Setenv("GITHEAD_2222222222222222222222222222222222222222", "b")
	if _, err := theirsCommit(""); err == nil || !strings.Contains(err.Error(), "more than one branch") {
		t.Fatalf("theirsCommit with two branches = %v; want a refusal naming more than one branch", err)
	}
}

// gitRun runs git in repo with a fixed identity and returns its output. A
// failed command stops the test.
func gitRun(t *testing.T, repo string, args ...string) string {
	t.Helper()
	out, err := gitOut(repo, args...)
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return out
}

// gitOut runs git in repo with a fixed identity.
func gitOut(repo string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-c", "user.name=test", "-c", "user.email=test@example.com"}, args...)...)
	cmd.Dir = repo
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// splitBranches makes a repository whose project holds base in the split
// layout, then two branches off that commit: ours and theirs each apply their
// edits (an empty text deletes the file). ours is merged with theirs and left
// unfinished, with MERGE_HEAD written, which a driver run by git does not see
// (TestMergeIndexDriver_RealMerge in internal/cli runs the real driver). It changes the working directory to
// the repository and returns the base, ours and theirs texts of index.json.
func splitBranches(t *testing.T, base, ours, theirs map[string]string) (string, string, string) {
	t.Helper()
	repo := t.TempDir()
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(repo, "no-global-config"))
	t.Chdir(repo)
	apply := func(edits map[string]string) {
		t.Helper()
		for rel, text := range edits {
			path := filepath.Join(repo, rel)
			if text == "" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				continue
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		gitRun(t, repo, "add", "-A")
		gitRun(t, repo, "commit", "-q", "--allow-empty", "-m", "edit")
	}
	gitRun(t, repo, "init", "-q", "-b", "main")
	apply(base)
	baseRev := strings.TrimSpace(gitRun(t, repo, "rev-parse", "HEAD"))
	gitRun(t, repo, "checkout", "-q", "-b", "theirs")
	apply(theirs)
	gitRun(t, repo, "checkout", "-q", "main")
	apply(ours)
	// Git stops with the merge unfinished when index.json conflicts; the error
	// is not a failure here. The rows then come from MERGE_HEAD, which is the
	// fallback theirsCommit uses when git names no branch.
	_, _ = gitOut(repo, "merge", "--no-commit", "--no-ff", "-q", "theirs")
	show := func(rev string) string {
		return gitRun(t, repo, "show", rev+":.slicer/index.json")
	}
	return show(baseRev), show("HEAD"), show("theirs")
}

// TestMergeIndexSplitLayout: in the split layout the driver merges the index
// from the item rows of the three versions, so branches that edit different
// items merge clean, a row both sides edit merges by the rules for a row, and
// a dependency on an item the other side deleted is a problem.
func TestMergeIndexSplitLayout(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	index := func(next int, ids ...string) string {
		quoted := make([]string, len(ids))
		for i, id := range ids {
			quoted[i] = `"` + id + `"`
		}
		return fmt.Sprintf(`{"version":12,"next_id":%d,"items":[%s]}`+"\n", next, strings.Join(quoted, ","))
	}
	row := func(id, title string) string {
		return `{"id":"` + id + `","title":"` + title + `","status":"open"}` + "\n"
	}
	project := map[string]string{
		".slicer/config.json":    "{}\n",
		".slicer/index.json":     index(3, "S01", "S02"),
		".slicer/items/S01.json": row("S01", "a"),
		".slicer/items/S02.json": row("S02", "b"),
	}

	t.Run("different items merge without a conflict", func(t *testing.T) {
		ours := map[string]string{
			".slicer/index.json":     index(5, "S01", "S02", "S04"),
			".slicer/items/S04.json": row("S04", "d"),
			".slicer/items/S01.json": row("S01", "a2"),
		}
		theirs := map[string]string{
			".slicer/index.json":     index(4, "S01", "S02", "S03"),
			".slicer/items/S03.json": row("S03", "c"),
		}
		b, o, th := splitBranches(t, project, ours, theirs)
		b, o, th = three(t, b, o, th)
		res, err := Index(b, o, th)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Conflicts) != 0 || len(res.Problems) != 0 || res.Unreadable {
			t.Fatalf("result = %+v; want clean", res)
		}
		parsed := parseIndex(t, read(t, o))
		if !parsed.Split() || !slices.Equal(itemIDs(parsed), []string{"S01", "S02", "S04", "S03"}) || parsed.NextID != 5 {
			t.Errorf("merged index: split %v, items %v, next_id %d", parsed.Split(), itemIDs(parsed), parsed.NextID)
		}
	})

	t.Run("a dependency on an item the other side deleted is a problem", func(t *testing.T) {
		ours := map[string]string{
			".slicer/index.json":     index(5, "S01", "S02", "S04"),
			".slicer/items/S04.json": row("S04", "d"),
			".slicer/items/S01.json": `{"id":"S01","title":"a","status":"open","depends_on":["S02"]}` + "\n",
		}
		theirs := map[string]string{
			".slicer/index.json":     index(3, "S01"),
			".slicer/items/S02.json": "",
		}
		b, o, th := splitBranches(t, project, ours, theirs)
		b, o, th = three(t, b, o, th)
		res, err := Index(b, o, th)
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"S01 depends on unknown id S02"}; !slices.Equal(res.Problems, want) {
			t.Errorf("problems = %q; want %q", res.Problems, want)
		}
		if text := read(t, o); !strings.Contains(text, "<<<<<<< ours") {
			t.Errorf("ours has no conflict markers:\n%s", text)
		}
	})

	t.Run("both sides retitle an item and add one: the header is clean and the row keeps its markers", func(t *testing.T) {
		ours := map[string]string{
			".slicer/index.json":     index(5, "S01", "S02", "S04"),
			".slicer/items/S04.json": row("S04", "d"),
			".slicer/items/S01.json": row("S01", "a2"),
		}
		theirs := map[string]string{
			".slicer/index.json":     index(4, "S01", "S02", "S03"),
			".slicer/items/S03.json": row("S03", "c"),
			".slicer/items/S01.json": row("S01", "a3"),
		}
		b, o, th := splitBranches(t, project, ours, theirs)
		b, o, th = three(t, b, o, th)
		res, err := Index(b, o, th)
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"items/S01/title"}; !slices.Equal(res.Conflicts, want) {
			t.Errorf("conflicts = %q; want %q", res.Conflicts, want)
		}
		text := read(t, o)
		if strings.Contains(text, "<<<<<<<") {
			t.Fatalf("the header has conflict markers; only the row should:\n%s", text)
		}
		parsed := parseIndex(t, text)
		if !parsed.Split() || !slices.Equal(itemIDs(parsed), []string{"S01", "S02", "S04", "S03"}) || parsed.NextID != 5 {
			t.Errorf("merged index: split %v, items %v, next_id %d", parsed.Split(), itemIDs(parsed), parsed.NextID)
		}
	})

	t.Run("a row conflict that also leaves a dependency on a deleted item keeps the header whole", func(t *testing.T) {
		ours := map[string]string{
			".slicer/index.json":     index(5, "S01", "S02", "S04"),
			".slicer/items/S04.json": row("S04", "d"),
			".slicer/items/S01.json": `{"id":"S01","title":"a2","status":"open","depends_on":["S02"]}` + "\n",
		}
		theirs := map[string]string{
			".slicer/index.json":     index(3, "S01"),
			".slicer/items/S02.json": "",
			".slicer/items/S01.json": row("S01", "a3"),
		}
		b, o, th := splitBranches(t, project, ours, theirs)
		b, o, th = three(t, b, o, th)
		if _, err := Index(b, o, th); err != nil {
			t.Fatal(err)
		}
		if text := read(t, o); !strings.Contains(text, "<<<<<<< ours") {
			t.Errorf("the header is clean, but the merge leaves S01 on a deleted item:\n%s", text)
		}
	})

	t.Run("a cycle that only the two sides' edits make together keeps the header whole", func(t *testing.T) {
		ours := map[string]string{
			".slicer/index.json":     index(4, "S01", "S02", "S03"),
			".slicer/items/S03.json": row("S03", "c"),
			".slicer/items/S01.json": `{"id":"S01","title":"a","status":"open","depends_on":["S02"]}` + "\n",
		}
		theirs := map[string]string{
			".slicer/index.json":     index(5, "S01", "S02", "S04"),
			".slicer/items/S04.json": row("S04", "d"),
			".slicer/items/S02.json": `{"id":"S02","title":"b","status":"open","depends_on":["S01"]}` + "\n",
		}
		b, o, th := splitBranches(t, project, ours, theirs)
		b, o, th = three(t, b, o, th)
		res, err := Index(b, o, th)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Problems) == 0 {
			t.Errorf("problems = none; want the dependency cycle")
		}
		if text := read(t, o); !strings.Contains(text, "<<<<<<< ours") {
			t.Errorf("the header is clean, but the merge leaves a dependency cycle:\n%s", text)
		}
	})

	t.Run("an item both sides added differently is one conflict", func(t *testing.T) {
		b, o, th := three(t, "", row("S01", "b"), row("S01", "c"))
		conflicts, err := Item(b, o, th)
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"items/S01"}; !slices.Equal(conflicts, want) {
			t.Errorf("conflicts = %q; want %q", conflicts, want)
		}
	})

	t.Run("two edits to one item merge by the rules for a row", func(t *testing.T) {
		note := func(id, text, at string) string {
			return `{"id":"` + id + `","kind":"note","text":"` + text + `","created_at":"` + at + `"}`
		}
		base := `{"id":"S01","title":"a","status":"open","note_records":[` + note("n1", "one", "2026-01-01T00:00:00Z") + `]}`
		ours := `{"id":"S01","title":"b","status":"open","note_records":[` + note("n1", "one", "2026-01-01T00:00:00Z") + `,` + note("n2", "two", "2026-01-02T00:00:00Z") + `]}`
		theirs := `{"id":"S01","title":"a","status":"done","note_records":[` + note("n1", "one", "2026-01-01T00:00:00Z") + `,` + note("n3", "three", "2026-01-03T00:00:00Z") + `]}`
		b, o, th := three(t, base, ours, theirs)
		conflicts, err := Item(b, o, th)
		if err != nil {
			t.Fatal(err)
		}
		if len(conflicts) != 0 {
			t.Fatalf("conflicts = %q; want none", conflicts)
		}
		v, err := jsonio.Decode([]byte(read(t, o)))
		if err != nil {
			t.Fatal(err)
		}
		item, err := model.ItemFromDict(v)
		if err != nil {
			t.Fatal(err)
		}
		if item.Title != "b" || item.Status != "done" || len(item.NoteRecords) != 3 {
			t.Errorf("merged row = %s; want title b, status done, three notes", read(t, o))
		}
	})
}

// parseIndex decodes an index.json text.
func parseIndex(t *testing.T, text string) *model.Index {
	t.Helper()
	v, err := jsonio.Decode([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := model.IndexFromDict(v)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

// itemIDs lists the ids of a split index in order.
func itemIDs(ix *model.Index) []string {
	var out []string
	for _, it := range ix.Items {
		out = append(out, it.ID)
	}
	return out
}
