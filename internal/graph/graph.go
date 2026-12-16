package graph

import (
	"slices"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/config"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
)

// Lookup maps each id to its first item, as Python Index.get answers for a
// duplicate id. Its pointers point into the index it was built from.
type Lookup map[string]*model.Item

// NewLookup builds the Lookup of ix. A caller that loops over items builds it
// once and passes it to BlockedBy and Pending; nothing stores it.
func NewLookup(ix *model.Index) Lookup {
	out := Lookup{}
	for n := range ix.Items {
		if _, ok := out[ix.Items[n].ID]; !ok {
			out[ix.Items[n].ID] = &ix.Items[n]
		}
	}
	return out
}

// knownEdges returns the ids in first-appearance order and, for each id, its
// dependencies that are in the index. A later duplicate id replaces an
// earlier one's edges but keeps the first one's position, as Python's dict
// comprehension does.
func knownEdges(ix *model.Index) ([]string, map[string][]string) {
	known := NewLookup(ix)
	order := []string{}
	edges := map[string][]string{}
	for _, it := range ix.Items {
		if _, ok := edges[it.ID]; !ok {
			order = append(order, it.ID)
		}
		deps := []string{}
		for _, d := range it.DependsOn {
			if known[d] != nil {
				deps = append(deps, d)
			}
		}
		edges[it.ID] = deps
	}
	return order, edges
}

// Reaches reports whether from depends on to, directly or through other
// items. It follows depends_on edges to known items and is safe on cycles.
func Reaches(ix *model.Index, from, to string) bool {
	_, edges := knownEdges(ix)
	seen := map[string]bool{from: true}
	stack := []string{from}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, d := range edges[cur] {
			if d == to {
				return true
			}
			if !seen[d] {
				seen[d] = true
				stack = append(stack, d)
			}
		}
	}
	return false
}

// Dangling returns (item, missing dependency) pairs, in item order.
func Dangling(ix *model.Index) [][2]string {
	known := NewLookup(ix)
	out := [][2]string{}
	for _, it := range ix.Items {
		for _, d := range it.DependsOn {
			if known[d] == nil {
				out = append(out, [2]string{it.ID, d})
			}
		}
	}
	return out
}

// Cycles returns every dependency cycle, each as the path that closes it. The
// depth-first search is iterative, so a long chain cannot exhaust the stack.
func Cycles(ix *model.Index) [][]string {
	order, edges := knownEdges(ix)
	type frame struct {
		node string
		i    int
	}
	found := [][]string{}
	seen := map[string]bool{}
	for _, start := range order {
		if seen[start] {
			continue
		}
		stack := []frame{{start, 0}}
		path := []string{start}
		onPath := map[string]bool{start: true}
		for len(stack) > 0 {
			top := &stack[len(stack)-1]
			node := top.node
			if top.i < len(edges[node]) {
				nxt := edges[node][top.i]
				top.i++
				if onPath[nxt] {
					cycle := append(slices.Clone(path[slices.Index(path, nxt):]), nxt)
					if !slices.ContainsFunc(found, func(c []string) bool { return slices.Equal(c, cycle) }) {
						found = append(found, cycle)
					}
				} else if !seen[nxt] {
					stack = append(stack, frame{nxt, 0})
					path = append(path, nxt)
					onPath[nxt] = true
				}
			} else {
				stack = stack[:len(stack)-1]
				seen[node] = true
				delete(onPath, path[len(path)-1])
				path = path[:len(path)-1]
			}
		}
	}
	return found
}

// Path returns the dependency path from start to goal, both ends included,
// or nil. It is breadth-first over known edges, so the path is a shortest
// one. A new edge X -> Y closes a cycle exactly when Path(Y, X) is not nil.
func Path(ix *model.Index, start, goal string) []string {
	_, edges := knownEdges(ix)
	parent := map[string]string{}
	visited := map[string]bool{start: true}
	queue := []string{start}
	for len(queue) > 0 {
		node := queue[0]
		queue = queue[1:]
		if node == goal {
			out := []string{node}
			for out[len(out)-1] != start {
				out = append(out, parent[out[len(out)-1]])
			}
			slices.Reverse(out)
			return out
		}
		for _, nxt := range edges[node] {
			if !visited[nxt] {
				visited[nxt] = true
				parent[nxt] = node
				queue = append(queue, nxt)
			}
		}
	}
	return nil
}

// OpenSlivers returns the ids of the item's slivers still short of a settled
// status, in index order.
func OpenSlivers(ix *model.Index, it *model.Item, settled map[string]bool) []string {
	out := []string{}
	for _, other := range ix.Items {
		if other.Parent == it.ID && !settled[other.Status] {
			out = append(out, other.ID)
		}
	}
	return out
}

