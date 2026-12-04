// Package graph ports Python slicer/graph.py: dependency edges between
// items, except the ranking (ranked_order, tier, pass_rank and wave_rank),
// which belongs to internal/queries.
//
// Cycles, Path, Dependents and Mermaid count only edges to ids in the index;
// Dangling reports the others. A duplicate id resolves to its first item, as
// Python Index.get does. Cycles and Path are
// iterative, so a pathological chain reports a cycle instead of exhausting
// the stack.
//
// BlockedBy lists unsatisfied dependencies in declared order, then the
// item's slivers short of a settled status in index order. Pending applies
// the config's SatisfyingStatuses and SettledStatuses.
//
// EffectiveScores pushes each dependent's score (importance*10 + urgency) to
// its dependencies by relaxing the edges in item order until nothing
// changes, so a cycle equalises to its maximum. WaveConflicts reports
// unfinished items planned in an earlier wave than an unfinished dependency
// in the same release target.
//
// The package is read-only: it never changes the index.
package graph
