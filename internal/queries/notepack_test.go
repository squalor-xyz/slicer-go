package queries

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
)

var packTime = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

func budgetOf(n int) *int { return &n }

// expectPack selects and compares the compact manifest and the three
// selections.
func expectPack(t *testing.T, records []model.NoteRecord, sliceNotes []string, o PackOptions,
	manifest string, recordIDs, legacy, texts []string) {
	t.Helper()
	pack, err := SelectNotes(records, sliceNotes, o)
	if err != nil {
		t.Fatal(err)
	}
	b, err := jsonio.EncodeCompact(pack.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSuffix(string(b), "\n"); got != manifest {
		t.Errorf("manifest\n%s\nwant\n%s", got, manifest)
	}
	var gotIDs []string
	for _, n := range pack.Records {
		gotIDs = append(gotIDs, n.ID)
	}
	if !slices.Equal(gotIDs, recordIDs) {
		t.Errorf("records %q, want %q", gotIDs, recordIDs)
	}
	if !slices.Equal(pack.SliceNotes, legacy) {
		t.Errorf("slice notes %q, want %q", pack.SliceNotes, legacy)
	}
	if !slices.Equal(pack.Texts, texts) {
		t.Errorf("texts %q, want %q", pack.Texts, texts)
	}
}

// Higher trust comes first; within a trust level a dated note comes before an
// undated one and a newer one before an older one; ties keep stored order. A
// time without a zone is no date.
func TestSelect_RankTrustThenCreated_StoredOrderTies(t *testing.T) {
	records := []model.NoteRecord{
		{ID: "a", Text: "a", CreatedAt: "2026-01-01T00:00:00Z"},
		{ID: "f", Text: "f"},
		{ID: "b", Text: "b", CreatedAt: "2026-03-01T00:00:00Z"},
		{ID: "c", Text: "c", VerifiedBy: "ci"},
		{ID: "g", Text: "g", CreatedAt: "2027-01-01T00:00:00"},
		{ID: "d", Text: "d", VerifiedBy: "ci", CreatedAt: "2026-01-01T00:00:00Z"},
		{ID: "e", Text: "e", VerifiedBy: "human:bo", CreatedAt: "2025-01-01T00:00:00Z"},
		// The same instant as b, written with an offset.
		{ID: "h", Text: "h", CreatedAt: "2026-03-01T02:00:00+02:00"},
		// The earliest date there is still comes before no date.
		{ID: "z", Text: "z", CreatedAt: "0001-01-01T00:00:00Z"},
	}
	order := []string{"e", "d", "c", "b", "h", "a", "z", "f", "g"}
	expectPack(t, records, nil, PackOptions{Now: packTime, MinTrust: "unverified"},
		`{"selected_ids":["e","d","c","b","h","a","z","f","g"],"omitted":[],"characters":17,"budget":null,"min_trust":"unverified"}`,
		order, nil, order)
	if records[0].ID != "a" || records[7].ID != "h" {
		t.Errorf("the stored records were reordered: %q ... %q", records[0].ID, records[7].ID)
	}
}

// Each note is omitted for the first reason that applies: retracted, kind,
// expired (stale_after at or before now), trust, then budget. omitted lists
// them in stored order.
func TestSelect_ReasonPrecedence_RetractedKindExpiredTrustBudget(t *testing.T) {
	past := "2020-01-01T00:00:00Z"
	records := []model.NoteRecord{
		{ID: "budget", Kind: "keep", Text: "x", VerifiedBy: "ci"},
		{ID: "retracted", Kind: "other", Text: "x", StaleAfter: past, RetractedAt: past},
		{ID: "kind", Kind: "other", Text: "x", StaleAfter: past},
		{ID: "expired", Kind: "keep", Text: "x", StaleAfter: "2026-06-01T12:00:00Z"},
		{ID: "trust", Kind: "keep", Text: "x", StaleAfter: "2026-06-01T12:00:01Z"},
		{ID: "retracted-bad", Kind: "keep", Text: "x", StaleAfter: "soon", RetractedAt: past},
		{ID: "kind-bad", Kind: "other", Text: "x", StaleAfter: "soon"},
		{ID: "later", Kind: "keep", Text: "x", VerifiedBy: "ci", StaleAfter: "2026-06-01T12:00:01Z"},
	}
	expectPack(t, records, nil,
		PackOptions{Now: packTime, Kinds: []string{"keep"}, MinTrust: "machine-confirmed", Budget: budgetOf(0)},
		`{"selected_ids":[],"omitted":[{"id":"budget","reason":"budget"},{"id":"retracted","reason":"retracted"},`+
			`{"id":"kind","reason":"kind"},{"id":"expired","reason":"expired"},{"id":"trust","reason":"trust"},`+
			`{"id":"retracted-bad","reason":"retracted"},{"id":"kind-bad","reason":"kind"},{"id":"later","reason":"budget"}],`+
			`"characters":0,"budget":0,"min_trust":"machine-confirmed"}`,
		nil, nil, nil)
}

// A note costs the runes of its display text, plus one for the separator
// after the first selected note. A note that does not fit is skipped and a
// later, smaller one is still taken.
func TestSelect_Budget_CountsRunesAndSeparators_SkipsOversize(t *testing.T) {
	records := []model.NoteRecord{
		{ID: "a", Text: "ééé", CreatedAt: "2026-01-03T00:00:00Z"},
		{ID: "b", Text: "xxxxxxxxxx", CreatedAt: "2026-01-02T00:00:00Z"},
		{ID: "c", Text: "yy", CreatedAt: "2026-01-01T00:00:00Z"},
	}
	opts := func(n int) PackOptions {
		return PackOptions{Now: packTime, MinTrust: "unverified", Budget: budgetOf(n)}
	}
	expectPack(t, records, nil, opts(6),
		`{"selected_ids":["a","c"],"omitted":[{"id":"b","reason":"budget"}],"characters":6,"budget":6,"min_trust":"unverified"}`,
		[]string{"a", "c"}, nil, []string{"ééé", "yy"})
	expectPack(t, records, nil, opts(5),
		`{"selected_ids":["a"],"omitted":[{"id":"b","reason":"budget"},{"id":"c","reason":"budget"}],"characters":3,"budget":5,"min_trust":"unverified"}`,
		[]string{"a"}, nil, []string{"ééé"})
	// The first selected note pays no separator, also after a skipped one.
	expectPack(t, records[1:], nil, opts(2),
		`{"selected_ids":["c"],"omitted":[{"id":"b","reason":"budget"}],"characters":2,"budget":2,"min_trust":"unverified"}`,
		[]string{"c"}, nil, []string{"yy"})
	// The kind label of the display text counts.
	labelled := []model.NoteRecord{{ID: "k", Kind: "k", Text: "z"}}
	expectPack(t, labelled, nil, opts(4),
		`{"selected_ids":[],"omitted":[{"id":"k","reason":"budget"}],"characters":0,"budget":4,"min_trust":"unverified"}`,
		nil, nil, nil)
	expectPack(t, labelled, nil, opts(5),
		`{"selected_ids":["k"],"omitted":[],"characters":5,"budget":5,"min_trust":"unverified"}`,
		[]string{"k"}, nil, []string{"[k] z"})
}

// The slice's own notes are candidates after the records, named
// slice-legacy-N from 1: unverified, with no kind and no date, drawing on the
// same budget.
func TestSelect_LegacySliceNotes_StableIDsShareBudget(t *testing.T) {
	records := []model.NoteRecord{{ID: "rec", Text: "aaaa", CreatedAt: "2026-01-01T00:00:00Z"}}
	legacy := []string{"first legacy note, too long", "bb", "cc"}
	expectPack(t, records, legacy, PackOptions{Now: packTime, MinTrust: "unverified", Budget: budgetOf(8)},
		`{"selected_ids":["rec","slice-legacy-2"],"omitted":[{"id":"slice-legacy-1","reason":"budget"},`+
			`{"id":"slice-legacy-3","reason":"budget"}],"characters":7,"budget":8,"min_trust":"unverified"}`,
		[]string{"rec"}, []string{"bb"}, []string{"aaaa", "bb"})
	// An undated record ties with the legacy notes and was stored first.
	expectPack(t, []model.NoteRecord{{ID: "undated", Text: "u"}}, []string{"bb"},
		PackOptions{Now: packTime, MinTrust: "unverified"},
		`{"selected_ids":["undated","slice-legacy-1"],"omitted":[],"characters":4,"budget":null,"min_trust":"unverified"}`,
		[]string{"undated"}, []string{"bb"}, []string{"u", "bb"})
	expectPack(t, nil, []string{"bb"}, PackOptions{Now: packTime, Kinds: []string{"review"}, MinTrust: "unverified"},
		`{"selected_ids":[],"omitted":[{"id":"slice-legacy-1","reason":"kind"}],"characters":0,"budget":null,"min_trust":"unverified"}`,
		nil, nil, nil)
	expectPack(t, nil, []string{"bb"}, PackOptions{Now: packTime, Kinds: []string{""}, MinTrust: "unverified"},
		`{"selected_ids":["slice-legacy-1"],"omitted":[],"characters":2,"budget":null,"min_trust":"unverified"}`,
		nil, []string{"bb"}, []string{"bb"})
	expectPack(t, nil, []string{"bb"}, PackOptions{Now: packTime, MinTrust: "machine-confirmed"},
		`{"selected_ids":[],"omitted":[{"id":"slice-legacy-1","reason":"trust"}],"characters":0,"budget":null,"min_trust":"machine-confirmed"}`,
		nil, nil, nil)
}

// expectCode fails unless SelectNotes refuses with this code and message.
func expectCode(t *testing.T, records []model.NoteRecord, o PackOptions, code, message string) {
	t.Helper()
	_, err := SelectNotes(records, nil, o)
	var se *serr.SlicerError
	if !errors.As(err, &se) || se.Code != code || se.Message != message {
		t.Errorf("SelectNotes: error %v; want code %s, %q", err, code, message)
	}
}

// A stale_after that is not a time with a zone is code corrupt.
func TestSelect_MalformedStaleAfter_Corrupt(t *testing.T) {
	for _, bad := range []string{"tomorrow", "2099-01-01T00:00:00", "2099-13-01T00:00:00Z"} {
		expectCode(t, []model.NoteRecord{{ID: "n1", Text: "x", StaleAfter: bad}},
			PackOptions{Now: packTime, MinTrust: "unverified"},
			"corrupt", "note n1 has invalid stale_after; repair its timestamp")
	}
}

// An unknown minimum trust and a negative budget are code usage.
func TestSelect_BadArguments_Usage(t *testing.T) {
	expectCode(t, nil, PackOptions{Now: packTime, MinTrust: "gold"}, "usage",
		"unknown minimum trust 'gold'; choose unverified, machine-confirmed, human-reviewed")
	expectCode(t, nil, PackOptions{Now: packTime, MinTrust: "unverified", Budget: budgetOf(-1)}, "usage",
		"--notes-budget must be a nonnegative integer")
}
