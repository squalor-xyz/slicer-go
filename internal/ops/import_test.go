package ops

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/outline"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// parseOutline parses text as an outline, failing the test on a parse error.
func parseOutline(t *testing.T, text string) *outline.Parsed {
	t.Helper()
	parsed, err := outline.Parse(text, "roadmap.md")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return parsed
}

// applyOutline loads root and applies text to it.
func applyOutline(t *testing.T, root, text string, o OutlineOptions) (*OutlineReport, error) {
	t.Helper()
	return ApplyOutline(load(t, root), parseOutline(t, text).Items, o)
}

// TestOutline_AllProblemsReported_NothingWritten: an outline with several
// problems reports every one of them, in Python's order, and writes nothing:
// index.json, the slice files and the rest of .slicer/ stay byte-identical,
// and no history line is appended.
func TestOutline_AllProblemsReported_NothingWritten(t *testing.T) {
	existing := item("S01", "Existing")
	existing.HasSlice = true
	root := itemsProject(t, []model.Item{existing}, map[string]string{"S01": sliceJSON(t, "S01", "Existing")})
	before := snapshot(t, filepath.Join(root, store.DirName))
	text := "## Existing\n" +
		"\n" +
		"## New one\n" +
		"status: bogus\n" +
		"depends: Nowhere\n" +
		"\n" +
		"### Why\n" +
		"Because.\n" +
		"\n" +
		"## New one\n" +
		"parent: Missing\n"
	report, err := applyOutline(t, root, text, OutlineOptions{})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	want := []string{
		"'New one' appears twice in the outline",
		"'Existing' already exists as S01; pass --force to add it anyway",
		"'New one': unknown status 'bogus'; known: ['done', 'later', 'open', 'parked', 'retired', 'review', 'reviewing', 'started']",
		"'New one': depends on 'Nowhere', which is neither a title in the outline or roadmap nor an existing item ID",
		"'New one': parent 'Missing' is neither a title in this outline or the roadmap nor an existing item ID",
	}
	if !reflect.DeepEqual(report.Problems, want) {
		t.Errorf("problems:\n%q\nwant:\n%q", report.Problems, want)
	}
	if len(report.IDs) != 0 || len(report.Entries) != 0 {
		t.Errorf("a refused outline mapped ids %v, entries %v", report.IDs, report.Entries)
	}
	if diff := changed(before, snapshot(t, filepath.Join(root, store.DirName))); len(diff) != 0 {
		t.Errorf("a refused outline changed %v", diff)
	}
}

// TestImport_RetryByKey_NoDuplicate: a second import of an entry carrying
// `key: K` maps it to the item the first import filed, marks it existing,
// adds no item and writes nothing, history included.
func TestImport_RetryByKey_NoDuplicate(t *testing.T) {
	root := itemsProject(t, nil, nil)
	first, err := applyOutline(t, root, "## Filed once\nkey: K\n\n### Why\nBecause.\n", OutlineOptions{})
	if err != nil || len(first.Problems) != 0 {
		t.Fatalf("first apply: %v, problems %q", err, first.Problems)
	}
	wantFirst := []OutlineEntry{{Title: "Filed once", ID: "S10", Existing: false}}
	if !reflect.DeepEqual(first.Entries, wantFirst) || first.Created != 1 || first.Reused != 0 {
		t.Fatalf("first entries %+v, created %d, reused %d", first.Entries, first.Created, first.Reused)
	}
	dir := filepath.Join(root, store.DirName)
	before := snapshot(t, dir)

	second, err := applyOutline(t, root, "## Retitled\nkey: K\nsize: L\n\n### Why\nOther.\n", OutlineOptions{})
	if err != nil || len(second.Problems) != 0 {
		t.Fatalf("retry: %v, problems %q", err, second.Problems)
	}
	wantSecond := []OutlineEntry{{Title: "Retitled", ID: "S10", Existing: true}}
	if !reflect.DeepEqual(second.Entries, wantSecond) {
		t.Errorf("retry entries %+v; want %+v", second.Entries, wantSecond)
	}
	if second.Created != 0 || second.Reused != 1 || !reflect.DeepEqual(second.IDs, []string{"S10"}) {
		t.Errorf("retry created %d, reused %d, ids %v; want 0, 1, [S10]", second.Created, second.Reused, second.IDs)
	}
	if diff := changed(before, snapshot(t, dir)); len(diff) != 0 {
		t.Errorf("the retry changed %v", diff)
	}
	if n := len(load(t, root).Index.Items); n != 1 {
		t.Errorf("index holds %d items after the retry; want 1", n)
	}
}

