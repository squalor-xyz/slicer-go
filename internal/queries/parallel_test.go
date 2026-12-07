package queries

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/graph"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

const parallelConfig = `{"files_section": "Files", "required_sections": []}` + "\n"

// filesSlice is a slice whose files section backticks names.
func filesSlice(id string, names ...string) model.Slice {
	body := ""
	for _, n := range names {
		body += "- `" + n + "`\n"
	}
	return model.Slice{ID: id, Sections: []model.Section{{Heading: "Files", Body: body}}}
}

// parallelItem is item at priority 2,2 with dependencies deps.
func parallelItem(id string, deps ...string) model.Item {
	it := item(id, 2, 2)
	it.DependsOn = deps
	return it
}

func plan(t *testing.T, st *store.State, width int, o Options) *ParallelPlan {
	t.Helper()
	res, err := PlanParallel(st, width, o)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// rows renders each row as "ID" or "ID reason".
func rows(placed []Placed) []string {
	out := []string{}
	for _, p := range placed {
		out = append(out, strings.TrimSpace(p.Item.ID+" "+p.Reason))
	}
	return out
}

func sets(res *ParallelPlan) [][]string {
	out := [][]string{}
	for _, w := range res.Waves {
		out = append(out, rows(w))
	}
	return out
}

func equal(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %q; want %q", what, got, want)
	}
}

// Two ready items whose files sections name the same path land in different
// sets, in ranked order; an overlap_ignore path does not split them.
func TestPlanParallel_FilesOverlap_SplitsSets(t *testing.T) {
	items := []model.Item{item("S01", 1, 1), item("S02", 3, 3)}
	slices := []model.Slice{
		filesSlice("S01", "src/a.go", "docs/y.md", "docs/x.md"),
		filesSlice("S02", "docs/x.md", "docs/y.md"),
	}
	st := project(t, parallelConfig, nil, items, slices...)
	res := plan(t, st, 4, Options{})
	// S02 ranks first; the reason names the first shared path in S01's order.
	equal(t, "sets", sets(res), [][]string{{"S02"}, {"S01 shares: S02 docs/y.md"}})

	ignoring := `{"files_section": "Files", "required_sections": [], "overlap_ignore": ["docs/x.md", "docs/y.md"]}` + "\n"
	st = project(t, ignoring, nil, items, slices...)
	equal(t, "sets with overlap_ignore", sets(plan(t, st, 4, Options{})), [][]string{{"S02", "S01"}})
}

// A file name with no slash is a path when the project root holds it.
func TestPlanParallel_TopLevelName_Splits(t *testing.T) {
	st := project(t, parallelConfig, nil, []model.Item{parallelItem("S01"), parallelItem("S02")},
		filesSlice("S01", "CHANGELOG.md"), filesSlice("S02", "CHANGELOG.md"))
	if err := os.WriteFile(filepath.Join(st.Root, "CHANGELOG.md"), nil, 0o666); err != nil {
		t.Fatal(err)
	}
	equal(t, "sets", sets(plan(t, st, 4, Options{})), [][]string{{"S01"}, {"S02 shares: S01 CHANGELOG.md"}})

	// The same holds for the paths of work in flight.
	st.Index.Items[0].Status = "started"
	equal(t, "sets beside work in flight", sets(plan(t, st, 4, Options{})),
		[][]string{{"S02 shares: S01 CHANGELOG.md"}})
}

