package queries

import (
	"reflect"
	"slices"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/config"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
)

// Find matches the casefolded needle in each field in scope order and keeps
// a whitespace-collapsed window of 25 code points around the first hit.
func TestFind_FirstFieldAndSnippet(t *testing.T) {
	one := item("S01", 2, 2)
	one.Title = "Ärger with the parser"
	one.Findings = jsonio.String("parser")
	two := item("S02", 2, 2)
	two.Title = "Other"
	st := project(t, "{}\n", nil, []model.Item{one, two}, model.Slice{ID: "S02", Title: "Other",
		Boundary: "**B**", Lead: []string{"lead"}, Sections: []model.Section{
			{Heading: "Why", Body: "a\n\nlong   body text that mentions the PARSER somewhere in the middle of it all"}}})
	hits, err := Find(st, FindFields, "parser")
	if err != nil {
		t.Fatal(err)
	}
	var got [][3]string
	for _, h := range hits {
		got = append(got, [3]string{h.Item.ID, h.Field, h.Snippet})
	}
	want := [][3]string{
		{"S01", "title", "Ärger with the parser"},
		{"S02", "body", "…y text that mentions the PARSER somewhere in the middle…"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hits = %q; want %q", got, want)
	}
	hits, err = Find(st, []string{"findings"}, "ärger")
	if err != nil || len(hits) != 0 {
		t.Fatalf("findings-only hits = %v, %v; want none", hits, err)
	}
	if hits, _ := Find(st, []string{"title"}, "ÄRGER"); len(hits) != 1 || hits[0].Snippet != "Ärger with the parser" {
		t.Fatalf("casefolded title hit = %v", hits)
	}
	// Notes are searched last, with or without a slice file, and casefolded.
	two.NoteRecords = []model.NoteRecord{{ID: "n1", Text: "A Note about the PARSER"}}
	three := item("S03", 2, 2)
	three.Title = "Parser title"
	three.NoteRecords = []model.NoteRecord{{ID: "n2", Text: "parser note"}}
	four := item("S04", 2, 2)
	four.Title = "No slice"
	four.NoteRecords = []model.NoteRecord{{ID: "n3", Text: "Only the Pärser here, nothing else"}}
	st = project(t, "{}\n", nil, []model.Item{one, two, three, four}, model.Slice{ID: "S02", Title: "Other",
		Boundary: "**B**", Sections: []model.Section{{Heading: "Why", Body: "nothing"}}})
	hits, err = Find(st, FindFields, "PARSER")
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	for _, h := range hits {
		got = append(got, [3]string{h.Item.ID, h.Field, h.Snippet})
	}
	want = [][3]string{
		{"S01", "title", "Ärger with the parser"},
		{"S02", "notes", "A Note about the PARSER"},
		{"S03", "title", "Parser title"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hits with notes = %q; want %q", got, want)
	}
	hits, err = Find(st, []string{"notes"}, "parser")
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	for _, h := range hits {
		got = append(got, [3]string{h.Item.ID, h.Field, h.Snippet})
	}
	want = [][3]string{
		{"S02", "notes", "A Note about the PARSER"},
		{"S03", "notes", "parser note"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("notes-only hits = %q; want %q", got, want)
	}
	// An item without a slice file is searched too.
	hits, err = Find(st, []string{"notes"}, "PÄRSER")
	if err != nil || len(hits) != 1 || hits[0].Item.ID != "S04" || hits[0].Field != "notes" {
		t.Fatalf("slice-less note hits = %v, %v", hits, err)
	}
	// The ellipsis marks any cut, even of one code point at either end.
	for _, c := range []struct {
		text             string
		idx, length, pad int
		want             string
	}{
		{"äbcdef", 2, 1, 1, "…bcd…"},
		{"äbcdef", 1, 1, 1, "äbc…"},
		{"äbcdef", 4, 1, 1, "…def"},
		{"äb c\n\td", 0, 7, 0, "äb c d"},
	} {
		if got := Snippet(c.text, c.idx, c.length, c.pad); got != c.want {
			t.Errorf("Snippet(%q, %d, %d, %d) = %q; want %q", c.text, c.idx, c.length, c.pad, got, c.want)
		}
	}
}

// Slivers are the items whose parent names the id, in index order.
func TestSliversOf_IndexOrder(t *testing.T) {
	a, b, c := item("S01", 2, 2), item("S02", 2, 2), item("S03", 2, 2)
	b.Parent, c.Parent = "S01", "S01"
	ix := &model.Index{Items: []model.Item{c, a, b}}
	if got := ids(SliversOf(ix, "S01")); !slices.Equal(got, []string{"S03", "S02"}) {
		t.Fatalf("slivers = %q", got)
	}
}

// LiveSpecGaps reports gaps only for an open or started item.
func TestLiveSpecGaps_OpenOrStartedOnly(t *testing.T) {
	open, done := item("S01", 2, 2), item("S02", 2, 2)
	open.HasSlice, done.HasSlice, done.Status = true, true, "done"
	empty := func(id string) model.Slice {
		return model.Slice{ID: id, Sections: []model.Section{{Heading: "Failing tests", Body: "no names"}}}
	}
	st := project(t, "{}\n", nil, []model.Item{open, done}, empty("S01"), empty("S02"))
	e, p, err := LiveSpecGaps(st, &st.Index.Items[0])
	if err != nil || !slices.Equal(e, []string{"Implement", "Check"}) || !slices.Equal(p, []string{"Failing tests"}) {
		t.Fatalf("open gaps = %q, %q, %v", e, p, err)
	}
	e, p, err = LiveSpecGaps(st, &st.Index.Items[1])
	if err != nil || len(e) != 0 || len(p) != 0 {
		t.Fatalf("done gaps = %q, %q, %v; want none", e, p, err)
	}
}

// ItemFilePaths reads the files_section; PathOverlap pairs the items in
// argument order and leaves out overlap_ignore paths.
func TestPaths_FilesAndOverlap(t *testing.T) {
	a, b, c := item("S01", 2, 2), item("S02", 2, 2), item("S03", 2, 2)
	a.HasSlice, b.HasSlice = true, true
	files := func(id, body string) model.Slice {
		return model.Slice{ID: id, Sections: []model.Section{{Heading: "Files", Body: body}}}
	}
	st := project(t, `{"files_section": "Files", "overlap_ignore": ["internal/c.go"]}`+"\n", nil, []model.Item{a, b, c},
		files("S01", "- `internal/a.go`\n- `internal/c.go`\n- `internal/b.go`"), files("S02", "- `internal/b.go`, `internal/c.go`"))
	got, err := ItemFilePaths(st, "S01")
	if err != nil || !slices.Equal(got, []string{"internal/a.go", "internal/c.go", "internal/b.go"}) {
		t.Fatalf("ItemFilePaths(S01) = %q, %v", got, err)
	}
	if got, _ := ItemFilePaths(st, "S03"); len(got) != 0 {
		t.Fatalf("ItemFilePaths(S03) = %q; want none", got)
	}
	pairs, err := PathOverlap(st, []string{"S02", "S01", "S03"})
	if err != nil {
		t.Fatal(err)
	}
	want := []Overlap{{"S02", "S01", []string{"internal/b.go"}}, {"S02", "S03", []string{}}, {"S01", "S03", []string{}}}
	if !reflect.DeepEqual(pairs, want) {
		t.Fatalf("overlap = %v; want %v", pairs, want)
	}
	if _, err := PathOverlap(st, []string{"S01", "S09"}); err == nil {
		t.Fatal("PathOverlap with an unknown id succeeded")
	}
	st.Config.FilesSection = ""
	if _, err := PathOverlap(st, []string{"S01", "S02"}); err == nil {
		t.Fatal("PathOverlap without files_section succeeded")
	}
}

// A sibling's row counts when claimed or in work; its review or done counts
// only when this checkout's copy has another status and is not done.
//
// ork:passes-on-base
func TestSiblingCounts(t *testing.T) {
	cfg := config.New()
	row := func(status, owner string) *model.Item {
		return &model.Item{ID: "S01", Status: status, ClaimOwner: owner}
	}
	for _, tc := range []struct {
		name    string
		sibling *model.Item
		local   *model.Item
		want    bool
	}{
		{"claimed", row("open", "kim"), row("open", ""), true},
		{"in work", row("started", ""), nil, true},
		{"done here too", row("done", ""), row("done", ""), false},
		{"done there", row("done", ""), row("open", ""), true},
		{"review there", row("review", ""), row("open", ""), true},
		{"review here too", row("review", ""), row("review", ""), false},
		{"done here, review there", row("review", ""), row("done", ""), false},
		{"open there", row("open", ""), row("started", ""), false},
		{"unknown here", row("done", ""), nil, false},
	} {
		if got := siblingCounts(cfg, tc.sibling, tc.local, cfg.DoneStatus); got != tc.want {
			t.Errorf("%s: counts = %v; want %v", tc.name, got, tc.want)
		}
	}
}

// A Failing tests body whose first word is None (any case, trailing . ; : or ,
// trimmed) says no test is added, so it is not a placeholder (S105).
func TestPlaceholderSectionsNone(t *testing.T) {
	for _, tc := range []struct {
		body string
		want []string
	}{
		{"None; this slice only deletes tests.", []string{}},
		{"none", []string{}},
		{"None.", []string{}},
		{"  NONE: docs only", []string{}},
		{"Nonexistent tests", []string{"Failing tests"}},
		{"no names", []string{"Failing tests"}},
		{"There are None", []string{"Failing tests"}},
		{"- `TestX`", []string{}},
	} {
		sl := &model.Slice{Sections: []model.Section{{Heading: "Failing tests", Body: tc.body}}}
		if got := PlaceholderSections(sl); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("PlaceholderSections(%q) = %q; want %q", tc.body, got, tc.want)
		}
	}
}

// The claim cell names the owner, `*` for unclaimed work in progress, the
// first sibling worktree (+N more), else `-`; a sibling's review shows on
// an open row as the review status.
func TestClaimCellAndDisplayedStatus(t *testing.T) {
	cfg := config.New()
	sib := []Sibling{{Worktree: "wt1", Status: "review"}, {Worktree: "wt2", Status: "started"}}
	for _, tc := range []struct {
		it       model.Item
		siblings []Sibling
		claim    string
		status   string
	}{
		{model.Item{Status: "open", ClaimOwner: "kim"}, nil, "kim", "open"},
		{model.Item{Status: "done", ClaimOwner: "kim"}, nil, "-", "done"},
		{model.Item{Status: "started"}, sib, "*", "started"},
		{model.Item{Status: "open"}, sib, "wt:wt1+1", "review"},
		{model.Item{Status: "open"}, sib[1:], "wt:wt2", "open"},
		{model.Item{Status: "parked"}, sib, "wt:wt1+1", "parked"},
	} {
		if got := ClaimCell(cfg, &tc.it, tc.siblings); got != tc.claim {
			t.Errorf("ClaimCell(%s, %v) = %q; want %q", tc.it.Status, tc.siblings, got, tc.claim)
		}
		if got := DisplayedStatus(cfg, &tc.it, tc.siblings); got != tc.status {
			t.Errorf("DisplayedStatus(%s, %v) = %q; want %q", tc.it.Status, tc.siblings, got, tc.status)
		}
	}
}