// TestImport_RetryByKey_NewEntryDependsOnReusedTitle: in a mixed batch a new
// entry may depend on a reused entry by the title the outline requests, and
// only the new entry is filed and recorded.
func TestImport_RetryByKey_NewEntryDependsOnReusedTitle(t *testing.T) {
	root := itemsProject(t, nil, nil)
	if _, err := applyOutline(t, root, "## Filed once\nkey: K\n", OutlineOptions{}); err != nil {
		t.Fatal(err)
	}
	report, err := applyOutline(t, root, "## Retitled\nkey: K\n\n## Next\ndepends: Retitled\n", OutlineOptions{})
	if err != nil || len(report.Problems) != 0 {
		t.Fatalf("apply: %v, problems %q", err, report.Problems)
	}
	ix := load(t, root).Index
	if len(ix.Items) != 2 || ix.Items[1].ID != "S11" || !reflect.DeepEqual(ix.Items[1].DependsOn, []string{"S10"}) {
		t.Fatalf("items %+v; want S11 depending on S10", ix.Items)
	}
	if report.DependsEdges != 1 || report.Created != 1 || report.Reused != 1 {
		t.Errorf("edges %d, created %d, reused %d; want 1, 1, 1", report.DependsEdges, report.Created, report.Reused)
	}
	if lines := strings.Count(history(t, root), "\n"); lines != 2 {
		t.Errorf("history has %d lines; want 2 (one add per new item)", lines)
	}
}

// history reads root's log.jsonl, "" when there is none.
func history(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, store.DirName, store.LogName))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

// TestApplyOutline_HistoryFailure_ItemsSaved: the history append follows the
// index commit, as Python's OutlineCommittedError: when it fails, the items
// and slices are saved and the error is code io, saying so.
func TestApplyOutline_HistoryFailure_ItemsSaved(t *testing.T) {
	root := itemsProject(t, nil, nil)
	// A directory where log.jsonl belongs makes the append fail.
	if err := os.Mkdir(filepath.Join(root, store.DirName, store.LogName), 0o777); err != nil {
		t.Fatal(err)
	}
	_, err := applyOutline(t, root, "## Saved anyway\n\n### Why\nBecause.\n", OutlineOptions{})
	wantCode(t, err, "io")
	if !strings.HasPrefix(err.Error(), "items saved, but history could not be written: ") {
		t.Errorf("message %q", err.Error())
	}
	st := load(t, root)
	if len(st.Index.Items) != 1 || st.Index.Items[0].ID != "S10" {
		t.Fatalf("index items %+v; want S10 saved", st.Index.Items)
	}
	if _, err := os.Stat(filepath.Join(root, store.DirName, store.SlicesDirName, "S10.json")); err != nil {
		t.Errorf("slice not saved: %v", err)
	}
}

// TestApplyOutline_IndexWriteFails_RemovesCreatedSlices: when the index save
// fails after the slice files were written, the apply removes the slice files
// it created, puts the loaded index back unchanged and records no history.
func TestApplyOutline_IndexWriteFails_RemovesCreatedSlices(t *testing.T) {
	root := itemsProject(t, nil, nil)
	st := load(t, root)
	original := st.Index
	// A non-empty directory where index.json belongs makes the atomic rename
	// of the new index fail.
	indexPath := filepath.Join(root, store.DirName, store.IndexName)
	if err := os.Remove(indexPath); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(indexPath, "keep"), 0o777); err != nil {
		t.Fatal(err)
	}
	_, err := ApplyOutline(st, parseOutline(t, "## A\n\n### Why\nx\n").Items, OutlineOptions{})
	if err == nil {
		t.Fatal("apply succeeded with an unwritable index")
	}
	if _, statErr := os.Stat(filepath.Join(root, store.DirName, store.SlicesDirName, "S10.json")); !os.IsNotExist(statErr) {
		t.Errorf("the created slice file was left behind: %v", statErr)
	}
	if st.Index != original || st.Index.NextID != 10 || len(st.Index.Items) != 0 {
		t.Errorf("index after the failed apply: same %v, next_id %d, %d items; want the original, 10, 0",
			st.Index == original, st.Index.NextID, len(st.Index.Items))
	}
	if h := history(t, root); h != "" {
		t.Errorf("history written: %q", h)
	}
}

