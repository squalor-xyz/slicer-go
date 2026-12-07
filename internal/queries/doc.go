// Package queries is the Go port of Python slicer/queries.py and the ranking
// in graph.py: read-only questions over a loaded project. It writes nothing.
//
// rank.go holds the order `next`, `list` and the TUI share: RankedOrder groups
// items by Tier (in work, open, blocked or other, parked), then by declared
// release target, then by planned wave inside a declared target, then by
// effective score, with stored queue order breaking ties; rows with no
// release target merge in by score.
//
// next.go holds next's pool: open and started work (or the review queue, or
// a custom status) narrowed by tree, size and flag patterns (Python
// fnmatchcase), with held, blocked, unspecified, capped, sibling-held and
// claimed items left out and reported. NextItem returns the item at an
// offset without simulating the skipped items' completion; NextBatch takes up
// to K items, each dependency before its dependents, optionally with disjoint
// files. --ready's preference moves ready items ahead inside their group only.
//
// parallel.go holds plan-parallel: that same pool split into sets of items
// that can run side by side, by dependencies and files.
//
// removal.go holds the reads behind remove, retire and remove --purge (S22):
// Blockers, the reasons not to remove an item; ReclaimCheck, whether a purge
// frees the id (the most recent id, unreferenced, named by no commit subject);
// and PreviewRemoval, the --dry-run view of both.
//
// notepack.go holds SelectNotes (Python note_pack.select): an item's records
// and its slice's legacy notes, less the retracted, wrong-kind, expired and
// under-trusted ones, taken by trust, then newest first, within a character
// budget, with the manifest of what was selected and why the rest was left out.
package queries
