// Package check is the Go port of Python slicer/check.py: the gate a project's
// CI calls. Run composes the render staleness of internal/render (with the
// cause of each stale file), the sync targets of internal/sync and the offline
// integrity checks of internal/verify, then adds the advisory warnings. It
// reads and never writes, and it reaches git only through internal/vcs.
//
// Report holds the findings in Python's order and is ok unless a render is
// stale or orphaned, a sync target is stale or a problem was found; warnings
// never fail it. StaleRenderKind tells the merge's leftover (roadmap_only) from
// any other stale render (mixed).
//
// The warnings are, in order: the offline warn findings, new ids that collide
// with a sibling worktree's (an id both checkouts inherited from their merge
// base and one retitled is one item, not a collision), a leftover
// relay-roles.md, a .slicer/.gitignore that lacks lines, prompt files that are
// typos or hold conflict markers, vague Check and Failing tests sections,
// Check-line paths and test names the tree does not hold, spec lines that add
// a changelog entry by hand, quote a `slicer changelog add --text` wrongly or
// lack their own `changelog add` step, Check-line words no shell runs, Check-line unittest counts the
// tree's tests contradict, empty required sections, Files anchors that drop
// their path, and last the relay_contract pin when it differs from the one this
// slicer serves. FenceLines and ShellCommands are the parsers they share;
// ShellCommands follows a posix shlex with punctuation characters.
//
// The problems are the offline findings of error level, then the changelog
// entry problems of ops.ChangelogProblems. ChangelogSpecWarnings and
// CheckLineCounts are exported because `slicer promote` prints the same lines;
// ChangelogStepWarnings, the opt-out and missing-step lines of
// ChangelogSpecWarnings, is what `slicer start` prints.
// CheckLineCounts reads Python test files through internal/unittestscan, which
// tokenizes them without a Python parser.
package check
