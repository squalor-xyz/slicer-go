// Package vcs is the Go port of Python slicer/vcs.py: slicer's only access to
// git. Every git process goes through one function that refuses any argv off
// a closed allowlist of read-only forms, so slicer never commits, pushes or
// tags. The package detects the repository, the worktree root, the common git
// directory and sibling worktrees; reports merges in progress, branches,
// commit subjects, file contents at a commit, ref tips, merge bases and
// ancestry; resolves the claim owner's identity; checks whether slicer's merge
// drivers are configured; runs a three-way merge-file on stdout; finds other
// worktrees and branches that name an item; and gives the code-location
// warning when the running binary was built from a different commit of the
// project.
package vcs