// As in Python, overlapping items of one planned wave are split into two sets
// and are no conflict; the reported conflict is an item planned in an earlier
// wave than its dependency.
func TestPlanParallel_WaveConflict_Reported(t *testing.T) {
	one, two := 1, 2
	a, b := parallelItem("S01"), parallelItem("S02")
	a.Wave, b.Wave = &one, &one
	st := project(t, parallelConfig, nil, []model.Item{a, b},
		filesSlice("S01", "src/x.go"), filesSlice("S02", "src/x.go"))
	res := plan(t, st, 4, Options{})
	equal(t, "sets", sets(res), [][]string{{"S01"}, {"S02 shares: S01 src/x.go"}})
	if len(res.WaveConflicts) != 0 {
		t.Errorf("WaveConflicts = %v; want none for one planned wave", res.WaveConflicts)
	}

	ahead, behind := parallelItem("S01", "S02"), parallelItem("S02")
	ahead.Wave, behind.Wave = &one, &two
	st = project(t, parallelConfig, nil, []model.Item{ahead, behind},
		filesSlice("S01", "src/a.go"), filesSlice("S02", "src/b.go"))
	want := []graph.WaveConflict{{ID: "S01", Wave: 1, DependsOn: "S02", DependsWave: 2}}
	if got := plan(t, st, 4, Options{}).WaveConflicts; !reflect.DeepEqual(got, want) {
		t.Errorf("WaveConflicts = %v; want %v", got, want)
	}
}

// A dependent goes to a set after its dependency's; a done dependency holds
// nothing back.
func TestPlanParallel_Dependency_LaterSet(t *testing.T) {
	done := parallelItem("S03")
	done.Status = "done"
	st := project(t, parallelConfig, nil,
		[]model.Item{parallelItem("S01", "S02"), parallelItem("S02", "S03"), done},
		filesSlice("S01", "src/a.go"), filesSlice("S02", "src/b.go"))
	res := plan(t, st, 4, Options{})
	equal(t, "sets", sets(res), [][]string{{"S02"}, {"S01 after: S02"}})
	if len(res.Blocked) != 0 {
		t.Errorf("Blocked = %v; want none for a placed dependent", res.Blocked)
	}
}

// width caps each set; a row's reason is that of the latest pass that held it
// back; a width below one is code usage.
func TestPlanParallel_Width_CapsEachSet(t *testing.T) {
	st := project(t, parallelConfig, nil,
		[]model.Item{parallelItem("S01"), parallelItem("S02"), parallelItem("S03")},
		filesSlice("S01", "src/a.go"), filesSlice("S02", "src/b.go"), filesSlice("S03", "src/b.go"))
	res := plan(t, st, 1, Options{})
	equal(t, "sets", sets(res), [][]string{{"S01"}, {"S02 width"}, {"S03 shares: S02 src/b.go"}})
	if res.Width != 1 {
		t.Errorf("Width = %d; want 1", res.Width)
	}

	_, err := PlanParallel(st, 0, Options{})
	se, ok := err.(*serr.SlicerError)
	if !ok || se.Code != "usage" || se.Message != "plan-parallel --width must be an integer >= 1" {
		t.Errorf("width 0 = %v; want the usage error", err)
	}
}

// A started item is in flight, not in a set. Its paths hold others out of the
// first set, and its dependents may run in the first set.
func TestPlanParallel_InFlight_HoldsItsPaths(t *testing.T) {
	flying := parallelItem("S01")
	flying.Status = "started"
	st := project(t, parallelConfig, nil,
		[]model.Item{flying, parallelItem("S02"), parallelItem("S03", "S01")},
		filesSlice("S01", "src/a.go"), filesSlice("S02", "src/a.go"), filesSlice("S03", "src/c.go"))
	res := plan(t, st, 4, Options{})
	equal(t, "in flight", ids(res.InFlight), []string{"S01"})
	equal(t, "sets", sets(res), [][]string{{"S03 after: S01"}, {"S02 shares: S01 src/a.go"}})
	if len(res.Blocked) != 0 {
		t.Errorf("Blocked = %v; want none", res.Blocked)
	}
}

// When every candidate shares a path with work in flight, the first set holds
// them, each naming the first item in flight with that path.
func TestPlanParallel_AllClashWithInFlight_FirstSetHoldsThem(t *testing.T) {
	flying, also := parallelItem("S01"), parallelItem("S02")
	flying.Status, also.Status = "started", "started"
	st := project(t, parallelConfig, nil, []model.Item{flying, also, parallelItem("S03")},
		filesSlice("S01", "src/a.go"), filesSlice("S02", "src/a.go"), filesSlice("S03", "src/a.go"))
	equal(t, "sets", sets(plan(t, st, 4, Options{})), [][]string{{"S03 shares: S01 src/a.go"}})
}

