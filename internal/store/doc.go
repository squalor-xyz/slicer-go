// Package store is the Go port of Python slicer/store.py: project discovery,
// the .slicer/ layout, folder-is-status slice paths, lazy slice loading,
// staged writes and the project lock.
//
// Discover walks up from a start directory (the working directory when
// empty; the --root value when given) to the nearest directory holding
// .slicer/config.json. Load discovers the project, reads its config and
// index (index.json through jsonio.Read; a corrupt index holding merge
// conflict markers gets IndexConflictHint), refuses an empty id_prefix or an
// id_width below one with code config, and lets the config's id scheme win
// while the index has no items. A JSON file of the wrong shape is corrupt
// "{path}: not usable, a required field is missing or malformed: ...".
//
// The folder is the status: SlicePath puts a done slice under the done
// folder, a retired one under the retired folder and every other status, or
// an unknown id, at the top of slices/, and refuses an unusable id with
// bad_id. FindSliceFile looks in every folder and reports an unusable id as
// absent.
//
// Load finds slice files without reading them. Slices.Get reads one file;
// a file whose contained id differs from its name forces one full load, as
// does a miss on an id the index marks has_slice. A row-only or unknown id
// never does, so a corrupt historical body cannot block a lookup of another
// slice. Each body is parsed with the config's boundary marker, so a legacy
// slice with no boundary key gets one. Keys, Len and Values load every file
// in folder order: open, done, retired, each by name. SliceFiles maps each
// contained id to the file it came from.
//
// State.Staged holds every index and slice write, history line and slice
// move until its function returns nil, then flushes moves, bodies, the index
// and history in that order; an error or panic leaves disk untouched. A
// history append that fails after the rest saved is code io. A move renames
// the file in the worktree only and creates the destination folder; a
// source that vanished since the load is corrupt.
//
// FileLock takes an exclusive flock, prints one waiting notice to stderr
// while another holder has it, retries every 50ms, and fails with code
// locked after the timeout. LockTimeout reads SLICER_LOCK_TIMEOUT (seconds,
// default 5). ProjectLock locks .slicer/lock of the discovered project and
// is a no-op without one. On Windows, and other platforms without flock,
// both are no-ops, as in Python.
//
// Not ported yet: discover_all, templates, prompts, the relay role matrix,
// config writes, file deletes, sibling worktrees and the .gitignore line
// Python's project_lock adds for the lock file.
package store
