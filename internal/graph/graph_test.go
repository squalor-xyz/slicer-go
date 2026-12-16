package graph

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/squalor-xyz/slicer-go/internal/config"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
)

func equal(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v; want %#v", got, want)
	}
}

// item is an unscored item (importance and urgency 2, as Python defaults).
func item(id, status string, deps ...string) model.Item {
	return model.Item{ID: id, Title: "Title " + id, Status: status, DependsOn: deps, Importance: 2, Urgency: 2}
}

func scored(importance, urgency int, it model.Item) model.Item {
	it.Importance, it.Urgency = importance, urgency
	return it
}

func sliver(id, status, parent string) model.Item {
	it := item(id, status)
	it.Parent = parent
	return it
}

func waved(wave int, pass string, it model.Item) model.Item {
	it.Wave, it.PassKey = &wave, pass
	return it
}

func set(statuses ...string) map[string]bool {
	out := map[string]bool{}
	for _, s := range statuses {
		out[s] = true
	}
	return out
}

func TestEffectiveScore_Cycle_Terminates(t *testing.T) {
	ix := &model.Index{Items: []model.Item{
		scored(1, 1, item("A", "open", "B")),
		scored(3, 2, item("B", "open", "C")),
		scored(2, 1, item("C", "open", "A")),
		scored(1, 3, item("D", "open", "D")),
		scored(2, 2, item("E", "open", "A")),
	}}
	done := make(chan map[string]int, 1)
	go func() { done <- EffectiveScores(ix) }()
	select {
	case got := <-done:
		// The cycle equalises to its maximum; the self-cycle and the outside
		// dependent keep their own scores.
		equal(t, got, map[string]int{"A": 32, "B": 32, "C": 32, "D": 13, "E": 22})
	case <-time.After(5 * time.Second):
		t.Fatal("EffectiveScores did not terminate on a cycle")
	}
}

// The expected scores are traced by hand through graph.py effective_scores:
// eff starts at importance*10+urgency per item (a later duplicate id
// overwrites an earlier one, as in the dict comprehension), edges to unknown
// ids are dropped, and the edges relax in item then declared order until a
// pass changes nothing.
func TestEffectiveScore_MatchesPython(t *testing.T) {
	ix := &model.Index{Items: []model.Item{
		scored(1, 1, item("S1", "open", "S2", "X9")),
		scored(1, 2, item("S2", "open", "S3")),
		scored(2, 1, item("S3", "open")),
		scored(3, 3, item("S4", "open", "S2")),
		scored(2, 2, item("S5", "open", "S6", "S7")),
		scored(1, 3, item("S6", "open", "S7")),
		scored(1, 1, item("S7", "open")),
		scored(3, 1, item("S7", "done")),
	}}
	equal(t, EffectiveScores(ix), map[string]int{"S1": 11, "S2": 33, "S3": 33, "S4": 33, "S5": 22, "S6": 22, "S7": 31})
}

func TestBlockedBy_ParentSlivers_Listed(t *testing.T) {
	ix := &model.Index{Items: []model.Item{
		item("D", "open"),
		item("P", "started", "D", "Gone"),
		sliver("S1", "open", "P"),
		item("X", "open"),
		sliver("S2", "done", "P"),
		sliver("S3", "review", "P"),
		sliver("S4", "open", "Q"),
	}}
	p := &ix.Items[1]
	known := NewLookup(ix)
	equal(t, OpenSlivers(ix, p, set("done")), []string{"S1", "S3"})
	// Unsatisfied dependencies in declared order (a missing one never
	// satisfies), then open slivers in index order; settled defaults to the
	// satisfying statuses.
	equal(t, BlockedBy(ix, known, p, set("done"), nil), []string{"D", "Gone", "S1", "S3"})
	equal(t, BlockedBy(ix, known, p, set("done"), set("done", "review")), []string{"D", "Gone", "S1"})
}

func TestBlockedBy_SatisfiedDependencyDropped(t *testing.T) {
	ix := &model.Index{Items: []model.Item{item("D", "done"), item("P", "open", "D")}}
	equal(t, BlockedBy(ix, NewLookup(ix), &ix.Items[1], set("done"), nil), []string{})
}

// The lookup keeps the first item of a duplicate id, so the later done D does
// not satisfy P.
func TestBlockedBy_DuplicateID_FirstItemAnswers(t *testing.T) {
	ix := &model.Index{Items: []model.Item{item("D", "open"), item("D", "done"), item("P", "open", "D")}}
	equal(t, BlockedBy(ix, NewLookup(ix), &ix.Items[2], set("done"), nil), []string{"D"})
}

