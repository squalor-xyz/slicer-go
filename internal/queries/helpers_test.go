package queries

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// item returns an open index row with the given id and priority.
func item(id string, importance, urgency int) model.Item {
	return model.Item{ID: id, Title: "Item " + id, Status: "open", Importance: importance, Urgency: urgency}
}

// project writes config (JSON text), an index holding passes and items, and
// slices, then loads it.
func project(t *testing.T, cfg string, passes []model.PassInfo, items []model.Item, slices ...model.Slice) *store.State {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, store.DirName)
	if err := os.MkdirAll(filepath.Join(dir, "slices"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, store.ConfigName), []byte(cfg), 0o666); err != nil {
		t.Fatal(err)
	}
	ix := &model.Index{Version: model.SchemaVersion, IDPrefix: "S", IDWidth: 2, NextID: len(items) + 1,
		Passes: passes, Items: items, Catalog: model.Catalog{NextID: 1, IDPrefix: "C", IDWidth: 2}}
	if err := jsonio.WriteJSON(filepath.Join(dir, store.IndexName), ix.ToDict()); err != nil {
		t.Fatal(err)
	}
	for _, sl := range slices {
		if err := jsonio.WriteJSON(filepath.Join(dir, "slices", sl.ID+".json"), sl.ToDict()); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// ids returns the items' ids in order.
func ids(items []*model.Item) []string {
	out := []string{}
	for _, it := range items {
		out = append(out, it.ID)
	}
	return out
}
