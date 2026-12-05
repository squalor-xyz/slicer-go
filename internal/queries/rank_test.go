package queries

import (
	"slices"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/model"
)

func wave(n int) *int { return &n }

// Started work leads; inside the open group the declared release targets
// order the named rows, waves order a target's rows (numbered, then none),
// score orders a wave, and a row with no target merges in by score.
func TestRank_ReleaseTargetWaveScore_Order(t *testing.T) {
	passes := []model.PassInfo{{Key: "v1"}, {Key: "v2"}}
	a := item("S01", 3, 3) // v2, no wave, 33
	a.PassKey = "v2"
	b := item("S02", 1, 1) // v1 wave 2, 11
	b.PassKey, b.Wave = "v1", wave(2)
	c := item("S03", 1, 1) // v1 wave 1, 11
	c.PassKey, c.Wave = "v1", wave(1)
	d := item("S04", 3, 3) // v1, no wave, 33
	d.PassKey = "v1"
	f := item("S05", 2, 2) // v1 wave 1, 22
	f.PassKey, f.Wave = "v1", wave(1)
	e := item("S06", 2, 2) // no target, 22
	g := item("S07", 1, 1) // started, v2, 11
	g.PassKey, g.Status = "v2", "started"
	st := project(t, "{}\n", passes, []model.Item{a, b, c, d, f, e, g})
	var all []*model.Item
	for n := range st.Index.Items {
		all = append(all, &st.Index.Items[n])
	}
	got := ids(RankedOrder(st.Index, st.Config, all, true, true))
	want := []string{"S07", "S05", "S06", "S03", "S02", "S04", "S01"}
	if !slices.Equal(got, want) {
		t.Fatalf("RankedOrder = %v; want %v", got, want)
	}
}

// Without release targets: in work, then open, then blocked or any other
// status, then parked, each by effective score with queue order breaking
// ties. A blocker inherits its dependent's score. Ascending reverses it.
func TestRank_TiersScoresTies_AndAscending(t *testing.T) {
	parked := item("S01", 3, 3)
	parked.Status = "parked"
	low := item("S02", 1, 1) // inherits 33 from S05
	tieA := item("S03", 2, 2)
	tieB := item("S04", 2, 2)
	blocked := item("S05", 3, 3)
	blocked.DependsOn = []string{"S02"}
	started := item("S06", 1, 1)
	started.Status = "started"
	other := item("S07", 3, 3)
	other.Status = "later"
	st := project(t, "{}\n", nil, []model.Item{parked, low, tieA, tieB, blocked, started, other})
	var all []*model.Item
	for n := range st.Index.Items {
		all = append(all, &st.Index.Items[n])
	}
	got := ids(RankedOrder(st.Index, st.Config, all, true, true))
	want := []string{"S06", "S02", "S03", "S04", "S05", "S07", "S01"}
	if !slices.Equal(got, want) {
		t.Fatalf("descending = %v; want %v", got, want)
	}
	got = ids(RankedOrder(st.Index, st.Config, all, false, true))
	want = []string{"S01", "S05", "S07", "S03", "S04", "S02", "S06"}
	if !slices.Equal(got, want) {
		t.Fatalf("ascending = %v; want %v", got, want)
	}
}
