package refs_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/refs"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// app has open_thing on line 3 and close_thing on line 7, in 10 lines.
const app = "# app\n\ndef open_thing():\n  return 1\n\n\ndef close_thing():\n  return 2\n\n# end\n"

// twice names `twice` on lines 1 and 9, equally far from line 5.
const twice = "twice\n\n\n\n\npad\n\n\ntwice\nend\n"

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o666); err != nil {
		t.Fatal(err)
	}
}

// project writes a project whose one item S01 has sl as its slice, with
// src/app.py and src/twice.py beside it, and returns the root.
func project(t *testing.T, sl *model.Slice) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, store.DirName)
	write(t, filepath.Join(dir, store.ConfigName), "{}\n")
	it := model.Item{ID: "S01", Title: sl.Title, Status: "open", HasSlice: true, Importance: 2, Urgency: 2}
	ix := &model.Index{Version: model.SchemaVersion, IDPrefix: "S", IDWidth: 2, NextID: 2,
		Items: []model.Item{it}, Catalog: model.Catalog{NextID: 1, IDPrefix: "C", IDWidth: 2}}
	if _, err := store.WriteIndex(root, ix); err != nil {
		t.Fatal(err)
	}
	if err := jsonio.WriteJSON(filepath.Join(dir, store.SlicesDirName, "S01.json"), sl.ToDict()); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "src", "app.py"), app)
	write(t, filepath.Join(root, "src", "twice.py"), twice)
	return root
}