// TestApplyOutline_PromoteAllAndReplacePreamble: the TUI wizard's options, as
// Python's promote_all and replace_preamble. An entry with no lead or section
// still gets a slice, and a preamble that replaces the stored one is no
// problem, while the duplicate title check stays on.
func TestApplyOutline_PromoteAllAndReplacePreamble(t *testing.T) {
	root := itemsProject(t, []model.Item{item("S01", "Existing")}, nil)
	st := load(t, root)
	st.Index.Preamble = "Stored prose"
	if err := st.SaveIndex(); err != nil {
		t.Fatal(err)
	}
	preamble := "# Plan\n\nStored prose"
	o := OutlineOptions{Preamble: &preamble, PromoteAll: true, ReplacePreamble: true}

	report, err := applyOutline(t, root, "## Existing\n", o)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"'Existing' already exists as S01; pass --force to add it anyway"}
	if !reflect.DeepEqual(report.Problems, want) {
		t.Errorf("problems = %q, want %q", report.Problems, want)
	}

	report, err = applyOutline(t, root, "## Bare\n", o)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Problems) != 0 || report.Promoted != 1 {
		t.Errorf("problems %q, promoted %d; want none, 1", report.Problems, report.Promoted)
	}
	st = load(t, root)
	if st.Index.Preamble != preamble {
		t.Errorf("preamble = %q", st.Index.Preamble)
	}
	if it := st.Index.Get("S10"); it == nil || !it.HasSlice {
		t.Fatalf("S10 = %+v; want a saved item with a slice", it)
	}
	if _, ok, err := st.Slices.Get("S10"); err != nil || !ok {
		t.Errorf("slice S10: found %v, %v", ok, err)
	}
}

