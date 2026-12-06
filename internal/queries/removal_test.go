package queries

import (
	"path/filepath"
	"slices"
	"testing"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/model"
)

// TestBlockers_OrderAndWording: the reasons not to remove an item come in the
// order dependents, slivers, discovered-from sources (purge only), done, with
// Python's wording: "depend(s) on it" always, "is a sliver" for one and "are
// slivers" for several.
func TestBlockers_OrderAndWording(t *testing.T) {
	target := item("S01", 2, 2)
	target.Status = "done"
	dep := item("S02", 2, 2)
	dep.DependsOn = []string{"S01"}
	dep2 := item("S03", 2, 2)
	dep2.DependsOn = []string{"S01"}
	sliver := item("S04", 2, 2)
	sliver.Parent = "S01"
	source := item("S05", 2, 2)
	source.DiscoveredFrom = "S01"
	st := project(t, "{}", nil, []model.Item{target, dep, dep2, sliver, source})

	got, err := Blockers(st, "S01", true)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"S02, S03 depend(s) on it", "S04 is a sliver of it", "S05 discovered from it",
		"it is done; removing it hides landed work"}
	if !slices.Equal(got, want) {
		t.Errorf("purge blockers = %q; want %q", got, want)
	}

	got, err = Blockers(st, "S01", false)
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"S02, S03 depend(s) on it", "S04 is a sliver of it", "it is done; removing it hides landed work"}
	if !slices.Equal(got, want) {
		t.Errorf("retire blockers = %q; want %q (a discovered-from source blocks a purge only)", got, want)
	}
}

// TestBlockers_SeveralSlivers_ArePlural: more than one sliver reads "are
// slivers of it".
func TestBlockers_SeveralSlivers_ArePlural(t *testing.T) {
	a, b := item("S02", 2, 2), item("S03", 2, 2)
	a.Parent, b.Parent = "S01", "S01"
	st := project(t, "{}", nil, []model.Item{item("S01", 2, 2), a, b})
	got, err := Blockers(st, "S01", false)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"S02, S03 are slivers of it"}; !slices.Equal(got, want) {
		t.Errorf("blockers = %q; want %q", got, want)
	}
}

// TestBlockers_UnknownItem_NoSuchItem: an id the index lacks is code
// no_such_item, not an empty list.
func TestBlockers_UnknownItem_NoSuchItem(t *testing.T) {
	st := project(t, "{}", nil, []model.Item{item("S01", 2, 2)})
	_, err := Blockers(st, "S99", false)
	se, ok := err.(*serr.SlicerError)
	if !ok || se.Code != "no_such_item" || se.Message != "no such item: S99" {
		t.Fatalf("error = %v; want no_such_item: no such item: S99", err)
	}
}

// TestReclaimCheck_Reasons: an id is freed only when nothing discovered from
// it, it has no slivers, it parses as an allocated id and is the most recent
// one; the first failing rule names itself, in that order.
func TestReclaimCheck_Reasons(t *testing.T) {
	disc := item("S02", 2, 2)
	disc.DiscoveredFrom = "S01"
	kid := item("S03", 2, 2)
	kid.Parent = "S01"
	odd := item("X-7", 2, 2)
	for _, c := range []struct {
		name  string
		items []model.Item
		id    string
		freed bool
		why   string
	}{
		{"discovered_from", []model.Item{item("S01", 2, 2), disc}, "S01", false, "S01 is referenced by discovered_from"},
		{"parent", []model.Item{item("S01", 2, 2), kid}, "S01", false, "S01 is referenced by parent"},
		{"not an id", []model.Item{odd}, "X-7", false, "X-7 is not an allocated id"},
		{"earlier", []model.Item{item("S01", 2, 2), item("S02", 2, 2)}, "S01", false, "S01 is not the most recent id"},
		{"latest", []model.Item{item("S01", 2, 2), item("S02", 2, 2)}, "S02", true, "it was the most recent id and nothing refers to it"},
	} {
		st := project(t, "{}", nil, c.items)
		freed, why := ReclaimCheck(st, c.id)
		if freed != c.freed || why != c.why {
			t.Errorf("%s: ReclaimCheck(%s) = %v, %q; want %v, %q", c.name, c.id, freed, why, c.freed, c.why)
		}
	}
}

// TestPreviewRemoval_PurgeAndRetire: a preview names its mode, blockers and the
// slice file's path; a purge preview adds the id's fate and the reason, a
// retire preview leaves both empty. An item with no slice file has no path.
func TestPreviewRemoval_PurgeAndRetire(t *testing.T) {
	st := project(t, "{}", nil, []model.Item{item("S01", 2, 2), item("S02", 2, 2)}, model.Slice{ID: "S02", Title: "Item S02"})

	p, err := PreviewRemoval(st, "S02", true)
	if err != nil {
		t.Fatal(err)
	}
	if p.Mode != "purge" || !p.IDFreed || p.Reason != "it was the most recent id and nothing refers to it" ||
		p.File != filepath.Join(st.Root, ".slicer", "slices", "S02.json") || !p.HasFile || len(p.Blockers) != 0 {
		t.Errorf("purge preview = %+v", p)
	}

	r, err := PreviewRemoval(st, "S02", false)
	if err != nil {
		t.Fatal(err)
	}
	if r.Mode != "retire" || r.IDFreed || r.Reason != "" {
		t.Errorf("retire preview = %+v; want mode retire, id kept, no reason", r)
	}

	n, err := PreviewRemoval(st, "S01", true)
	if err != nil {
		t.Fatal(err)
	}
	if n.HasFile || n.File != "" || n.IDFreed || n.Reason != "S01 is not the most recent id" {
		t.Errorf("preview of an item with no file = %+v", n)
	}

	if _, err := PreviewRemoval(st, "S99", true); err == nil {
		t.Error("preview of an unknown id succeeded")
	}
}