// BlockedBy returns what it waits on: unsatisfied dependencies in declared
// order, then open slivers. A dependency that is not in the index is never
// satisfied. A sliver is not written into depends_on; it holds its parent
// here, in index order, until it reaches a settled status. A nil settled
// means satisfying. known must be NewLookup of the same ix: BlockedBy builds
// no lookup itself, and ix is read for the open slivers.
func BlockedBy(ix *model.Index, known Lookup, it *model.Item, satisfying, settled map[string]bool) []string {
	out := []string{}
	for _, d := range it.DependsOn {
		if other := known[d]; other == nil || !satisfying[other.Status] {
			out = append(out, d)
		}
	}
	if settled == nil {
		settled = satisfying
	}
	return append(out, OpenSlivers(ix, it, settled)...)
}

// Pending is BlockedBy with the project's own satisfying and settled
// statuses. known is as for BlockedBy.
func Pending(ix *model.Index, known Lookup, it *model.Item, cfg *config.Config) []string {
	return BlockedBy(ix, known, it, cfg.SatisfyingStatuses(), cfg.SettledStatuses())
}

// Dependents returns, for each id, the ids that declare it as a dependency:
// if X depends on Y, then X is a dependent of Y.
func Dependents(ix *model.Index) map[string][]string {
	rev := map[string][]string{}
	for _, it := range ix.Items {
		rev[it.ID] = []string{}
	}
	for _, it := range ix.Items {
		for _, d := range it.DependsOn {
			if deps, ok := rev[d]; ok {
				rev[d] = append(deps, it.ID)
			}
		}
	}
	return rev
}

// Mermaid returns a `graph TD` diagram of the dependency edges, dependent ->
// dependency. With focus, only edges touching that id are drawn. A node's
// label is its id and display title, with double quotes turned into single
// quotes and newlines into spaces.
func Mermaid(ix *model.Index, focus *string) string {
	known := NewLookup(ix)
	var edges [][2]string
	for _, it := range ix.Items {
		for _, d := range it.DependsOn {
			if known[d] != nil && (focus == nil || *focus == it.ID || *focus == d) {
				edges = append(edges, [2]string{it.ID, d})
			}
		}
	}
	if len(edges) == 0 {
		return "graph TD\n  %% no dependencies"
	}
	nodes := map[string]bool{}
	for _, e := range edges {
		nodes[e[0]], nodes[e[1]] = true, true
	}
	lines := []string{"graph TD"}
	for _, it := range ix.Items {
		if nodes[it.ID] {
			label := strings.ReplaceAll(strings.ReplaceAll(it.DisplayTitle(), `"`, "'"), "\n", " ")
			lines = append(lines, "  "+it.ID+`["`+it.ID+" "+label+`"]`)
		}
	}
	for _, e := range edges {
		lines = append(lines, "  "+e[0]+" --> "+e[1])
	}
	return strings.Join(lines, "\n")
}

// EffectiveScores returns each item's priority once it inherits from what
// depends on it: if X depends on Y, Y's effective score is at least X's,
// transitively. The base score is importance*10 + urgency; a later duplicate
// id replaces an earlier one's. The edges relax in item then declared order
// until a pass changes nothing, so a cycle equalises to its maximum instead
// of looping forever.
func EffectiveScores(ix *model.Index) map[string]int {
	eff := map[string]int{}
	for _, it := range ix.Items {
		eff[it.ID] = it.Importance*10 + it.Urgency
	}
	var edges [][2]string
	for _, it := range ix.Items {
		for _, d := range it.DependsOn {
			if _, ok := eff[d]; ok {
				edges = append(edges, [2]string{it.ID, d})
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for _, e := range edges {
			if eff[e[0]] > eff[e[1]] {
				eff[e[1]] = eff[e[0]]
				changed = true
			}
		}
	}
	return eff
}

// WaveConflict is one item planned in an earlier wave than a dependency in
// the same release target that is still to do.
type WaveConflict struct {
	ID          string
	Wave        int
	DependsOn   string
	DependsWave int
}

// ToDict returns {id, wave, depends_on, depends_wave}, in Python's order.
func (w WaveConflict) ToDict() jsonio.Object {
	return jsonio.Object{
		{Key: "id", Value: jsonio.String(w.ID)},
		{Key: "wave", Value: jsonio.Int(w.Wave)},
		{Key: "depends_on", Value: jsonio.String(w.DependsOn)},
		{Key: "depends_wave", Value: jsonio.Int(w.DependsWave)},
	}
}

// WaveConflicts returns one row per such edge, in queue order. A dependency
// in another release target is not compared. An item or dependency with no
// wave, or already finished, conflicts with nothing. Waves are the owner's
// labels, so a conflict is reported, never resolved.
func WaveConflicts(ix *model.Index, cfg *config.Config) []WaveConflict {
	finished := cfg.FinishedStatuses()
	known := NewLookup(ix)
	out := []WaveConflict{}
	for _, it := range ix.Items {
		if it.Wave == nil || finished[it.Status] {
			continue
		}
		for _, d := range it.DependsOn {
			other := known[d]
			if other == nil || other.Wave == nil || finished[other.Status] || other.PassKey != it.PassKey {
				continue
			}
			if *other.Wave > *it.Wave {
				out = append(out, WaveConflict{ID: it.ID, Wave: *it.Wave, DependsOn: other.ID, DependsWave: *other.Wave})
			}
		}
	}
	return out
}