// An item that names no path is unplaced; what waits on it, or on work outside
// the pool, is blocked on the dependencies no set took.
func TestPlanParallel_UnplacedAndBlocked(t *testing.T) {
	parked := parallelItem("S05")
	parked.Status = "parked"
	st := project(t, parallelConfig, nil, []model.Item{
		parallelItem("S01"),
		parallelItem("S02", "S01"),
		parallelItem("S03", "S02"),
		parallelItem("S04", "S01", "S05"),
		parked,
		parallelItem("S06", "S05"),
	},
		filesSlice("S01", "src/a.go"), filesSlice("S03", "src/c.go"), filesSlice("S04", "src/d.go"),
		filesSlice("S06"))
	res := plan(t, st, 4, Options{})
	equal(t, "sets", sets(res), [][]string{{"S01"}})
	equal(t, "unplaced", rows(res.Unplaced), []string{"S02 no_files", "S06 no_files"})
	want := []Blocked{{ID: "S03", WaitingOn: []string{"S02"}}, {ID: "S04", WaitingOn: []string{"S05"}}}
	if !reflect.DeepEqual(res.Blocked, want) {
		t.Errorf("Blocked = %v; want %v", res.Blocked, want)
	}
}

// A blocked item the pool dropped, here one at the attempts cap, keeps every
// dependency it waits on, even one a set took.
func TestPlanParallel_DroppedBlocked_KeepsDependencies(t *testing.T) {
	capped := parallelItem("S02", "S01")
	capped.Attempts = 3
	st := project(t, parallelConfig, nil, []model.Item{parallelItem("S01"), capped},
		filesSlice("S01", "src/a.go"), filesSlice("S02", "src/b.go"))
	limit := 3
	res := plan(t, st, 4, Options{MaxAttempts: &limit})
	equal(t, "sets", sets(res), [][]string{{"S01"}})
	want := []Blocked{{ID: "S02", WaitingOn: []string{"S01"}}}
	if !reflect.DeepEqual(res.Blocked, want) {
		t.Errorf("Blocked = %v; want %v", res.Blocked, want)
	}
}

// The pool is next's: its filters narrow the candidates and its skips are
// reported. A filter does not narrow the work in flight.
func TestPlanParallel_PoolFiltersAndSkips(t *testing.T) {
	flying := parallelItem("S01")
	flying.Status = "started"
	kept, other, held := parallelItem("S02"), parallelItem("S03"), parallelItem("S04")
	kept.Trees, held.Trees = []string{"core"}, []string{"core"}
	held.Flags = []string{"needs-owner"}
	st := project(t, `{"files_section": "Files", "required_sections": [], "hold_flags": ["needs-owner"]}`+"\n", nil,
		[]model.Item{flying, kept, other, held},
		filesSlice("S01", "src/a.go"), filesSlice("S02", "src/b.go"), filesSlice("S03", "src/c.go"),
		filesSlice("S04", "src/d.go"))
	tree := "core"
	res := plan(t, st, 4, Options{Tree: &tree})
	equal(t, "in flight", ids(res.InFlight), []string{"S01"})
	equal(t, "sets", sets(res), [][]string{{"S02"}})
	if len(res.Held) != 1 || res.Held[0].ID != "S04" {
		t.Errorf("Held = %v; want S04", res.Held)
	}
}

// Without files_section there is nothing to split by: code usage.
func TestPlanParallel_NoFilesSection_Usage(t *testing.T) {
	st := project(t, "{}\n", nil, []model.Item{parallelItem("S01")})
	_, err := PlanParallel(st, 4, Options{})
	se, ok := err.(*serr.SlicerError)
	if !ok || se.Code != "usage" || !strings.HasPrefix(se.Message, "plan-parallel needs files_section") {
		t.Errorf("err = %v; want usage naming files_section", err)
	}
}
