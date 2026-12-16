package queries

import (
	"cmp"
	"math"
	"slices"

	"github.com/squalor-xyz/slicer-go/internal/config"
	"github.com/squalor-xyz/slicer-go/internal/graph"
	"github.com/squalor-xyz/slicer-go/internal/model"
)

// The ranking `next`, `list` and the TUI share (Python graph.ranked_order and
// its helpers).

// Tier is the group RankedOrder files an item under: 0 in work, 1 open, 2
// blocked or any other status, 3 parked.
func Tier(ix *model.Index, known graph.Lookup, cfg *config.Config, it *model.Item) int {
	switch {
	case cfg.ParkedStatus != "" && it.Status == cfg.ParkedStatus:
		return 3
	case len(graph.Pending(ix, known, it, cfg)) > 0:
		return 2
	case cfg.InWork()[it.Status]:
		return 0
	case it.Status == cfg.OpenStatus:
		return 1
	}
	return 2
}

// PassRank is where RankedOrder files an item's release target: its
// declared position, one past the last for a target nobody declared, -1 for
// none. With no declared targets every item shares rank 0.
func PassRank(ix *model.Index, it *model.Item) int {
	if len(ix.Passes) == 0 {
		return 0
	}
	if it.PassKey == "" {
		return -1
	}
	for at, p := range ix.Passes {
		if p.Key == it.PassKey {
			return at
		}
	}
	return len(ix.Passes)
}

// WaveRank is where RankedOrder files an item's planned wave inside its
// release target: the wave, or after every numbered wave when it has none.
// Waves count only for an item whose release target is declared; every
// other item shares rank 0.
func WaveRank(ix *model.Index, it *model.Item) int {
	if len(ix.Passes) == 0 || it.PassKey == "" || !declared(ix, it.PassKey) {
		return 0
	}
	if it.Wave == nil {
		return math.MaxInt
	}
	return *it.Wave
}

func declared(ix *model.Index, key string) bool {
	for _, p := range ix.Passes {
		if p.Key == key {
			return true
		}
	}
	return false
}

// RankedOrder groups items by Tier without losing score inheritance or
// manual ties. Each group runs by descending effective score. With byPass,
// declared release-target order precedes score within a group, and inside
// one target the planned wave order (numbered waves, then none) precedes
// score; rows with no target merge in by score; undeclared targets follow
// declared ones. Ascending reverses groups, targets, waves and scores. Ties
// keep stored queue order.
func RankedOrder(ix *model.Index, cfg *config.Config, items []*model.Item, descending, byPass bool) []*model.Item {
	eff := graph.EffectiveScores(ix)
	place := map[string]int{}
	for n, it := range ix.Items {
		place[it.ID] = n
	}
	passes := map[string]int{}
	if byPass {
		for n, p := range ix.Passes {
			passes[p.Key] = n
		}
	}
	sign := 1
	if !descending {
		sign = -1
	}
	scoreKey := func(it *model.Item) []int { return []int{-sign * eff[it.ID], place[it.ID]} }
	scoreCmp := func(a, b *model.Item) int { return cmpKeys(scoreKey(a), scoreKey(b)) }
	namedKey := func(it *model.Item) []int {
		rank, ok := passes[it.PassKey]
		if !ok {
			rank = len(passes)
		}
		return append([]int{sign * rank, sign * WaveRank(ix, it)}, scoreKey(it)...)
	}
	tiers := map[*model.Item]int{}
	var groups []int
	known := graph.NewLookup(ix)
	for _, it := range items {
		t := Tier(ix, known, cfg, it)
		tiers[it] = t
		if !slices.Contains(groups, t) {
			groups = append(groups, t)
		}
	}
	slices.Sort(groups)
	if !descending {
		slices.Reverse(groups)
	}
	out := []*model.Item{}
	for _, group := range groups {
		var rows, named, empty []*model.Item
		for _, it := range items {
			if tiers[it] == group {
				rows = append(rows, it)
			}
		}
		if len(passes) == 0 {
			slices.SortStableFunc(rows, scoreCmp)
			out = append(out, rows...)
			continue
		}
		for _, it := range rows {
			if it.PassKey != "" {
				named = append(named, it)
			} else {
				empty = append(empty, it)
			}
		}
		slices.SortStableFunc(named, func(a, b *model.Item) int { return cmpKeys(namedKey(a), namedKey(b)) })
		slices.SortStableFunc(empty, scoreCmp)
		// Merge against the next named row, keeping declared target order
		// even when its scores rise. Queue position decides equal scores.
		at := 0
		for _, it := range named {
			for at < len(empty) && scoreCmp(empty[at], it) < 0 {
				out = append(out, empty[at])
				at++
			}
			out = append(out, it)
		}
		out = append(out, empty[at:]...)
	}
	return out
}

// cmpKeys compares two keys element by element, as Python compares tuples.
func cmpKeys(a, b []int) int {
	for n := range min(len(a), len(b)) {
		if c := cmp.Compare(a[n], b[n]); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(a), len(b))
}
