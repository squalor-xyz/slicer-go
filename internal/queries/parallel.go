package queries

import (
	"maps"

	"github.com/squalor-xyz/slicer-go/internal/graph"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// Placed is one item of a parallel plan and why it is not in an earlier set:
// "", "after: ID", "shares: ID PATH", "width" or "no_files".
type Placed struct {
	Item   *model.Item
	Reason string
}

// ParallelPlan is next's pool split into sets whose items can run at once.
// Waves are those sets, not the owner's planned waves, which only show up in
// WaveConflicts.
type ParallelPlan struct {
	Width    int
	Waves    [][]Placed
	InFlight []*model.Item
	Unplaced []Placed
	Skips
	WaveConflicts []graph.WaveConflict
}

// PlanParallel splits next's pool, blocked items included, into sets of up to
// width items (Python queries.plan_parallel). In ranked order, an item joins
// the first set where its dependencies are in earlier sets or in flight and
// its counted files overlap no item of the set. Started items are in flight:
// in no set, with their files held out of the first. An item whose files
// section names no path is unplaced. Blocked lists what no set took, with the
// dependencies no set took either; a blocked item the pool dropped (capped,
// unspecified or in work elsewhere) keeps every dependency it waits on. o
// carries next's filters; its Review and Queue must be unset.
func PlanParallel(st *store.State, width int, o Options) (*ParallelPlan, error) {
	if width < 1 {
		return nil, usage("plan-parallel --width must be an integer >= 1")
	}
	cfg := st.Config
	if err := RequireFilesSection(cfg, "plan-parallel"); err != nil {
		return nil, err
	}
	topLevel, err := TopLevel(st.Root)
	if err != nil {
		return nil, err
	}
	pool, sk, err := rankedPool(st, o, true, "", false)
	if err != nil {
		return nil, err
	}
	plan := &ParallelPlan{Width: width, Waves: [][]Placed{}, InFlight: []*model.Item{}, Unplaced: []Placed{},
		WaveConflicts: graph.WaveConflicts(st.Index, cfg)}

	// waveOf is the set each item is in, 0 for work in flight.
	waveOf := map[string]int{}
	flight := map[string]string{} // path -> the item in flight that names it
	for n := range st.Index.Items {
		it := &st.Index.Items[n]
		if cfg.StartedStatus == "" || it.Status != cfg.StartedStatus {
			continue
		}
		plan.InFlight = append(plan.InFlight, it)
		waveOf[it.ID] = 0
		named, err := ItemPaths(st, it.ID, topLevel)
		if err != nil {
			return nil, err
		}
		for _, p := range CountedPaths(cfg, named) {
			if _, ok := flight[p]; !ok {
				flight[p] = it.ID
			}
		}
	}

	counted := map[string][]string{}
	var remaining []*model.Item
	for _, it := range pool {
		if _, ok := waveOf[it.ID]; ok {
			continue
		}
		named, err := ItemPaths(st, it.ID, topLevel)
		if err != nil {
			return nil, err
		}
		if len(named) == 0 {
			plan.Unplaced = append(plan.Unplaced, Placed{Item: it, Reason: "no_files"})
			continue
		}
		counted[it.ID] = CountedPaths(cfg, named)
		remaining = append(remaining, it)
	}

	heldBack := map[string]string{}
	known := graph.NewLookup(st.Index)
	for first := true; len(remaining) > 0; first = false {
		taken := map[string]string{}
		if first {
			taken = maps.Clone(flight)
		}
		var placed, later []*model.Item
		for _, it := range remaining {
			reason := ""
			for _, dep := range graph.Pending(st.Index, known, it, cfg) {
				if _, ok := waveOf[dep]; !ok {
					reason = "after: " + dep
					break
				}
			}
			if reason == "" {
				for _, p := range counted[it.ID] {
					if holder, ok := taken[p]; ok {
						reason = "shares: " + holder + " " + p
						break
					}
				}
			}
			if reason == "" && len(placed) >= width {
				reason = "width"
			}
			if reason != "" {
				heldBack[it.ID] = reason
				later = append(later, it)
				continue
			}
			placed = append(placed, it)
			for _, p := range counted[it.ID] {
				taken[p] = it.ID
			}
		}
		if len(placed) == 0 {
			// Work in flight alone may have emptied the first pass.
			if first && len(flight) > 0 {
				continue
			}
			break
		}
		set := make([]Placed, 0, len(placed))
		for _, it := range placed {
			reason := heldBack[it.ID]
			if reason == "" {
				for _, dep := range it.DependsOn {
					if n, ok := waveOf[dep]; ok && n == 0 {
						reason = "after: " + dep
						break
					}
				}
			}
			set = append(set, Placed{Item: it, Reason: reason})
		}
		plan.Waves = append(plan.Waves, set)
		for _, it := range placed {
			waveOf[it.ID] = len(plan.Waves)
		}
		remaining = later
	}

	left := map[string]bool{}
	for _, it := range remaining {
		left[it.ID] = true
	}
	settled := map[string]bool{}
	for _, u := range plan.Unplaced {
		settled[u.Item.ID] = true
	}
	for id := range waveOf {
		settled[id] = true
	}
	blocked := []Blocked{}
	for _, b := range sk.Blocked {
		if settled[b.ID] {
			continue
		}
		waiting := b.WaitingOn
		if left[b.ID] {
			waiting = []string{}
			for _, dep := range b.WaitingOn {
				if _, ok := waveOf[dep]; !ok {
					waiting = append(waiting, dep)
				}
			}
		}
		blocked = append(blocked, Blocked{ID: b.ID, WaitingOn: waiting})
	}
	sk.Blocked = blocked
	plan.Skips = sk
	return plan, nil
}
