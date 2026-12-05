package queries

import (
	"errors"
	"slices"
	"testing"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
)

// An offset skips eligible items as they stand: skipping S01 does not
// pretend it is done, so S02, which waits on it, stays blocked and the
// offset lands on S03.
func TestNext_Offset_SkipsWithoutSimulating(t *testing.T) {
	a := item("S01", 3, 3)
	b := item("S02", 2, 2)
	b.DependsOn = []string{"S01"}
	c := item("S03", 1, 1)
	st := project(t, "{}\n", nil, []model.Item{a, b, c})
	var got []string
	for offset := 0; offset < 3; offset++ {
		res, err := NextItem(st, offset, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if res.Item == nil {
			got = append(got, "-")
		} else {
			got = append(got, res.Item.ID)
		}
		if len(res.Blocked) != 1 || res.Blocked[0].ID != "S02" || !slices.Equal(res.Blocked[0].WaitingOn, []string{"S01"}) {
			t.Errorf("offset %d: blocked = %+v; want S02 waiting on S01", offset, res.Blocked)
		}
	}
	if want := []string{"S01", "S03", "-"}; !slices.Equal(got, want) {
		t.Fatalf("items at offsets 0..2 = %v; want %v", got, want)
	}
}

func wantUsage(t *testing.T, err error, message string) {
	t.Helper()
	var se *serr.SlicerError
	if !errors.As(err, &se) || se.Code != "usage" || se.Message != message {
		t.Fatalf("err = %v; want usage %q", err, message)
	}
}

// Held, unspecified and capped items stay out and are reported; a started
// item at the cap is a resume and stays in.
func TestNext_Pool_SkipsHeldUnspecifiedCapped(t *testing.T) {
	held := item("S01", 3, 3)
	held.Flags = []string{"x", "needs-owner"}
	unspecified := item("S02", 3, 3)
	unspecified.HasSlice = true
	capped := item("S03", 3, 3)
	capped.Attempts = 2
	resumed := item("S04", 1, 1)
	resumed.Status, resumed.Attempts = "started", 5
	st := project(t, "{}\n", nil, []model.Item{held, unspecified, capped, resumed},
		model.Slice{ID: "S02", Title: "Item S02", Sections: []model.Section{
			{Heading: "Failing tests", Body: "TBD"}, {Heading: "Implement", Body: " \n"}, {Heading: "Check", Body: "ok"}}})
	limit := 2
	res, err := NextItem(st, 0, Options{MaxAttempts: &limit})
	if err != nil {
		t.Fatal(err)
	}
	if res.Item == nil || res.Item.ID != "S04" {
		t.Fatalf("item = %v; want S04", res.Item)
	}
	if len(res.Held) != 1 || res.Held[0].ID != "S01" || !slices.Equal(res.Held[0].Flags, []string{"needs-owner"}) {
		t.Errorf("held = %+v; want S01 [needs-owner]", res.Held)
	}
	if len(res.Unspecified) != 1 || res.Unspecified[0].ID != "S02" ||
		!slices.Equal(res.Unspecified[0].Missing, []string{"Implement", "Failing tests"}) ||
		!slices.Equal(res.Unspecified[0].Placeholders, []string{"Failing tests"}) {
		t.Errorf("unspecified = %+v; want S02 missing [Implement, Failing tests]", res.Unspecified)
	}
	if len(res.Capped) != 1 || res.Capped[0] != (Capped{ID: "S03", Attempts: 2, MaxAttempts: 2}) {
		t.Errorf("capped = %+v; want S03 at 2 of 2", res.Capped)
	}
	zero := 0
	_, err = NextItem(st, 0, Options{MaxAttempts: &zero})
	wantUsage(t, err, "next --max-attempts must be an integer >= 1")
	_, err = NextItem(st, -1, Options{})
	wantUsage(t, err, "next offset must be a nonnegative integer")
}

// The review queue puts a held review (reviewing) before a waiting one.
func TestNext_Review_ReviewingFirst(t *testing.T) {
	waiting := item("S01", 3, 3)
	waiting.Status = "review"
	taken := item("S02", 1, 1)
	taken.Status = "reviewing"
	open := item("S03", 3, 3)
	st := project(t, "{}\n", nil, []model.Item{waiting, taken, open})
	var got []string
	for offset := 0; offset < 3; offset++ {
		res, err := NextItem(st, offset, Options{Review: true})
		if err != nil {
			t.Fatal(err)
		}
		if res.Item != nil {
			got = append(got, res.Item.ID)
		}
	}
	if want := []string{"S02", "S01"}; !slices.Equal(got, want) {
		t.Fatalf("review queue = %v; want %v", got, want)
	}
}

// A custom queue ranks the holder's claims, then unclaimed items, each by
// effective score; another owner's claim is reported, not offered.
func TestNext_Queue_ClaimsFirstOthersClaimedElsewhere(t *testing.T) {
	mine := item("S01", 1, 1)
	mine.Status, mine.ClaimOwner, mine.ClaimAt = "later", "me", "2026-12-05T00:00:00Z"
	low := item("S02", 1, 2)
	low.Status = "later"
	high := item("S03", 3, 3)
	high.Status = "later"
	theirs := item("S04", 3, 3)
	theirs.Status, theirs.ClaimOwner, theirs.ClaimAt = "later", "them", "2026-12-05T00:00:00Z"
	st := project(t, "{}\n", nil, []model.Item{mine, low, high, theirs})
	queue := "later"
	var got []string
	var res *NextResult
	for offset := 0; offset < 4; offset++ {
		var err error
		if res, err = NextItem(st, offset, Options{Queue: &queue, Owner: "me"}); err != nil {
			t.Fatal(err)
		}
		if res.Item != nil {
			got = append(got, res.Item.ID)
		}
	}
	if want := []string{"S01", "S03", "S02"}; !slices.Equal(got, want) {
		t.Fatalf("queue = %v; want %v", got, want)
	}
	if !slices.Equal(res.ClaimedElsewhere, []Claimed{{ID: "S04", Owner: "them"}}) {
		t.Errorf("claimed elsewhere = %+v; want S04 by them", res.ClaimedElsewhere)
	}
	open := "open"
	_, err := NextItem(st, 0, Options{Queue: &open})
	wantUsage(t, err, "next --status 'open': choose one of ['later', 'review']")
}

// --ready moves ready items ahead inside their group (tier, release target,
// wave) and nowhere else: a stale record is not ready.
func TestNext_PreferReady_ReadyFirstWithinGroup(t *testing.T) {
	first := item("S01", 3, 3)
	stale := item("S02", 2, 2)
	ready := item("S03", 1, 1)
	started := item("S04", 1, 1)
	started.Status = "started"
	sl := func(id string) model.Slice {
		return model.Slice{ID: id, Title: "Item " + id, Sections: []model.Section{{Heading: "Implement", Body: "x"}, {Heading: "Check", Body: "y"}}}
	}
	s3 := sl("S03")
	ready.HasSlice, stale.HasSlice = true, true
	ready.Readiness = &model.Readiness{By: "fx", At: "2026-12-05T00:00:00Z", Digest: model.SpecDigest(&s3)}
	stale.Readiness = &model.Readiness{By: "fx", At: "2026-12-05T00:00:00Z", Digest: "sha256:0"}
	st := project(t, "{}\n", nil, []model.Item{first, stale, ready, started}, sl("S02"), s3)
	order := func(prefer bool) []string {
		var got []string
		for offset := 0; offset < 4; offset++ {
			res, err := NextItem(st, offset, Options{PreferReady: prefer})
			if err != nil {
				t.Fatal(err)
			}
			if res.Item != nil {
				got = append(got, res.Item.ID)
			}
		}
		return got
	}
	if got, want := order(false), []string{"S04", "S01", "S02", "S03"}; !slices.Equal(got, want) {
		t.Fatalf("plain order = %v; want %v", got, want)
	}
	if got, want := order(true), []string{"S04", "S03", "S01", "S02"}; !slices.Equal(got, want) {
		t.Fatalf("ready-first order = %v; want %v", got, want)
	}
}

// Work a sibling worktree holds is skipped and reported, unless this
// checkout has it in work too; a blocked item is reported only as blocked.
func TestNext_Elsewhere_SkippedUnlessLocal(t *testing.T) {
	away := item("S01", 3, 3)
	local := item("S02", 2, 2)
	local.Status = "started"
	waits := item("S03", 3, 3)
	waits.DependsOn = []string{"S04"}
	parked := item("S04", 1, 1)
	parked.Status = "parked"
	st := project(t, "{}\n", nil, []model.Item{away, local, waits, parked})
	rows := []Sibling{{Worktree: "wt1", Owner: "kim", Status: "started"}}
	res, err := NextItem(st, 0, Options{Elsewhere: map[string][]Sibling{"S01": rows, "S02": rows, "S03": rows}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Item == nil || res.Item.ID != "S02" {
		t.Fatalf("item = %v; want S02", res.Item)
	}
	if len(res.Elsewhere) != 1 || res.Elsewhere[0].ID != "S01" || !slices.Equal(res.Elsewhere[0].Siblings, rows) {
		t.Errorf("elsewhere = %+v; want only S01", res.Elsewhere)
	}
	// A batch keeps blocked items in its pool; S03 is still reported only
	// as blocked.
	batch, err := NextBatch(st, 3, Options{Elsewhere: map[string][]Sibling{"S01": rows, "S03": rows}})
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Elsewhere) != 1 || batch.Elsewhere[0].ID != "S01" {
		t.Errorf("batch elsewhere = %+v; want only S01", batch.Elsewhere)
	}
	if got := ids(batch.Items); !slices.Equal(got, []string{"S02"}) {
		t.Errorf("batch = %v; want [S02]", got)
	}
}

// --flag keeps an item with any flag matching a pattern; --no-flag drops
// one and wins; --tree and --size narrow the pool.
func TestNext_Narrowing_FlagsTreeSize(t *testing.T) {
	a := item("S01", 3, 3)
	a.Flags = []string{"risk/high"}
	b := item("S02", 2, 2)
	b.Flags, b.Trees = []string{"risk-low", "ui"}, []string{"ui"}
	c := item("S03", 1, 1)
	c.Size = jsonio.String("M")
	st := project(t, "{}\n", nil, []model.Item{a, b, c})
	first := func(o Options) string {
		res, err := NextItem(st, 0, o)
		if err != nil {
			t.Fatal(err)
		}
		if res.Item == nil {
			return "-"
		}
		return res.Item.ID
	}
	ui, size := "ui", "M"
	for _, tc := range []struct {
		name string
		o    Options
		want string
	}{
		{"flag star crosses slash", Options{Flags: []string{"risk*"}}, "S01"},
		{"no-flag wins", Options{Flags: []string{"risk*"}, NoFlags: []string{"risk/*"}}, "S02"},
		{"no-flag alone", Options{NoFlags: []string{"risk*"}}, "S03"},
		{"tree", Options{Tree: &ui}, "S02"},
		{"size", Options{Size: &size}, "S03"},
	} {
		if got := first(tc.o); got != tc.want {
			t.Errorf("%s: item = %s; want %s", tc.name, got, tc.want)
		}
	}
	_, err := NextItem(st, 0, Options{NoFlags: []string{""}})
	wantUsage(t, err, "next flag patterns cannot be empty")
}

func TestFnmatchCase(t *testing.T) {
	for _, tc := range []struct {
		name, pattern string
		want          bool
	}{
		{"risk-high", "risk-*", true},
		{"Risk-high", "risk-*", false},
		{"a/b", "a*", true},
		{"ab", "a?", true},
		{"abc", "a?", false},
		{"a", "[!b]", true},
		{"b", "[!b]", false},
		{"c", "[a-d]", true},
		{"e", "[a-d]", false},
		{"[x", "[x", true},
		{"a.b", "a.b", true},
		{"axb", "a.b", false},
		{"-", "[a-]", true},
	} {
		if got := FnmatchCase(tc.name, tc.pattern); got != tc.want {
			t.Errorf("FnmatchCase(%q, %q) = %v; want %v", tc.name, tc.pattern, got, tc.want)
		}
	}
}

// A batch takes a dependency before its dependent even when the dependent
// ranks higher, and reports only what still waits outside the batch.
func TestNextBatch_DependencyBeforeDependent(t *testing.T) {
	dependent := item("S01", 3, 3)
	dependent.DependsOn = []string{"S02"}
	dependency := item("S02", 1, 1)
	outside := item("S03", 2, 2)
	outside.DependsOn = []string{"S04"}
	parked := item("S04", 1, 1)
	parked.Status = "parked"
	st := project(t, "{}\n", nil, []model.Item{dependent, dependency, outside, parked})
	res, err := NextBatch(st, 3, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(res.Items); !slices.Equal(got, []string{"S02", "S01"}) {
		t.Fatalf("batch = %v; want [S02 S01]", got)
	}
	if len(res.Blocked) != 1 || res.Blocked[0].ID != "S03" {
		t.Errorf("blocked = %+v; want only S03", res.Blocked)
	}
	small, err := NextBatch(st, 1, Options{})
	if err != nil {
		t.Fatal(err)
	}
	// S01 is left out only because the batch is full: not blocked.
	if got := ids(small.Items); !slices.Equal(got, []string{"S02"}) || len(small.Blocked) != 1 || small.Blocked[0].ID != "S03" {
		t.Fatalf("batch of 1 = %v, blocked %+v; want [S02] and only S03 blocked", got, small.Blocked)
	}
	_, err = NextBatch(st, 0, Options{})
	wantUsage(t, err, "next --batch must be an integer >= 1")
}

// --disjoint skips an item whose files overlap a chosen item's and lists an
// item whose files section names no path.
func TestNextBatch_Disjoint(t *testing.T) {
	a := item("S01", 3, 3)
	b := item("S02", 2, 2)
	c := item("S03", 1, 1)
	d := item("S04", 1, 1)
	for _, it := range []*model.Item{&a, &b, &c} {
		it.HasSlice = true
	}
	sl := func(id, files string) model.Slice {
		return model.Slice{ID: id, Title: "Item " + id, Sections: []model.Section{
			{Heading: "Files", Body: files}, {Heading: "Implement", Body: "x"}, {Heading: "Check", Body: "y"}}}
	}
	st := project(t, `{"files_section": "Files"}`+"\n", nil, []model.Item{a, b, c, d},
		sl("S01", "- `pkg/a.go`"), sl("S02", "- `pkg/a.go`\n- `pkg/b.go`"), sl("S03", "- `pkg/c.go`"))
	res, err := NextBatch(st, 4, Options{Disjoint: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(res.Items); !slices.Equal(got, []string{"S01", "S03"}) {
		t.Fatalf("disjoint batch = %v; want [S01 S03]", got)
	}
	if !slices.Equal(res.UnknownFiles, []string{"S04"}) {
		t.Errorf("unknown files = %v; want [S04]", res.UnknownFiles)
	}
	plain := project(t, "{}\n", nil, []model.Item{a})
	_, err = NextBatch(plain, 2, Options{Disjoint: true})
	wantUsage(t, err, "next --batch --disjoint needs files_section: name the section that lists an item's files with `slicer config files_section NAME`")
}
