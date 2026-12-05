// Package ops is the Go port of Python slicer/ops.py: the single path every
// roadmap mutation takes, its history lines and `slicer init`.
//
// RenderGated runs a mutation, whose index and slice saves, slice moves and
// history lines go through store.State, and renders .slicer/render/ as its
// Mode says. ModeFor maps the flags: no --render saves only; --render saves,
// then renders as `slicer render` does, and a render failure comes back with
// the state already saved; --render --strict, and done --render, render
// first: the writes are staged, the render is planned from the mutated state
// and written atomically, and only then is the stage committed, so a failing
// mutation, render plan or render write leaves index.json, the slice files,
// log.jsonl and render/ byte for byte as they were.
//
// Record appends a history line (model.LogEntry: when, item, action, from,
// to, note, then by only when set) stamped by Timestamp, UTC to the second
// as "2026-12-05T01:29:06Z"; under a staged mutation it is held for the
// commit. Actor names who a lifecycle action is by: --owner, then
// SLICER_CLAIM_OWNER, then claim_owner, then git user.name, then the
// worktree's or root's name (vcs.Identity).
//
// Init writes the files Python `slicer init` writes, byte for byte:
// config.json, index.json, the default templates, .gitattributes and the
// .gitignore lines, plus the empty slices/done/ folder. It runs every check
// first (already_exists without --force, a corrupt index, the id scheme,
// a starting id of the scheme, an index with items) and writes nothing when
// one fails. An existing index is kept unless --id or a new scheme changes
// it, and a rewritten one keeps its schema version; history is never
// touched. --relay-roles is code not_implemented until
// the relay-roles matrix is ported (S29).
package ops