// TestApplyOutline_BuildsItemsAndSlices: every key lands on the item; the
// slice has the configured sections in config order with off-schema ones
// after, its boundary lifted from the lead; a done entry's slice is filed in
// the done folder; titles, ids and comma titles resolve as dependencies and
// a parent title resolves to its id.
func TestApplyOutline_BuildsItemsAndSlices(t *testing.T) {
	base := item("S01", "Base, with comma")
	base.ShortTitle = jsonio.String("Base")
	root := itemsProject(t, []model.Item{base}, nil)
	text := "Roadmap context.\n\n" +
		"## Big slice\n" +
		"key: big\n" +
		"short_title: Big\n" +
		"size: L\n" +
		"tree: core, cli\n" +
		"trees: docs\n" +
		"findings: G1\n" +
		"release_target: v1\n" +
		"wave: 2\n" +
		"group: Phase 1\n" +
		"discovered_from: S01\n" +
		"depends: Base, with comma\n" +
		"depends: S01, Small\n" +
		"importance: 3\n" +
		"urgency: 1\n" +
		"effort: 2\n" +
		"\n" +
		"Lead prose.\n" +
		"\n" +
		"**Not in this slice:** later work.\n" +
		"\n" +
		"### Custom\n" +
		"Extra.\n" +
		"\n" +
		"### Why\n" +
		"Because.\n" +
		"\n" +
		"## Small\n" +
		"parent: Big slice\n" +
		"status: done\n" +
		"\n" +
		"### Why\n" +
		"Small.\n"
	preamble := "Roadmap context."
	report, err := applyOutline(t, root, text, OutlineOptions{Preamble: &preamble})
	if err != nil || len(report.Problems) != 0 {
		t.Fatalf("apply: %v, problems %q", err, report.Problems)
	}
	st := load(t, root)
	if st.Index.Preamble != "Roadmap context." {
		t.Errorf("preamble %q", st.Index.Preamble)
	}
	if len(st.Index.Items) != 3 {
		t.Fatalf("index holds %d items; want 3", len(st.Index.Items))
	}
	big, small := st.Index.Items[1], st.Index.Items[2]
	wave, effort := 2, 2
	wantBig := model.Item{ID: "S10", Key: "big", Title: "Big slice", ShortTitle: jsonio.String("Big"), Status: "open",
		HasSlice: true, Size: jsonio.String("L"), Trees: []string{"core", "cli", "docs"}, Findings: jsonio.String("G1"),
		DiscoveredFrom: "S01", PassKey: "v1", Wave: &wave, Group: "Phase 1", DependsOn: []string{"S01", "S01", "S11"},
		Importance: 3, Urgency: 1, Effort: &effort, Flags: []string{}, Cites: []string{}, NoteRecords: big.NoteRecords}
	if !reflect.DeepEqual(big, wantBig) {
		t.Errorf("big item\n%+v\nwant\n%+v", big, wantBig)
	}
	if small.Parent != "S10" || small.Status != "done" || len(small.DependsOn) != 0 {
		t.Errorf("small item %+v; want parent S10, done, no deps", small)
	}
	sl, ok, err := st.Slices.Get("S10")
	if err != nil || !ok {
		t.Fatalf("S10 slice: %v, %v", ok, err)
	}
	var headings []string
	for _, s := range sl.Sections {
		headings = append(headings, s.Heading)
	}
	wantHeadings := append(append([]string{}, st.Config.Sections...), "Custom")
	if !reflect.DeepEqual(headings, wantHeadings) {
		t.Errorf("headings %v; want %v", headings, wantHeadings)
	}
	if sl.Boundary != "**Not in this slice:** later work." || !reflect.DeepEqual(sl.Lead, []string{"Lead prose."}) {
		t.Errorf("boundary %q, lead %q", sl.Boundary, sl.Lead)
	}
	if sl.TreesNote != "core, cli, docs" || !sl.TreesPlural || sl.FindingsNote != "G1" || sl.Size != "L" {
		t.Errorf("slice metadata %+v", sl)
	}
	if _, err := os.Stat(filepath.Join(st.DoneDir(), "S11.json")); err != nil {
		t.Errorf("done slice not in the done folder: %v", err)
	}
	if report.DependsEdges != 3 || report.Promoted != 2 {
		t.Errorf("edges %d, promoted %d; want 3, 2", report.DependsEdges, report.Promoted)
	}
}

// TestReportOutline_WritesNothing: the dry-run census maps ids and counts
// but leaves .slicer/ untouched.
func TestReportOutline_WritesNothing(t *testing.T) {
	root := itemsProject(t, nil, nil)
	before := snapshot(t, filepath.Join(root, store.DirName))
	st := load(t, root)
	report, err := ReportOutline(st, parseOutline(t, "## One\n\n## Two\nstatus: parked\n").Items, OutlineOptions{})
	if err != nil || len(report.Problems) != 0 {
		t.Fatalf("report: %v, %q", err, report.Problems)
	}
	if !reflect.DeepEqual(report.IDs, []string{"S10", "S11"}) {
		t.Errorf("ids %v", report.IDs)
	}
	wantStatus := []OutlineCount{{Key: "open", N: 1}, {Key: "parked", N: 1}}
	if !reflect.DeepEqual(report.ByStatus, wantStatus) {
		t.Errorf("by_status %+v", report.ByStatus)
	}
	if len(report.Warnings) != 1 || report.Warnings[0] != "1 item(s) unscored (importance 2, urgency 2, no effort), "+
		"so they rank on nothing; add importance:, urgency: and effort: keys: 'One'" {
		t.Errorf("warnings %q", report.Warnings)
	}
	if st.Index.NextID != 10 || len(st.Index.Items) != 0 {
		t.Errorf("the census changed the loaded index: next_id %d, %d items", st.Index.NextID, len(st.Index.Items))
	}
	if diff := changed(before, snapshot(t, filepath.Join(root, store.DirName))); len(diff) != 0 {
		t.Errorf("the census wrote %v", diff)
	}
}

