package ops

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// itemsProject writes a project with the default config, an index holding
// items (prefix S, width 2, next_id 10) and, for each id in slices, that
// slice file's content under slices/, and returns the root.
func itemsProject(t *testing.T, items []model.Item, slices map[string]string) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, store.DirName)
	if err := os.MkdirAll(filepath.Join(dir, store.SlicesDirName), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, store.ConfigName), []byte("{}\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	ix := &model.Index{Version: model.SchemaVersion, IDPrefix: "S", IDWidth: 2, NextID: 10,
		Items: items, Catalog: model.Catalog{NextID: 1, IDPrefix: "C", IDWidth: 2}}
	if err := jsonio.WriteJSON(filepath.Join(dir, store.IndexName), ix.ToDict()); err != nil {
		t.Fatal(err)
	}
	for id, content := range slices {
		if err := os.WriteFile(filepath.Join(dir, store.SlicesDirName, id+".json"), []byte(content), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func item(id, title string) model.Item {
	return model.Item{ID: id, Title: title, Status: "open", Importance: 2, Urgency: 2}
}

// sliceJSON is a slice file's content for id, as Python writes it.
func sliceJSON(t *testing.T, id, title string) string {
	t.Helper()
	b, err := jsonio.Encode((&model.Slice{ID: id, Title: title}).ToDict())
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestSet_NestedParent_Refused: a parent that is itself a sliver would make
// two levels, so `set --parent` refuses it with code parent_nested and saves
// nothing.
func TestSet_NestedParent_Refused(t *testing.T) {
	sliver := item("S02", "Sliver")
	sliver.Parent = "S01"
	root := itemsProject(t, []model.Item{item("S01", "Parent"), sliver, item("S03", "Third")}, nil)
	indexPath := filepath.Join(root, store.DirName, store.IndexName)
	before, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	st := load(t, root)
	_, err = SetFieldsMany(st, []string{"S03"}, []Field{{"parent", "S02"}}, nil, nil)
	wantCode(t, err, "parent_nested")
	want := "S02 is itself a sliver of S01, so it cannot be a parent; give S03 S01 as its parent instead, " +
		"or clear S02's parent with `set S02 --parent ''`"
	if err.Error() != want {
		t.Errorf("message = %q; want %q", err.Error(), want)
	}
	after, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Errorf("index.json changed:\n%s", after)
	}
}

// TestSet_Refusals: set's validation codes and messages, each leaving
// index.json as it was.
func TestSet_Refusals(t *testing.T) {
	sliver := item("S02", "Sliver")
	sliver.Parent = "S01"
	dependent := item("S03", "Third")
	dependent.DependsOn = []string{"S01"}
	root := itemsProject(t, []model.Item{item("S01", "Parent"), sliver, dependent}, nil)
	indexPath := filepath.Join(root, store.DirName, store.IndexName)
	before, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		ids           []string
		fields        []Field
		code, message string
	}{
		{[]string{"S03"}, []Field{{"parent", "S03"}}, "parent_self",
			"S03 cannot be its own parent; give it the slice it is a sliver of, or clear it with `set S03 --parent ''`"},
		{[]string{"S01"}, []Field{{"parent", "S03"}}, "parent_nested",
			"S01 has slivers (S02), so it cannot be a sliver itself; clear their parents with `set S02 --parent ''` first, " +
				"or leave it without a parent"},
		{[]string{"S01"}, []Field{{"discovered_from", "S01"}}, "discovered_from_self",
			"S01 cannot be its own discovery source; name the item it was found while working on, or clear it with " +
				"`set S01 --discovered-from ''`"},
		{[]string{"S01"}, []Field{{"depends_on", []string{"S03", "S1,S2", "S01"}}}, "no_such_item",
			"S01: depending on S03 closes a cycle: S01 -> S03 -> S01; S01: depends on unknown id 'S1,S2'; " +
				"--depends-on takes one id and is repeatable (--depends-on S1 --depends-on S2); " +
				"S01: cannot depend on itself. Nothing was changed."},
		{[]string{"S01"}, []Field{{"status", "nope"}}, "state",
			"unknown status 'nope'; known: ['done', 'later', 'open', 'parked', 'retired', 'review', 'reviewing', 'started']"},
		{[]string{"S01"}, []Field{{"wave", "x"}}, "usage", "wave must be an integer >= 1, not 'x'; '' clears it"},
		{[]string{"S01"}, []Field{{"attempts", -1}}, "usage", "attempts must be an integer >= 0, not -1"},
		{[]string{"S01"}, []Field{{"effort", 0}}, "state", "effort must be 1, 2 or 3, not 0"},
		{[]string{"S01", "S09"}, []Field{{"size", "S"}}, "no_such_item", "no such item: S09"},
		{[]string{"S01"}, []Field{{"title", "a\nb"}}, "newline_in_field", "title cannot contain a newline"},
	} {
		st := load(t, root)
		_, err := SetFieldsMany(st, c.ids, c.fields, nil, nil)
		wantCode(t, err, c.code)
		if err.Error() != c.message {
			t.Errorf("%v %v: message = %q; want %q", c.ids, c.fields, err.Error(), c.message)
		}
	}
	after, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Errorf("a refused set changed index.json:\n%s", after)
	}
}

// TestSet_BatchCorruptTarget_RefusesAll: every target's slice is read before
// anything changes, so a batch whose second target has an unreadable slice
// file fails and leaves the first target's status, slice file and the
// history as they were.
func TestSet_BatchCorruptTarget_RefusesAll(t *testing.T) {
	one, two := item("S01", "One"), item("S02", "Two")
	one.HasSlice, two.HasSlice = true, true
	root := itemsProject(t, []model.Item{one, two},
		map[string]string{"S01": sliceJSON(t, "S01", "One"), "S02": "{not json\n"})
	dir := filepath.Join(root, store.DirName)
	before := snapshot(t, dir)
	st := load(t, root)
	_, err := SetFieldsMany(st, []string{"S01", "S02"}, []Field{{"status", "done"}}, nil, nil)
	wantCode(t, err, "corrupt")
	if diff := changed(before, snapshot(t, dir)); len(diff) != 0 {
		t.Fatalf("a refused batch changed %q", diff)
	}
	fresh := load(t, root)
	for _, it := range fresh.Index.Items {
		if it.Status != "open" {
			t.Errorf("%s status = %q; want open", it.ID, it.Status)
		}
	}
}
