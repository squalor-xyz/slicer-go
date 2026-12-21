package ops

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// When the config lags the index (a hand edit, or a crash between the two
// writes), running the change again brings the config back in step; once both
// hold the prefix it is a no-op.
func TestSetIDPrefix_ConfigLagsIndex_RerunRepairs(t *testing.T) {
	root := project(t)
	st := load(t, root)
	configPath := filepath.Join(root, store.DirName, store.ConfigName)
	indexPrefix := st.Index.IDPrefix
	if indexPrefix != "S" || len(st.Index.Items) == 0 {
		t.Fatalf("fixture: prefix %q, %d items; want S and an item", indexPrefix, len(st.Index.Items))
	}
	// No "id" key at all: the config then reads the default prefix S.
	if err := os.WriteFile(configPath, []byte("{\"boundary\": \"B\"}\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	st.Index.IDPrefix = "s"
	if err := st.SaveIndex(); err != nil {
		t.Fatal(err)
	}
	st = load(t, root)
	logPath := filepath.Join(root, store.DirName, store.LogName)
	logged, _ := os.ReadFile(logPath)

	old, wrote, err := SetIDPrefix(st, "s")
	if err != nil || old != "s" || !wrote {
		t.Fatalf("SetIDPrefix = %q, %v, %v; want s, true, nil", old, wrote, err)
	}
	// The loaded state follows the file, so a render that follows sees it.
	if st.Config.IDPrefix != "s" {
		t.Errorf("st.Config.IDPrefix = %q; want s", st.Config.IDPrefix)
	}
	config, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if want := "{\n  \"boundary\": \"B\",\n  \"id\": {\n    \"prefix\": \"s\"\n  }\n}\n"; string(config) != want {
		t.Errorf("config.json = %q; want %q", config, want)
	}
	after, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimPrefix(string(after), string(logged))
	if want := `"item": "*", "action": "id_prefix", "from": "s", "to": "s"`; strings.Count(line, "\n") != 1 || !strings.Contains(line, want) {
		t.Errorf("new history = %q; want one line holding %s", line, want)
	}

	before := snapshot(t, filepath.Join(root, store.DirName))
	old, wrote, err = SetIDPrefix(load(t, root), "s")
	if err != nil || old != "s" || wrote {
		t.Errorf("rerun = %q, %v, %v; want s, false, nil", old, wrote, err)
	}
	if diff := changed(before, snapshot(t, filepath.Join(root, store.DirName))); len(diff) != 0 {
		t.Errorf("rerun changed %v", diff)
	}
}

// renumberSliceFile is a slice file's content for sl, as Python writes it.
func renumberSliceFile(t *testing.T, sl *model.Slice) string {
	t.Helper()
	b, err := jsonio.Encode(sl.ToDict())
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// renumberLog is history written before the renumber; renumber must leave it as
// it is and only append to it.
const renumberLog = `{"when": "w", "item": "S_3f9a2c", "action": "add", "from": "", "to": "", "note": ""}` + "\n"

// renumberProject holds two provisional items, S_3f9a2c (ready, its digest
// still matches) and S_0a0b0c (stale), and the official item S05, linked to
// them by DependsOn, Parent and DiscoveredFrom. Their slices, titles and notes
// mention the old ids, and so do the goals, non-goals, preamble, epilogue and a
// catalog record, which renumber must leave alone. An item's reason, a retracted
// note's reason and the readiness note mention the old id too; renumber rewrites
// those three.
func renumberProject(t *testing.T) string {
	t.Helper()
	p1 := &model.Slice{ID: "S_3f9a2c", Title: "One of S_3f9a2c", Lead: []string{"Lead S_3f9a2c."},
		Sections: []model.Section{{Heading: "Scope S_3f9a2c", Body: "Body S_3f9a2c and S_3f9a2cd."}},
		Notes:    []string{"note S_3f9a2c"}, Boundary: "Not S_3f9a2c", DependsNote: stringPtr("needs S_3f9a2c"),
		FindingsNote: "F S_3f9a2c", TreesNote: "T S_3f9a2c"}
	p2 := &model.Slice{ID: "S_0a0b0c", Title: "Two", Lead: []string{}, Notes: []string{"after S_0a0b0c"}}
	official := &model.Slice{ID: "S05", Title: "Official", Lead: []string{},
		Sections: []model.Section{{Heading: "Links", Body: "Uses S_0a0b0c and S_3f9a2c."}}}
	ready := &model.Readiness{By: "Jon Robbins", At: "2026-12-20", Note: "checked against S_3f9a2c, not S_3f9a2cd", Digest: model.SpecDigest(p1)}
	stale := &model.Readiness{By: "Jon Robbins", At: "2026-12-20", Digest: "sha256:stale"}
	// Findings and Trees are the item's copies of the slice's FindingsNote and
	// TreesNote (syncSlice pushes them), so they must follow the rewrite too.
	one := model.Item{ID: "S_3f9a2c", Title: "One (S_3f9a2c)", ShortTitle: jsonio.String("S_3f9a2c"), Status: "open",
		HasSlice: true, Readiness: ready, Importance: 2, Urgency: 2,
		Findings: jsonio.String("F S_3f9a2c"), Trees: []string{"T S_3f9a2c"},
		NoteRecords: []model.NoteRecord{{ID: "n1", Kind: "note", Text: "noted S_3f9a2c", CreatedAt: "2026-12-20T00:00:00Z",
			RetractedBy: "Jon Robbins", RetractedAt: "2026-12-20T00:00:00Z", RetractedReason: "retracted for S_3f9a2c, not S_3f9a2cd"}}}
	two := model.Item{ID: "S_0a0b0c", Title: "Two", ShortTitle: jsonio.String("Two"), Status: "open", HasSlice: true,
		Readiness: stale, DependsOn: []string{"S_3f9a2c"}, Parent: "S_3f9a2c", Reason: "superseded by S_3f9a2c, not S_3f9a2cd",
		Importance: 2, Urgency: 2}
	off := model.Item{ID: "S05", Title: "Official", ShortTitle: jsonio.String("Official"), Status: "open", HasSlice: true,
		DependsOn: []string{"S_0a0b0c"}, DiscoveredFrom: "S_0a0b0c", Importance: 2, Urgency: 2}
	root := itemsProject(t, []model.Item{one, two, off}, map[string]string{
		"S_3f9a2c": renumberSliceFile(t, p1), "S_0a0b0c": renumberSliceFile(t, p2), "S05": renumberSliceFile(t, official)})
	st := load(t, root)
	st.Index.Goals, st.Index.NonGoals = "Goal S_3f9a2c", "Not S_3f9a2c"
	st.Index.Preamble, st.Index.Epilogue = "Pre S_3f9a2c", "Epi S_3f9a2c"
	st.Index.Catalog.Records = []model.CatalogRecord{{ID: "C01", Kind: "decision", Title: "Cat S_3f9a2c", Body: "Body S_3f9a2c", Status: "active"}}
	if err := st.SaveIndex(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, store.DirName, store.LogName), []byte(renumberLog), 0o666); err != nil {
		t.Fatal(err)
	}
	return root
}

// stringPtr returns a pointer to s.
func stringPtr(s string) *string { return &s }

// TestRenumber_RewritesIdsAndFiles: each provisional item takes the next free
// official id in index order, the index and slice fields that name it name the
// new id, the slice files move, and text outside .slicer's items and slices
// keeps the old id.
func TestRenumber_RewritesIdsAndFiles(t *testing.T) {
	root := renumberProject(t)
	st := load(t, root)
	res, err := Renumber(st, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := []RenumberPair{{From: "S_3f9a2c", To: "S10"}, {From: "S_0a0b0c", To: "S11"}}; !reflect.DeepEqual(res.Renumbered, want) {
		t.Fatalf("Renumbered = %v; want %v", res.Renumbered, want)
	}
	if _, ok, _ := st.Slices.Get("S_3f9a2c"); ok {
		t.Error("the state still serves the slice under its old id")
	}
	st = load(t, root)
	if st.Index.NextID != 12 {
		t.Errorf("next_id = %d; want 12", st.Index.NextID)
	}
	one, two, off := st.Index.Get("S10"), st.Index.Get("S11"), st.Index.Get("S05")
	if one == nil || two == nil || off == nil || len(st.Index.Items) != 3 {
		t.Fatalf("items after renumber = %+v; want S10, S11 and S05", st.Index.Items)
	}
	if one.Title != "One (S10)" || one.ShortTitle != jsonio.String("S10") || one.NoteRecords[0].Text != "noted S10" {
		t.Errorf("S10 text = %q, %v, %q; want the new id", one.Title, one.ShortTitle, one.NoteRecords[0].Text)
	}
	if one.Findings != jsonio.String("F S10") || !reflect.DeepEqual(one.Trees, []string{"T S10"}) {
		t.Errorf("S10 findings %v, trees %v; want F S10 and T S10", one.Findings, one.Trees)
	}
	if !reflect.DeepEqual(two.DependsOn, []string{"S10"}) || two.Parent != "S10" {
		t.Errorf("S11 links = %v, parent %q; want S10 and S10", two.DependsOn, two.Parent)
	}
	if !reflect.DeepEqual(off.DependsOn, []string{"S11"}) || off.DiscoveredFrom != "S11" {
		t.Errorf("S05 links = %v, discovered from %q; want S11 and S11", off.DependsOn, off.DiscoveredFrom)
	}
	if two.Reason != "superseded by S10, not S_3f9a2cd" {
		t.Errorf("S11 reason = %q; want the official id", two.Reason)
	}
	if got := one.NoteRecords[0].RetractedReason; got != "retracted for S10, not S_3f9a2cd" {
		t.Errorf("S10 retraction reason = %q; want the official id", got)
	}
	if one.Readiness == nil || one.Readiness.Note != "checked against S10, not S_3f9a2cd" {
		t.Errorf("S10 readiness = %+v; want its note to name S10", one.Readiness)
	}
	if st.Index.Goals != "Goal S_3f9a2c" || st.Index.NonGoals != "Not S_3f9a2c" || st.Index.Preamble != "Pre S_3f9a2c" ||
		st.Index.Epilogue != "Epi S_3f9a2c" || st.Index.Catalog.Records[0].Title != "Cat S_3f9a2c" {
		t.Errorf("goals, non-goals, preamble, epilogue or catalog changed: %q", st.Index.Goals)
	}
	for _, old := range []string{"S_3f9a2c", "S_0a0b0c"} {
		if st.FindSliceFile(old) != "" {
			t.Errorf("slice file for %s still exists", old)
		}
	}
	one1, _, err := st.Slices.Get("S10")
	if err != nil || one1 == nil {
		t.Fatalf("slice S10: %v", err)
	}
	if one1.ID != "S10" || one1.Title != "One of S10" || !reflect.DeepEqual(one1.Lead, []string{"Lead S10."}) ||
		!reflect.DeepEqual(one1.Sections, []model.Section{{Heading: "Scope S10", Body: "Body S10 and S_3f9a2cd."}}) ||
		!reflect.DeepEqual(one1.Notes, []string{"note S10"}) || one1.Boundary != "Not S10" ||
		one1.DependsNote == nil || *one1.DependsNote != "needs S10" || one1.FindingsNote != "F S10" || one1.TreesNote != "T S10" {
		t.Errorf("slice S10 = %+v; want every field to name S10 and S_3f9a2cd left alone", one1)
	}
	official, _, err := st.Slices.Get("S05")
	if err != nil || official == nil {
		t.Fatalf("slice S05: %v", err)
	}
	if want := []model.Section{{Heading: "Links", Body: "Uses S11 and S10."}}; !reflect.DeepEqual(official.Sections, want) {
		t.Errorf("slice S05 sections = %+v; want %+v", official.Sections, want)
	}
}

// TestRenumber_ReadinessAndHistory: a ready item stays ready with its digest
// re-stamped to the rewritten spec, a stale item stays stale, and history keeps
// its old lines and gains one renumber line per item.
// ork:passes-on-base
func TestRenumber_ReadinessAndHistory(t *testing.T) {
	root := renumberProject(t)
	logPath := filepath.Join(root, store.DirName, store.LogName)
	before, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Renumber(load(t, root), false); err != nil {
		t.Fatal(err)
	}
	st := load(t, root)
	ready, _, err := st.Slices.Get("S10")
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Index.Get("S10").Readiness.Digest; got != model.SpecDigest(ready) {
		t.Errorf("S10 digest = %q; want the digest of the rewritten slice", got)
	}
	if got := model.ReadinessReason(st.Index.Get("S10"), ready); got != "checked" {
		t.Errorf("S10 readiness = %q; want checked", got)
	}
	stale, _, err := st.Slices.Get("S11")
	if err != nil {
		t.Fatal(err)
	}
	if got := model.ReadinessReason(st.Index.Get("S11"), stale); got != "spec_changed" {
		t.Errorf("S11 readiness = %q; want spec_changed", got)
	}
	after, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(after), string(before)) {
		t.Errorf("history changed an old line:\n%s\nwant it to start with\n%s", after, before)
	}
	entries, err := st.History()
	if err != nil || len(entries) != 3 {
		t.Fatalf("history = %d lines, %v; want the old line and two renumber lines", len(entries), err)
	}
	for n, want := range []model.LogEntry{{Item: "S10", Action: "renumber", From: "S_3f9a2c", To: "S10"}, {Item: "S11", Action: "renumber", From: "S_0a0b0c", To: "S11"}} {
		got := entries[n+1]
		if got.Item != want.Item || got.Action != want.Action || got.From != want.From || got.To != want.To {
			t.Errorf("history line %d = %+v; want %+v", n+2, got, want)
		}
	}
}

// TestRenumber_NothingProvisional: with no provisional id Renumber returns an
// empty result and writes nothing, not even a history line.
func TestRenumber_NothingProvisional(t *testing.T) {
	root := itemsProject(t, []model.Item{{ID: "S01", Title: "One", Status: "open", HasSlice: true}},
		map[string]string{"S01": sliceJSON(t, "S01", "One")})
	dir := filepath.Join(root, store.DirName)
	// An extra newline that the writer would drop, so any rewrite of index.json
	// shows in the snapshot.
	indexPath := filepath.Join(dir, store.IndexName)
	index, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(indexPath, append(index, '\n'), 0o666); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, dir)
	res, err := Renumber(load(t, root), false)
	if err != nil || res == nil || len(res.Renumbered) != 0 {
		t.Fatalf("Renumber = %+v, %v; want an empty result and no error", res, err)
	}
	if diff := changed(before, snapshot(t, dir)); len(diff) != 0 {
		t.Errorf("Renumber with nothing provisional changed %v", diff)
	}
}
