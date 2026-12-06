package ops

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// The expected reasons and messages are what the Python slicer prints.

func sliceFile(root, folder, id string) string {
	return filepath.Join(root, store.DirName, store.SlicesDirName, folder, id+".json")
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// removeProject has S08 and S09 with slice files; next_id is 10, so S09 is the
// most recent id.
func removeProject(t *testing.T, extra ...model.Item) string {
	t.Helper()
	items := append([]model.Item{item("S08", "Eight"), item("S09", "Nine")}, extra...)
	files := map[string]string{}
	for _, it := range items {
		files[it.ID] = sliceJSON(t, it.ID, it.Title)
	}
	return itemsProject(t, items, files)
}

func lastLog(t *testing.T, st *store.State) model.LogEntry {
	t.Helper()
	h, err := st.History()
	if err != nil || len(h) == 0 {
		t.Fatalf("history = %v, %v", h, err)
	}
	return h[len(h)-1]
}

// TestPurge_MentionedInCommit_IdBurned: the most recent id is freed only when
// no commit subject names it; a published id stays burned, so next_id stays
// where it was, though the item and its slice file are gone.
func TestPurge_MentionedInCommit_IdBurned(t *testing.T) {
	root := removeProject(t)
	gitT(t, root, "init", "-q")
	gitT(t, root, "commit", "-q", "--allow-empty", "-m", "land S09 the published idea")
	st := load(t, root)
	res, err := Purge(st, "S09", false)
	if err != nil {
		t.Fatal(err)
	}
	if res.IDFreed || res.Reason != "S09 is named in 1 commit subject(s)" || !res.FileRemoved {
		t.Errorf("result = %+v; want id burned: S09 is named in 1 commit subject(s), file removed", res)
	}
	fresh := load(t, root)
	if fresh.Index.Get("S09") != nil {
		t.Error("S09 is still in the index")
	}
	if fresh.Index.NextID != 10 {
		t.Errorf("next_id = %d; want 10 (the id stays burned)", fresh.Index.NextID)
	}
	if fileExists(sliceFile(root, "", "S09")) {
		t.Error("the slice file is still there")
	}
}

// TestPurge_SubjectNamesAnotherId_IdFreed: a subject that holds the id only
// inside a longer word does not count: S090 and XS09 are other words.
func TestPurge_SubjectNamesAnotherId_IdFreed(t *testing.T) {
	root := removeProject(t)
	gitT(t, root, "init", "-q")
	gitT(t, root, "commit", "-q", "--allow-empty", "-m", "land S090 and XS09 and S09x")
	st := load(t, root)
	res, err := Purge(st, "S09", false)
	if err != nil {
		t.Fatal(err)
	}
	if !res.IDFreed || res.Reason != "it was the most recent id and nothing refers to it" {
		t.Errorf("result = %+v; want the id freed", res)
	}
}

// TestPurge_LatestIdUnreferenced_FreesIdAndLogs: purging the most recent id
// outside Git deletes the item and the slice file, lowers next_id to that id's
// number, and logs the purge with the status the item had and the reason.
func TestPurge_LatestIdUnreferenced_FreesIdAndLogs(t *testing.T) {
	root := removeProject(t)
	st := load(t, root)
	res, err := Purge(st, "S09", false)
	if err != nil {
		t.Fatal(err)
	}
	if !res.IDFreed || res.ID != "S09" || !res.FileRemoved || res.Reason != "it was the most recent id and nothing refers to it" {
		t.Errorf("result = %+v", res)
	}
	fresh := load(t, root)
	if fresh.Index.Get("S09") != nil || fresh.Index.NextID != 9 {
		t.Errorf("after purge: S09 = %v, next_id = %d; want gone and 9", fresh.Index.Get("S09"), fresh.Index.NextID)
	}
	if fileExists(sliceFile(root, "", "S09")) {
		t.Error("the slice file is still there")
	}
	e := lastLog(t, fresh)
	if e.Item != "S09" || e.Action != "purge" || e.From != "open" || e.To != "" || e.Note != res.Reason || e.By != "" {
		t.Errorf("history = %+v", e)
	}
}

// TestPurge_EarlierId_KeepsIdBurned: an id that is not the most recent is never
// handed back, so next_id is unchanged.
func TestPurge_EarlierId_KeepsIdBurned(t *testing.T) {
	root := removeProject(t)
	st := load(t, root)
	res, err := Purge(st, "S08", false)
	if err != nil {
		t.Fatal(err)
	}
	if res.IDFreed || res.Reason != "S08 is not the most recent id" {
		t.Errorf("result = %+v", res)
	}
	if fresh := load(t, root); fresh.Index.NextID != 10 {
		t.Errorf("next_id = %d; want 10", fresh.Index.NextID)
	}
}

// TestPurge_RowWithNoSliceFile_ReportsNoFileRemoved: an item with no slice
// file purges, and the result says no file was removed.
func TestPurge_RowWithNoSliceFile_ReportsNoFileRemoved(t *testing.T) {
	root := itemsProject(t, []model.Item{item("S09", "Nine")}, nil)
	res, err := Purge(load(t, root), "S09", false)
	if err != nil {
		t.Fatal(err)
	}
	if res.FileRemoved {
		t.Errorf("result = %+v; want file_removed false", res)
	}
}

// TestPurge_ForcedWithReferences_KeepsIdBurned: forced past the guard, a most
// recent id that another item was discovered from, or that is a sliver parent,
// stays burned and says which reference holds it.
func TestPurge_ForcedWithReferences_KeepsIdBurned(t *testing.T) {
	src := item("S10", "Found")
	src.DiscoveredFrom = "S09"
	kid := item("S11", "Kid")
	kid.Parent = "S09"
	for _, c := range []struct {
		name   string
		extra  model.Item
		reason string
	}{
		{"discovered_from", src, "S09 is referenced by discovered_from"},
		{"parent", kid, "S09 is referenced by parent"},
	} {
		// next_id stays 10, so by number S09 is still the most recent id.
		root := removeProject(t, c.extra)
		res, err := Purge(load(t, root), "S09", true)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if res.IDFreed || res.Reason != c.reason {
			t.Errorf("%s: result = %+v; want burned: %s", c.name, res, c.reason)
		}
	}
}

// TestPurge_Blockers_RefusedWithoutForce: a dependent, a sliver, a
// discovered-from source or a done item refuses with code state, the item
// named, every reason joined and "Pass --force.", and saves nothing.
func TestPurge_Blockers_RefusedWithoutForce(t *testing.T) {
	dep := item("S10", "Dep")
	dep.DependsOn = []string{"S08"}
	root := removeProject(t, dep)
	dir := filepath.Join(root, store.DirName)
	before := snapshot(t, dir)
	st := load(t, root)
	_, err := Purge(st, "S08", false)
	wantCode(t, err, "state")
	if want := "cannot purge S08: S10 depend(s) on it. Pass --force."; err.Error() != want {
		t.Errorf("message = %q; want %q", err.Error(), want)
	}
	if diff := changed(before, snapshot(t, dir)); len(diff) != 0 {
		t.Errorf("a refused purge changed %q", diff)
	}
	if _, err := Purge(load(t, root), "S08", true); err != nil {
		t.Errorf("forced purge: %v", err)
	}
}

// TestPurge_UnknownItem_NoSuchItem: purging an id the index lacks is code
// no_such_item.
func TestPurge_UnknownItem_NoSuchItem(t *testing.T) {
	st := load(t, removeProject(t))
	_, err := Purge(st, "S99", false)
	wantCode(t, err, "no_such_item")
}

// TestPurge_StrictRenderFailure_KeepsIndexAndFile: under --render --strict the
// slice file is deleted only after the render succeeded, so a render failure
// leaves the index, the file and the history as they were.
func TestPurge_StrictRenderFailure_KeepsIndexAndFile(t *testing.T) {
	root := project(t)
	// slice.md would not do: the purged slice is no longer rendered.
	if err := os.WriteFile(filepath.Join(root, store.DirName, store.TemplatesDirName, "roadmap.md"),
		[]byte("# {{nope}}\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, store.DirName)
	before := snapshot(t, dir)
	if _, ok := before["slices/S01.json"]; !ok {
		t.Fatal("fixture lacks slices/S01.json")
	}
	st := load(t, root)
	_, err := RenderGated(st, ModeFor(true, true), func() error {
		_, err := Purge(st, "S01", true)
		return err
	})
	wantCode(t, err, "render")
	if diff := changed(before, snapshot(t, dir)); len(diff) != 0 {
		t.Errorf("a failed strict purge changed %q", diff)
	}
}

// TestRetire_OpenItem_MovesFileSetsReasonAndLogs: retiring sets the retired
// status and the stripped reason, moves the slice file to the retired folder,
// keeps the id claimed, and logs the status change with the reason as note.
func TestRetire_OpenItem_MovesFileSetsReasonAndLogs(t *testing.T) {
	root := removeProject(t)
	st := load(t, root)
	it, err := Retire(st, "S08", "  superseded by S09 \n", false)
	if err != nil {
		t.Fatal(err)
	}
	if it.Status != "retired" || it.Reason != "superseded by S09" {
		t.Errorf("item = %q, reason %q", it.Status, it.Reason)
	}
	if fileExists(sliceFile(root, "", "S08")) || !fileExists(sliceFile(root, "retired", "S08")) {
		t.Error("the slice file did not move to retired/")
	}
	fresh := load(t, root)
	if got := fresh.Index.Get("S08"); got == nil || got.Status != "retired" || got.Reason != "superseded by S09" || fresh.Index.NextID != 10 {
		t.Errorf("stored item = %+v, next_id %d", got, fresh.Index.NextID)
	}
	e := lastLog(t, fresh)
	if e.Item != "S08" || e.Action != "retire" || e.From != "open" || e.To != "retired" || e.Note != "superseded by S09" {
		t.Errorf("history = %+v", e)
	}
}

// TestRetire_BlankReason_Refused: a reason that is only whitespace is refused
// with code state before anything is looked up, and saves nothing.
func TestRetire_BlankReason_Refused(t *testing.T) {
	root := removeProject(t)
	dir := filepath.Join(root, store.DirName)
	before := snapshot(t, dir)
	_, err := Retire(load(t, root), "S08", "   ", false)
	wantCode(t, err, "state")
	if err.Error() != "retiring needs a reason; pass --reason" {
		t.Errorf("message = %q", err.Error())
	}
	if diff := changed(before, snapshot(t, dir)); len(diff) != 0 {
		t.Errorf("a refused retire changed %q", diff)
	}
}

// TestRetire_NoRetiredStatus_Refused: a project that declares no retired
// status cannot retire; the refusal names the config key.
func TestRetire_NoRetiredStatus_Refused(t *testing.T) {
	st := load(t, removeProject(t))
	st.Config.RetiredStatus = ""
	_, err := Retire(st, "S08", "obsolete", false)
	wantCode(t, err, "state")
	if want := "this project declares no retired status; set retired_status in config"; err.Error() != want {
		t.Errorf("message = %q; want %q", err.Error(), want)
	}
}

// TestRetire_DoneItem_NeedsForce: a done item is refused without force, with
// the reason and "Pass --force.", and retires with it.
func TestRetire_DoneItem_NeedsForce(t *testing.T) {
	done := item("S08", "Eight")
	done.Status = "done"
	root := itemsProject(t, []model.Item{done}, nil)
	_, err := Retire(load(t, root), "S08", "obsolete", false)
	wantCode(t, err, "state")
	if want := "cannot retire S08: it is done; removing it hides landed work. Pass --force."; err.Error() != want {
		t.Errorf("message = %q; want %q", err.Error(), want)
	}
	it, err := Retire(load(t, root), "S08", "obsolete", true)
	if err != nil || it.Status != "retired" {
		t.Errorf("forced retire = %v, %v", it, err)
	}
}

// TestRetire_UnknownItem_NoSuchItem: retiring an id the index lacks is code
// no_such_item.
func TestRetire_UnknownItem_NoSuchItem(t *testing.T) {
	_, err := Retire(load(t, removeProject(t)), "S99", "obsolete", false)
	wantCode(t, err, "no_such_item")
}