func load(t *testing.T, root string) *store.State {
	t.Helper()
	st, err := store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

type found struct {
	path   string
	start  int
	end    int // 0 for none
	approx bool
	anchor string
	line   int
}

func summary(refs []refs.Ref) []found {
	out := []found{}
	for _, r := range refs {
		f := found{path: r.Path, start: r.Start, approx: r.Approx, line: r.Line}
		if r.End != nil {
			f.end = *r.End
		}
		if r.Anchor != nil {
			f.anchor = *r.Anchor
		}
		out = append(out, f)
	}
	return out
}

// TestFind_FormsAnchorsAndNonReferences: Find reads path:N, path:~N and
// path:A-B; prose, URLs, host:port and line:column are not references; an
// anchor is the nearest identifier on the line that only spaces, parentheses,
// commas, colons or one word at or in separates from the reference (Python
// test_refs.py RefsParserTests).
func TestFind_FormsAnchorsAndNonReferences(t *testing.T) {
	got := summary(refs.Find("a src/x.py:12, b.cs:~7, c/d.go:3-9 and e.py:~4-6; src/slicer/ai.py:142 " +
		"docs/agents.md:271 DataBall.Open.cs:60"))
	want := []found{{"src/x.py", 12, 0, false, "", 1}, {"b.cs", 7, 0, true, "", 1}, {"c/d.go", 3, 9, false, "", 1},
		{"e.py", 4, 6, true, "", 1}, {"src/slicer/ai.py", 142, 0, false, "", 1}, {"docs/agents.md", 271, 0, false, "", 1},
		{"DataBall.Open.cs", 60, 0, false, "", 1}}
	if !slices.Equal(got, want) {
		t.Errorf("forms:\n got %+v\nwant %+v", got, want)
	}
	if got := refs.Find("line 2722 at filing; see http://host.example:8080 at 12:30; v1.2:3; /abs/x.py:4; x.py:; " +
		"api.example.com:443 db.internal.net:5432 config.yaml:12:30 a.py:3x a.py:3-4x"); len(got) != 1 || got[0].Path != "a.py" ||
		got[0].Start != 3 || got[0].End != nil {
		// a.py:3-4x backs off to a.py:3, as Python's regex backtracks.
		t.Errorf("non-references: %+v", summary(got))
	}
	for text, anchors := range map[string][]string{
		"`Outer` and `Inner` (`a.py:1`)\n`Other` then `--flag` `b.py:2` and `c.py:3`\nplain d.py:4\n`util.py` (`e.py:5`)\n`Before`\n`f.py:6`": {
			"Inner", "", "", "", "", ""},
		"`Box` (`a.py:1`), `Pen` (`b.py:2`), `c.py:3`":      {"Box", "Pen", ""},
		"a.py:1`Pen` and `b.py:2`":                          {"", ""},
		"`Pen`b.py:2":                                       {"Pen"},
		"`Box` at host:443 (`a.py:1`)":                      {""},
		"`store.discover_all` (`store.py:78`) and `Open()`": {"store.discover_all"},
		"`Hé_1` (`a.py:1`)":                                 {"Hé_1"},
		"`Box` a.py:1\n`Box` `a.py:1`\n`Box`() a.py:1\n`Box` (a.py:1)\n`Box`, a.py:1\n`Box`, `a.py:1`\n`Box`: a.py:1\n`Box`: `a.py:1`\n`Box` at a.py:1\n`Box` at `a.py:1`\n`Box` in a.py:1\n`Box` in `a.py:1`\n`Box` (at a.py:1)\n`Box` (at `a.py:1`)": {"Box", "Box", "Box", "Box", "Box", "Box", "Box", "Box", "Box", "Box", "Box", "Box", "Box", "Box"},
		"`Box` on a.py:1\n`Box` is a.py:1\n`Box` at the top of a.py:1\n`Box` both in and at a.py:1\n`Box` in at a.py:1\n`Box`. a.py:1\n`Box`. `a.py:1`\n`Box` - a.py:1\n`Box` - `a.py:1`":                                                              {"", "", "", "", "", "", "", "", ""},
	} {
		var got []string
		for _, f := range summary(refs.Find(text)) {
			got = append(got, f.anchor)
		}
		if !slices.Equal(got, anchors) {
			t.Errorf("anchors of %q = %q; want %q", text, got, anchors)
		}
	}
	r := refs.Find("`store.discover_all` (`store.py:78`)")[0]
	if r.Symbol() != "discover_all" {
		t.Errorf("symbol %q; want discover_all", r.Symbol())
	}
}

// TestFind_FencesAndExamples: fenced blocks and lines marked
// <!-- example --> are skipped, yet still count toward lines and offsets.
func TestFind_FencesAndExamples(t *testing.T) {
	lines := func(text string) []string {
		var out []string
		for _, f := range summary(refs.Find(text)) {
			out = append(out, f.path+":"+strings.Repeat("|", f.line))
		}
		return out
	}
	text := "a.py:1\n```python\nb.py:2\n~~~\nf.py:6\n```\nc.py:3\n   ~~~\nd.py:4\n   ~~~\ne.py:5\n````\ng.py:7\n```\nh.py:8\n````\ni.py:9\n"
	if got, want := lines(text), []string{"a.py:|", "c.py:|||||||", "e.py:|||||||||||", "i.py:" + strings.Repeat("|", 17)}; !slices.Equal(got, want) {
		t.Errorf("fences: %q; want %q", got, want)
	}
	for text, want := range map[string][]string{
		"see a.py:1 and b.py:2 <!-- example -->\nc.py:3\n":                   {"c.py:||"},
		"```\na.py:2\n```python\nb.py:4\n```\nc.py:6\n":                      {"c.py:||||||"},
		"```x``` is inline\na.py:2\n~~~ tilde ` info\nb.py:4\n~~~\nc.py:6\n": {"a.py:||", "c.py:||||||"},
		"    ```\na.py:2\n    ```\nb.py:4\n":                                 {"a.py:||", "b.py:||||"},
		"a.py:1\n```\nb.py:3\n\nc.py:5\n":                                    {"a.py:|"},
	} {
		if got := lines(text); !slices.Equal(got, want) {
			t.Errorf("%q: %q; want %q", text, got, want)
		}
	}
	text = "```\nq.py:9\n```\nalpha `Thing` (`src/a.py:3-5`)\n"
	r := refs.Find(text)[0]
	if r.Line != 4 || text[r.Begin:r.Stop] != "3-5" || r.Anchor == nil || *r.Anchor != "Thing" {
		t.Errorf("after a fence: line %d, numbers %q", r.Line, text[r.Begin:r.Stop])
	}
	text = "é `X` (`src/a.py:~3`)\n"
	if r := refs.Find(text)[0]; text[r.Begin:r.Stop] != "~3" || refs.Rewrite(text, []*refs.Located{{Ref: r,
		Finding: refs.Finding{Found: &[]int{12}[0]}}}) != "é `X` (`src/a.py:~12`)\n" {
		t.Errorf("tilde offsets: %q", text[r.Begin:r.Stop])
	}
}

// TestCheck_Statuses: each status a check reaches, with the paths a
// reference resolves against (Python test_refs.py RefsStatusTests).
func TestCheck_Statuses(t *testing.T) {
	root := project(t, &model.Slice{ID: "S01", Title: "A"})
	write(t, filepath.Join(root, "src", "deep", "Open.cs"), "a\nb\nOpenAsync()\nc\n")
	for _, dir := range []string{"src/a", "src/b", ".hidden", "node_modules"} {
		write(t, filepath.Join(root, dir, "util.py"), "x\n")
	}
	write(t, filepath.Join(filepath.Dir(root), filepath.Base(root)+"-escape.py"), "x\n")
	outside := filepath.Join(filepath.Dir(root), filepath.Base(root)+"-linked")
	write(t, filepath.Join(outside, "app.py"), app)
	if err := os.Symlink(outside, filepath.Join(root, "src", "linked")); err != nil {
		t.Fatal(err)
	}
	// A link beside the root that leads back into it: ../NAME-alias/app.py
	// leaves the root by its text, so it is outside even though it resolves
	// inside.
	if err := os.Symlink(filepath.Join(root, "src"), filepath.Join(filepath.Dir(root), filepath.Base(root)+"-alias")); err != nil {
		t.Fatal(err)
	}
	c := refs.NewChecker(root)
	for text, want := range map[string]refs.Finding{
		"`open_thing` (`src/app.py:3`)":                                  {Status: refs.OK, File: "src/app.py"},
		"`open_thing` (`./src/app.py:3`)":                                {Status: refs.OK, File: "src/app.py"},
		"`open_thing` (`src/../src/app.py:3`)":                           {Status: refs.OK, File: "src/app.py"},
		"`x` (`../" + filepath.Base(root) + "-escape.py:1`)":             {Status: refs.OutsideRoot},
		"`open_thing` (`src/linked/app.py:3`)":                           {Status: refs.OutsideRoot},
		"`open_thing` (`../" + filepath.Base(root) + "-alias/app.py:3`)": {Status: refs.OutsideRoot},
		"`close_thing` (`src/app.py:3`)":                                 {Status: refs.Moved, File: "src/app.py", Found: &[]int{7}[0]},
		"`open_thing` (`src/gone.py:3`)":                                 {Status: refs.MissingFile},
		"`open_thing` (`src/app.py:99`)":                                 {Status: refs.OutOfRange, File: "src/app.py"},
		"`close_thing` (`src/app.py:5-99`)":                              {Status: refs.OutOfRange, File: "src/app.py"},
		"`close_thing` (`src/app.py:2-6`)":                               {Status: refs.OutOfRange, File: "src/app.py"},
		"See src/app.py:4 for the body.":                                 {Status: refs.Unanchored, File: "src/app.py"},
		"`twice` (`src/twice.py:5`)":                                     {Status: refs.AmbiguousSymbol, File: "src/twice.py", Lines: []int{1, 9}},
		"`vanished` (`src/app.py:3`)":                                    {Status: refs.SymbolGone, File: "src/app.py"},
		"`OpenAsync` (`Open.cs:3`)":                                      {Status: refs.OK, File: "src/deep/Open.cs"},
		"`x` (`util.py:1`)":                                              {Status: refs.AmbiguousPath, Paths: []string{"src/a/util.py", "src/b/util.py"}},
		"`helper` (`src/app.py:3-7`)":                                    {Status: refs.SymbolGone, File: "src/app.py"},
		"`return` (`src/app.py:1-10`)":                                   {Status: refs.OK, File: "src/app.py"},
	} {
		r := refs.Find(text)[0]
		got := c.Check(&r)
		if got.Status != want.Status || got.File != want.File || (got.Found == nil) != (want.Found == nil) ||
			(got.Found != nil && *got.Found != *want.Found) || !slices.Equal(got.Paths, want.Paths) || !slices.Equal(got.Lines, want.Lines) {
			t.Errorf("%s: %+v; want %+v", text, got, want)
		}
	}
}

// TestFixRefs_NotesAndRepeatedHeadings: a note's moved reference is
// reported and never rewritten, nor is one in a section that repeats an
// earlier heading; the first section is.
func TestFixRefs_NotesAndRepeatedHeadings(t *testing.T) {
	stale := "`close_thing` (`src/app.py:3`)."
	root := project(t, &model.Slice{ID: "S01", Title: "A",
		Sections: []model.Section{{Heading: "Why", Body: stale}, {Heading: "Why", Body: stale}}})
	st := load(t, root)
	it := st.Index.Get("S01")
	it.NoteRecords = []model.NoteRecord{{ID: "n1", Text: stale}}
	sl, _, _ := st.Slices.Get("S01")
	located := refs.Scan(it, sl, refs.NewChecker(root))
	if n, err := ops.FixRefs(st, located); err != nil || n != 1 {
		t.Fatalf("FixRefs = %d, %v; want 1", n, err)
	}
	var fixed []bool
	for _, loc := range located {
		fixed = append(fixed, loc.Fixed)
	}
	if !slices.Equal(fixed, []bool{true, false, false}) {
		t.Errorf("fixed %v; want [true false false]", fixed)
	}
	got, _, _ := load(t, root).Slices.Get("S01")
	if got.Sections[0].Body != "`close_thing` (`src/app.py:7`)." || got.Sections[1].Body != stale {
		t.Errorf("sections %+v", got.Sections)
	}
	if located[2].Place.Where != "note 1" || located[2].Finding.Status != refs.Moved {
		t.Errorf("note place %+v", located[2])
	}
}

// TestRefs_Fix_RewritesMovedLine: a moved path:N reference is rewritten in
// the lead, the boundary and the sections, with one edit history entry per
// part, and an ambiguous reference stays as it was (Python
// test_refs.py:291).
func TestRefs_Fix_RewritesMovedLine(t *testing.T) {
	stale := "`close_thing` (`src/app.py:3`)"
	fixed := "`close_thing` (`src/app.py:7`)"
	keep := "`open_thing` (`src/app.py:3`), `twice` (`src/twice.py:5`)\na bare src/app.py:4"
	root := project(t, &model.Slice{
		ID: "S01", Title: "A", Lead: []string{"Lead " + stale + "."},
		Boundary: "**Not in this slice:** " + stale + ".",
		Sections: []model.Section{{Heading: "Why", Body: "Why " + stale + ".\n" + keep}, {Heading: "Files", Body: "- " + stale}},
	})
	st := load(t, root)
	sl, _, err := st.Slices.Get("S01")
	if err != nil {
		t.Fatal(err)
	}
	located := refs.Scan(st.Index.Get("S01"), sl, refs.NewChecker(root))
	n, err := ops.FixRefs(st, located)
	if err != nil {
		t.Fatal(err)
	}
	if n != 4 {
		t.Errorf("fixed %d; want 4", n)
	}
	var ambiguous int
	for _, loc := range located {
		if loc.Finding.Status == refs.AmbiguousSymbol {
			ambiguous++
			if loc.Fixed {
				t.Errorf("ambiguous %s marked fixed", loc.Ref.Written(nil))
			}
		}
	}
	if ambiguous != 1 {
		t.Errorf("%d ambiguous references; want 1", ambiguous)
	}

	got, ok, err := load(t, root).Slices.Get("S01")
	if err != nil || !ok {
		t.Fatalf("reload: ok %v, err %v", ok, err)
	}
	if want := []string{"Lead " + fixed + "."}; !slices.Equal(got.Lead, want) {
		t.Errorf("lead %q; want %q", got.Lead, want)
	}
	if want := "**Not in this slice:** " + fixed + "."; got.Boundary != want {
		t.Errorf("boundary %q; want %q", got.Boundary, want)
	}
	if want := "Why " + fixed + ".\n" + keep; got.Section("Why").Body != want {
		t.Errorf("Why %q; want %q", got.Section("Why").Body, want)
	}
	if want := "- " + fixed; got.Section("Files").Body != want {
		t.Errorf("Files %q; want %q", got.Section("Files").Body, want)
	}

	entries, err := load(t, root).History()
	if err != nil {
		t.Fatal(err)
	}
	var edits []string
	for _, e := range entries {
		if e.Action == "edit" && e.Item == "S01" {
			edits = append(edits, e.Note)
		}
	}
	slices.Sort(edits)
	if want := []string{"Files", "Why", "boundary", "lead"}; !slices.Equal(edits, want) {
		t.Errorf("edit history notes %q; want %q", edits, want)
	}
	if strings.Contains(got.Section("Why").Body, "src/twice.py:9") || strings.Contains(got.Section("Why").Body, "src/twice.py:1`") {
		t.Errorf("ambiguous reference was rewritten: %q", got.Section("Why").Body)
	}
}
