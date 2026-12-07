package merge

import (
	"fmt"
	"slices"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/graph"
	"github.com/squalor-xyz/slicer-go/internal/ids"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/verify"
)

// What a merge without conflicts can still break. The messages are the Python
// driver's, which are not the ones `slicer check` prints.

// problem is one broken rule and the ids of the items to mark for it. An id
// allocation problem has none: no line of the merge is to blame for it.
type problem struct {
	text  string
	items []string
}

// newProblems returns, in the order they are reported, what merged breaks that
// none of the three versions already says.
func newProblems(sides [3]*model.Index, merged *model.Index) []problem {
	all := func(ix *model.Index) []problem {
		return append(itemProblems(ix), allocationProblems(ix)...)
	}
	known := map[string]bool{}
	for _, side := range sides {
		for _, p := range all(side) {
			known[p.text] = true
		}
	}
	return slices.DeleteFunc(all(merged), func(p problem) bool { return known[p.text] })
}

// shared groups the items by what name returns for them and returns the groups
// of two or more, in the order their names first appear. An empty name belongs
// to no group.
func shared(ix *model.Index, name func(*model.Item) string) (names []string, groups [][]string) {
	var order []string
	at := map[string][]string{}
	for n := range ix.Items {
		key := name(&ix.Items[n])
		if key == "" {
			continue
		}
		if _, ok := at[key]; !ok {
			order = append(order, key)
		}
		at[key] = append(at[key], ix.Items[n].ID)
	}
	for _, key := range order {
		if len(at[key]) > 1 {
			names, groups = append(names, key), append(groups, at[key])
		}
	}
	return names, groups
}

// itemProblems lists, in the order they are reported, ids and filing keys that
// two items share, references to records that are not there and dependency
// loops.
func itemProblems(ix *model.Index) []problem {
	var out []problem
	add := func(items []string, format string, args ...any) {
		out = append(out, problem{fmt.Sprintf(format, args...), items})
	}
	_, groups := shared(ix, func(i *model.Item) string { return pytext.Casefold(i.ID) })
	for _, group := range groups {
		add(group, "ids %s differ only in case", strings.Join(group, " and "))
	}
	keys, groups := shared(ix, func(i *model.Item) string { return i.Key })
	for n, group := range groups {
		add(group, "filing key %s is on %s", pytext.Repr(keys[n]), strings.Join(group, " and "))
	}
	for _, pair := range graph.Dangling(ix) {
		add([]string{pair[0]}, "%s depends on unknown id %s", pair[0], pair[1])
	}
	for _, item := range ix.Items {
		own := []string{item.ID}
		if item.DiscoveredFrom != "" && ix.Get(item.DiscoveredFrom) == nil {
			add(own, "%s was discovered from unknown id %s", item.ID, item.DiscoveredFrom)
		}
		if item.Parent != "" {
			switch parent := ix.Get(item.Parent); {
			case parent == nil:
				add(own, "%s was a sliver of unknown id %s", item.ID, item.Parent)
			case parent.Parent != "":
				add(own, "%s is a sliver of %s, which has a parent", item.ID, item.Parent)
			}
		}
		for _, cited := range item.Cites {
			if ix.Catalog.Get(cited) == nil {
				add(own, "%s cites unknown id %s", item.ID, cited)
			}
		}
	}
	for _, cycle := range graph.Cycles(ix) {
		add(cycle, "dependency cycle %s", strings.Join(cycle, " -> "))
	}
	return out
}

// allocationProblems lists, in the order they are reported, what would let an
// id be issued twice or name two records, and catalog records that contradict
// themselves.
func allocationProblems(ix *model.Index) []problem {
	var out []problem
	add := func(format string, args ...any) { out = append(out, problem{text: fmt.Sprintf(format, args...)}) }
	// counter reports a counter at or below the number of an id in use.
	counter := func(name string, next int, prefix string, used []string) {
		for _, id := range used {
			if n, ok := ids.ParseID(id, prefix); ok && n >= next {
				add("%s %d is at or below an id in use", name, next)
				return
			}
		}
	}
	itemIDs := make([]string, len(ix.Items))
	taken := map[string]bool{}
	for n, item := range ix.Items {
		itemIDs[n] = item.ID
		taken[pytext.Casefold(item.ID)] = true
	}
	counter("next_id", ix.NextID, ix.IDPrefix, itemIDs)

	catalog := &ix.Catalog
	if pytext.Casefold(catalog.IDPrefix) == pytext.Casefold(ix.IDPrefix) {
		add("catalog id prefix %s matches the item prefix", pytext.Repr(catalog.IDPrefix))
	}
	recordIDs := make([]string, len(catalog.Records))
	var folds []string
	same := map[string][]string{}
	for n, r := range catalog.Records {
		recordIDs[n] = r.ID
		fold := pytext.Casefold(r.ID)
		if _, ok := same[fold]; !ok {
			folds = append(folds, fold)
		}
		same[fold] = append(same[fold], r.ID)
		if taken[fold] {
			add("%s collides with an item id", r.ID)
		}
		if r.Successor != "" {
			switch next := catalog.Get(r.Successor); {
			case next == nil:
				add("%s successor unknown id %s", r.ID, r.Successor)
			case next.Kind != r.Kind:
				add("%s successor %s is a different kind", r.ID, r.Successor)
			}
		}
		blank := pytext.Strip(r.Reason) == ""
		if r.Status == "retired" && blank {
			add("%s is retired without a reason", r.ID)
		}
		if r.Status == "active" && !blank {
			add("%s is active and has a retire reason", r.ID)
		}
	}
	for _, fold := range folds {
		if len(same[fold]) > 1 {
			add("catalog ids %s are not unique", strings.Join(same[fold], " and "))
		}
	}
	for _, cycle := range verify.SuccessorCycles(catalog.Records) {
		add("successor cycle %s", strings.Join(cycle, " -> "))
	}
	counter("catalog next_id", catalog.NextID, catalog.IDPrefix, recordIDs)
	return out
}