// With the lookup and the status sets built beforehand, BlockedBy allocates the
// same on a 10-item index as on a 1000-item index, so it builds no id map.
func TestBlockedBy_BuiltLookup_AllocsIndependentOfIndexSize(t *testing.T) {
	allocs := func(n int) float64 {
		items := []model.Item{item("D", "open"), item("P", "open", "D")}
		for i := 2; i < n; i++ {
			items = append(items, item(fmt.Sprintf("X%d", i), "open"))
		}
		ix := &model.Index{Items: items}
		known, satisfying := NewLookup(ix), set("done")
		p := &ix.Items[1]
		var got []string
		allocs := testing.AllocsPerRun(100, func() {
			got = BlockedBy(ix, known, p, satisfying, nil)
		})
		equal(t, got, []string{"D"})
		return allocs
	}
	equal(t, allocs(1000), allocs(10))
}

func TestPending_UsesConfigStatuses(t *testing.T) {
	ix := &model.Index{Items: []model.Item{
		item("D", "review"),
		item("P", "open", "D"),
		sliver("S", "review", "P"),
	}}
	p := &ix.Items[1]
	known := NewLookup(ix)
	cfg := config.New()
	equal(t, Pending(ix, known, p, cfg), []string{"D", "S"})
	cfg.SatisfiesDependencies = []string{"done", "review"}
	equal(t, Pending(ix, known, p, cfg), []string{"S"})
	cfg.ImplementFinish = "handoff"
	equal(t, Pending(ix, known, p, cfg), []string{})
}

func TestDangling_ItemOrder(t *testing.T) {
	ix := &model.Index{Items: []model.Item{item("A", "open", "Z", "B"), item("B", "open", "Y")}}
	equal(t, Dangling(ix), [][2]string{{"A", "Z"}, {"B", "Y"}})
}

func TestCycles_ClosingPaths(t *testing.T) {
	ix := &model.Index{Items: []model.Item{
		item("A", "open", "B"),
		item("B", "open", "C"),
		item("C", "open", "A", "C", "Z"),
		item("D", "open", "D"),
		item("E", "open", "A"),
	}}
	equal(t, Cycles(ix), [][]string{{"A", "B", "C", "A"}, {"C", "C"}, {"D", "D"}})
}

func TestCycles_SameCycleOnce(t *testing.T) {
	ix := &model.Index{Items: []model.Item{item("X", "open", "Y"), item("Y", "open", "X", "X")}}
	equal(t, Cycles(ix), [][]string{{"X", "Y", "X"}})
}

func TestPath_Shortest(t *testing.T) {
	ix := &model.Index{Items: []model.Item{
		item("A", "open", "E", "B"),
		item("B", "open", "D"),
		item("D", "open"),
		item("E", "open", "F"),
		item("F", "open", "D"),
	}}
	equal(t, Path(ix, "A", "D"), []string{"A", "B", "D"})
	equal(t, Path(ix, "A", "F"), []string{"A", "E", "F"})
	equal(t, Path(ix, "D", "A"), []string(nil))
	equal(t, Path(ix, "Q", "Q"), []string{"Q"})
}

func TestDependents_ReverseEdges(t *testing.T) {
	ix := &model.Index{Items: []model.Item{item("A", "open", "B", "Z"), item("B", "open"), item("C", "open", "B")}}
	equal(t, Dependents(ix), map[string][]string{"A": {}, "B": {"A", "C"}, "C": {}})
}

func TestMermaid_Diagram(t *testing.T) {
	a := item("A", "open", "B")
	a.ShortTitle = jsonio.String(`Alpha "q"`)
	b := item("B", "open")
	b.Title = "Beta\nline"
	ix := &model.Index{Items: []model.Item{a, b, item("C", "open", "D"), item("D", "open", "Z"), item("E", "open")}}
	equal(t, Mermaid(ix, nil), "graph TD\n  A[\"A Alpha 'q'\"]\n  B[\"B Beta line\"]\n  C[\"C Title C\"]\n  D[\"D Title D\"]\n  A --> B\n  C --> D")
	focus := "A"
	equal(t, Mermaid(ix, &focus), "graph TD\n  A[\"A Alpha 'q'\"]\n  B[\"B Beta line\"]\n  A --> B")
	focus = "E"
	equal(t, Mermaid(ix, &focus), "graph TD\n  %% no dependencies")
}

func TestWaveConflicts_LaterDependencyInSameTarget(t *testing.T) {
	ix := &model.Index{Items: []model.Item{
		waved(1, "r1", item("A", "open", "B", "C", "D", "E", "F", "Z")),
		waved(2, "r1", item("B", "open")),
		waved(1, "r1", item("C", "open")),
		waved(3, "r2", item("D", "open")),
		waved(3, "r1", item("E", "done")),
		item("F", "open"),
		waved(1, "r1", item("G", "done", "B")),
		waved(1, "r1", item("H", "open", "B")),
	}}
	got := WaveConflicts(ix, config.New())
	equal(t, got, []WaveConflict{{ID: "A", Wave: 1, DependsOn: "B", DependsWave: 2}, {ID: "H", Wave: 1, DependsOn: "B", DependsWave: 2}})
	b, err := jsonio.EncodeCompact(got[0].ToDict())
	if err != nil {
		t.Fatal(err)
	}
	equal(t, string(b), `{"id":"A","wave":1,"depends_on":"B","depends_wave":2}`+"\n")
}
