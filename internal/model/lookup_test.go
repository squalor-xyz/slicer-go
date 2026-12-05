package model

import (
	"slices"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
)

// DisplayTitle is a non-empty string short title, else the title.
func TestItem_DisplayTitle(t *testing.T) {
	for _, tc := range []struct {
		short jsonio.Value
		want  string
	}{
		{nil, "Full"}, {jsonio.String(""), "Full"}, {jsonio.String("Short"), "Short"}, {jsonio.Int(5), "Full"},
	} {
		it := Item{Title: "Full", ShortTitle: tc.short}
		if got := it.DisplayTitle(); got != tc.want {
			t.Errorf("DisplayTitle(short %v) = %q; want %q", tc.short, got, tc.want)
		}
	}
}

// The quadrant needs both axes decisively 1 or 3; a 2 on either is "-".
func TestItem_ScoreAndQuadrant(t *testing.T) {
	for _, tc := range []struct {
		importance, urgency, score int
		want                       string
	}{
		{3, 3, 33, "do-now"}, {3, 1, 31, "schedule"}, {1, 3, 13, "delegate"}, {1, 1, 11, "drop"},
		{2, 3, 23, "-"}, {3, 2, 32, "-"}, {2, 2, 22, "-"},
	} {
		it := Item{Importance: tc.importance, Urgency: tc.urgency}
		if it.Score() != tc.score || it.Quadrant() != tc.want {
			t.Errorf("(%d, %d): score %d, quadrant %q; want %d, %q", tc.importance, tc.urgency,
				it.Score(), it.Quadrant(), tc.score, tc.want)
		}
	}
}

// EffortRank puts set efforts first, lightest first, and unset last.
func TestEffortRank_SetFirst(t *testing.T) {
	one, three := 1, 3
	items := []*Item{{ID: "none"}, {ID: "three", Effort: &three}, {ID: "one", Effort: &one}, {ID: "none2"}}
	slices.SortStableFunc(items, func(a, b *Item) int { return CompareEffort(a, b) })
	var got []string
	for _, it := range items {
		got = append(got, it.ID)
	}
	if want := []string{"one", "three", "none", "none2"}; !slices.Equal(got, want) {
		t.Fatalf("effort order = %q; want %q", got, want)
	}
}

// Index and catalog lookups answer with the first row of a duplicate id.
func TestIndex_Lookups(t *testing.T) {
	ix := &Index{
		Items:  []Item{{ID: "S01", Title: "first", PassKey: "v2"}, {ID: "S02", PassKey: ""}, {ID: "S01", Title: "second", PassKey: "v9"}},
		Passes: []PassInfo{{Key: "v1", Heading: "One"}, {Key: "v2"}},
		Catalog: Catalog{Records: []CatalogRecord{
			{ID: "C01", Kind: "goal", Status: "retired"}, {ID: "C02", Kind: "goal", Status: "active"},
			{ID: "C03", Kind: "decision", Status: "active"}, {ID: "C01", Kind: "goal", Title: "dup", Status: "active"},
		}},
	}
	if it := ix.Get("S01"); it == nil || it.Title != "first" {
		t.Fatalf("Get(S01) = %v; want the first S01", it)
	}
	if ix.Get("S09") != nil {
		t.Fatal("Get(S09) found a row")
	}
	if r := ix.Catalog.Get("C01"); r == nil || r.Title != "" {
		t.Fatalf("Catalog.Get(C01) = %v; want the first C01", r)
	}
	var kinds []string
	for _, r := range ix.Catalog.OfKind("goal", true) {
		kinds = append(kinds, r.ID+r.Status)
	}
	if want := []string{"C02active", "C01active", "C01retired"}; !slices.Equal(kinds, want) {
		t.Fatalf("OfKind(goal, retired) = %q; want %q", kinds, want)
	}
	if got := len(ix.Catalog.OfKind("goal", false)); got != 2 {
		t.Fatalf("OfKind(goal) = %d records; want 2", got)
	}
	if got, want := ix.PassKeys(), []string{"v1", "v2", "", "v9"}; !slices.Equal(got, want) {
		t.Fatalf("PassKeys = %q; want %q", got, want)
	}
	if p := ix.PassInfo("v1"); p == nil || p.Heading != "One" {
		t.Fatalf("PassInfo(v1) = %v", p)
	}
	if ix.PassInfo("v9") != nil {
		t.Fatal("PassInfo(v9) found an undeclared target")
	}
}

// Text is the `slicer log` line: padded item and action, "-" for an empty
// from or to, the note with trailing whitespace dropped, then the actor.
func TestLogEntry_Text(t *testing.T) {
	for _, tc := range []struct {
		entry LogEntry
		want  string
	}{
		{LogEntry{When: "W", Item: "S01", Action: "add", To: "open", Note: "One"}, "W  S01   add      - -> open  One"},
		{LogEntry{When: "W", Item: "S04", Action: "done", From: "started", To: "done", Note: "x  ", By: "lee"},
			"W  S04   done     started -> done  x  by lee"},
		{LogEntry{When: "W", Item: "S001234", Action: "landed-ok", From: "a"}, "W  S001234 landed-ok a -> -"},
	} {
		if got := tc.entry.Text(); got != tc.want {
			t.Errorf("Text() = %q; want %q", got, tc.want)
		}
	}
}

// NewestFirst sorts by the timestamp text, newest first, the later-appended
// entry first among equal timestamps.
func TestNewestFirst_TiesLaterFirst(t *testing.T) {
	entries := []LogEntry{{When: "1", Item: "a"}, {When: "3", Item: "b"}, {When: "1", Item: "c"}, {When: "2", Item: "d"}}
	var got []string
	for _, e := range NewestFirst(entries) {
		got = append(got, e.Item)
	}
	if want := []string{"b", "d", "c", "a"}; !slices.Equal(got, want) {
		t.Fatalf("NewestFirst = %q; want %q", got, want)
	}
	if entries[0].Item != "a" {
		t.Fatal("NewestFirst changed its input")
	}
}