// TestApplyOutline_LinkedWorktree_ProvisionalIDs: in a linked worktree the
// census maps each new entry to S_?????? and the reused one to its real id,
// and writes nothing. Applying draws distinct provisional ids, and the report's
// ids are the saved items' ids. Each saved depends and parent names the drawn
// id of its target, and next_id stays put.
func TestApplyOutline_LinkedWorktree_ProvisionalIDs(t *testing.T) {
	existing := item("S01", "Existing")
	existing.Key = "K"
	_, linked := linkedWorktrees(t, existing)
	text := "## Anchor\n\n## Child\ndepends: Anchor\nparent: Anchor\n\n## Reused\nkey: K\n"
	dir := filepath.Join(linked, store.DirName)
	before := snapshot(t, dir)

	census, err := ReportOutline(load(t, linked), parseOutline(t, text).Items, OutlineOptions{})
	if err != nil || len(census.Problems) != 0 {
		t.Fatalf("report: %v, problems %q", err, census.Problems)
	}
	wantEntries := []OutlineEntry{{Title: "Anchor", ID: "S_??????"}, {Title: "Child", ID: "S_??????"},
		{Title: "Reused", ID: "S01", Existing: true}}
	if !reflect.DeepEqual(census.Entries, wantEntries) || !reflect.DeepEqual(census.IDs, []string{"S_??????", "S_??????", "S01"}) {
		t.Fatalf("entries %+v, ids %q; want %+v", census.Entries, census.IDs, wantEntries)
	}
	if diff := changed(before, snapshot(t, dir)); len(diff) != 0 {
		t.Errorf("the census wrote %v", diff)
	}

	report, err := applyOutline(t, linked, text, OutlineOptions{})
	if err != nil || len(report.Problems) != 0 {
		t.Fatalf("apply: %v, problems %q", err, report.Problems)
	}
	st := load(t, linked)
	if st.Index.NextID != 10 || len(st.Index.Items) != 3 {
		t.Fatalf("next_id %d, %d items; want 10, 3", st.Index.NextID, len(st.Index.Items))
	}
	anchor, child := st.Index.Items[1], st.Index.Items[2]
	provisional := regexp.MustCompile(`\AS_[0-9a-f]{6}\z`)
	if !provisional.MatchString(anchor.ID) || !provisional.MatchString(child.ID) || anchor.ID == child.ID {
		t.Fatalf("new ids %q, %q; want two distinct provisional ids", anchor.ID, child.ID)
	}
	if !reflect.DeepEqual(report.IDs, []string{anchor.ID, child.ID, "S01"}) {
		t.Errorf("report ids %q; want the saved ids %q, %q, S01", report.IDs, anchor.ID, child.ID)
	}
	if !reflect.DeepEqual(child.DependsOn, []string{anchor.ID}) || child.Parent != anchor.ID {
		t.Errorf("child depends %q, parent %q; want %q for both", child.DependsOn, child.Parent, anchor.ID)
	}
}

// TestReportOutline_PreambleAndKeyProblems: a different stored preamble is
// refused without force, and a key twice in one outline is refused even with
// force.
func TestReportOutline_PreambleAndKeyProblems(t *testing.T) {
	root := itemsProject(t, nil, nil)
	st := load(t, root)
	st.Index.Preamble = "Stored."
	preamble := "Other."
	specs := parseOutline(t, "## A\nkey: K\n\n## B\nkey: K\n").Items
	report, err := ReportOutline(st, specs, OutlineOptions{Preamble: &preamble})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"key 'K' appears twice in the outline",
		"preamble differs from the one already stored; pass --force to replace it"}
	if !reflect.DeepEqual(report.Problems, want) {
		t.Errorf("problems %q; want %q", report.Problems, want)
	}
	report, err = ReportOutline(st, specs, OutlineOptions{Preamble: &preamble, Force: true})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(report.Problems, want[:1]) {
		t.Errorf("forced problems %q; want %q", report.Problems, want[:1])
	}
}
