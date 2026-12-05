// Package verify is the Go port of Python slicer/verify.py: integrity checks,
// offline and against git history. It reports and never rewrites: a mismatch
// needs a human to say which side is wrong.
//
// Offline checks what needs no git, with Python's messages and order: the id
// scheme in the config against the index, a next_id at or below an id in
// use, duplicate ids and filing keys, an id that cannot be a filename,
// unknown statuses, has_slice against the slice files on disk and the folder
// a file sits in for its status, a missing scope boundary (warn), unknown
// discovered_from, parent and cited ids, a nested sliver, dangling and
// retired dependencies of live work, dependency cycles, slice files with no
// index row or whose name and id disagree, the catalog's ids, successors,
// retire reasons and next_id, undeclared release targets holding live items
// (warn) and wave conflicts (warn). A slice body that cannot be read fails
// the pass with the store's corrupt error.
//
// AgainstGit warns, in a checkout with sibling worktrees and unless
// render_driver_check is off, about each merge driver this clone lacks. With
// git_check on it reads the commit subjects of every ref (vcs.Subjects) and
// warns about each done item no subject names as a word; outside a
// repository, or with no commits, it reports one info line instead.
//
// Landed answers `verify --landed ID --on REF`: whether the item is done in
// REF's own index and, for an item with a slice, its done slice file is in
// REF's tree; the commit that added that file is reported. Otherwise Reason
// is other_branch, not_done or working_tree_only. not_git, bad_ref, bad_id
// and no_such_item are errors.
//
// IndexAt reads the index a commit recorded, and InheritedIDs the ids in the
// index at the merge base of this checkout and a sibling worktree, which
// ops.Add uses to tell a sibling's own id from an inherited one.
package verify
