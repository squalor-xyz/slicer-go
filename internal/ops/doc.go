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
// log.jsonl and render/ byte for byte as they were. The item files are part of
// index.json's state and are staged with it.
//
// Record appends a history line (model.LogEntry: when, item, action, from,
// to, note, then by only when set) stamped by Timestamp, UTC to the second
// as "2026-12-05T01:29:06Z"; under a staged mutation it is held for the
// commit. Actor names who a lifecycle action is by: --owner, then
// SLICER_CLAIM_OWNER, then claim_owner, then git user.name, then the
// worktree's or root's name (vcs.Identity).
//
// items.go ports the item mutations (S19). Add files an item: a filing key
// another item has returns that item unchanged; a blank key is blank_key, a
// blank title blank_title, a newline in a one-line field, tree or flag
// newline_in_field, a bad wave usage, a score outside 1-3 or an unknown
// status state; discovered_from must exist; a parent that is the item
// (parent_self), is itself a sliver or would make the item's slivers
// nested (parent_nested) is refused; dependencies are checked for unknown
// ids (no_such_item), self-dependency, a retired dependency and new cycles,
// every problem in one error. An omitted release target inherits the
// previous item's. An id left out is provisional (ids.Provisional) in a
// linked git worktree and otherwise goes through ids.Allocate above the
// sibling worktrees' floor; an explicit id a sibling worktree filed itself
// is code id_taken_elsewhere (case_collision when only the case differs),
// while one both inherited from their merge base (verify.InheritedIDs) is
// left to ids.Allocate. SetFieldsMany
// validates the whole request, reads every target's slice (an unreadable one
// refuses the batch before anything changes), then sets the fields in the
// order given, keeps an unchosen short title in step with the title, moves
// a slice whose status changed, drops a done item's claim, syncs each
// slice's duplicated fields, saves once and records "KEY OLD→NEW" changes;
// a flag adjustment every item already matches saves nothing. Move and
// SortQueue reorder the queue and record the move or sort.
//
// lifecycle.go ports the lifecycle mutations (S21). Each looks up every id
// first (a repeated id counts once, an unknown one is no_such_item), saves
// once and records one line per item that changed; an item left as it was is
// not recorded. Start, Handoff and Park refuse with code state, before any
// lookup, when the project declares no started, review or parked status.
// Start claims an unclaimed item for the actor and keeps an existing claim:
// a review item moves to reviewing, a started or reviewing item keeps its
// status, any other item moves to started; a status change is a "status"
// line, a claim alone a "claim" line. An attempt is counted as Python's
// _fresh_implementation_start: never from started, review or reviewing,
// nor back from parked, done or retired. Other worktrees and branches
// naming the id do not stop a start (the CLI warns). Release clears a claim
// ("release" line, from the old owner). Handoff moves started work with a
// slice to review and clears the claim ("handoff" line, note "NOTE; claim
// OWNER cleared"); review work is accepted too: a claimed review item has
// its claim cleared and is recorded, an unclaimed one is left as it is.
// Work not started or in review, already reviewing, without a slice, or
// (started only) lacking a non-blank, unretracted
// handoff_requires_note_kind note for its current attempt is refused
// together with code state, every problem of an item listed. Reject needs a
// verdict (usage), a target among RejectTargets (usage) and review or
// reviewing work (state); it moves the item, clears the claim and adds the
// stripped verdict as a note dated by its UTC created_at, with a random UUID
// for the current attempt. Park and Unpark move an item to parked or open,
// keeping the claim, with no actor. Done resolves the actor before it looks
// up the ids, as Python's cmd_done does, then clears the claim and moves the
// slice file to the done folder; an item already done is not recorded, and
// a claim it still has is cleared. Done and Handoff refuse a parent that
// would change while its slivers are not finished (done, retired) or handed
// off, unless the call names them, with code slivers_open. CheckLanding is
// land's git side: a git repository and a merged local branch other than
// the checked-out one (invalid_branch, not_merged), and the commit,
// worktree-remove and branch-delete commands land prints but never runs.
//
// remove.go ports remove, retire and remove --purge (S22). Both refuse, with
// code state, an item queries.Blockers names (a dependent, a sliver, for a
// purge an item discovered from it, a done item) unless force is set, and the
// message ends "Pass --force.". Retire needs a non-blank reason and a declared
// retired status; it sets the stripped reason and the retired status, moves the
// slice file to the retired folder and records "retire" with the reason as its
// note. The id stays claimed. Purge removes the item, and lowers next_id to the
// id's number only when queries.ReclaimCheck says so: nothing was discovered
// from it, it has no slivers, it is the most recent id and no commit subject
// (outside Git, none) names it as a whole word. Any other id stays burned. The
// index is saved before the slice file is deleted, and under a staged mutation
// the delete waits for the render. Purge records "purge" with the item's old
// status and the reason, and returns whether the id was freed and the file
// removed.
//
// slice.go ports the slice-text mutations (S20). Promote creates an item's
// slice, from the configured sections or from a one-item outline parsed by
// internal/outline (bad_promote_source, field_in_promote_source); an
// existing slice needs Force (state), and a Boundary replaces the scope
// boundary. EditSection replaces or appends to a section (adding it when
// missing; an empty append saves nothing), EditBoundary and EditLead replace
// the boundary and the lead; each records "edit" with the heading,
// "boundary" or "lead". An item without a slice is code no_slice. MarkReady
// records who ran the spec check, when, an optional note and
// model.SpecDigest of the slice; a blank --by is usage, a newline in --by or
// --note newline_in_field, and a slice with empty or placeholder sections
// unspecified. AddNote adds a dated note with a random UUID for the current
// attempt, a kind among note_kinds, the actor and an optional timezone-aware
// --stale-after stored in UTC. Decide adds the owner's answer as a
// "decision" note and removes every configured hold flag from the item and
// its slice; an item with no hold flag, and a blank answer, are usage.
// History notes carry the text's first line, at most 60 characters.
// VerifyNote sets a note's verified_by and verified_at (note-verify, or with
// attest note-attest, whose verifier is "human:" plus a required --owner);
// the verifier passes noteActor, so a "human:" name is usage, and the same
// verifier again changes nothing (VerifyUnchanged tells a command so before
// it saves or renders). The history line is by the verifier, so an
// attestation is by "human:NAME". Trust is never stored:
// model.NoteRecord.Trust reads it from verified_by. RetractNote sets
// retracted_by, retracted_at and a one-line reason, and refuses a note
// already retracted; it checks a blank --owner, the reason and the earlier
// retraction before the owner's name. SetNote edits a note's text and, when
// the text changes, clears verified_by and verified_at and records "note"
// with what was cleared.
// FixRefs rewrites the moved references internal/refs found in the lead,
// boundary and sections (never notes, nor a section that repeats an earlier
// heading) through EditLead, EditBoundary and EditSection, so each records
// its ordinary "edit" line; Fixable counts them without writing.
//
// text.go ports the prose, catalog, template, prompt and config writes
// (S25). EditProse replaces a roadmap prose block (prose.Put) and records
// "prose". CatalogAdd takes the next id from the catalog's own counter and C
// prefix, never the items' (at least CatalogIDFloor, the sibling worktrees'
// counter), with the kind read as prose.CanonicalKind reads it (casefolded,
// "-" as "_"); a catalog prefix equal to the item prefix without case is
// state, an id an item or record has only in another case case_collision.
// CatalogEdit and CatalogRetire change an active record (a retired one is
// state; an unknown one no_such_record); a retire needs a one-line,
// non-blank reason and a successor of the same kind that does not cycle
// back. CatalogMove moves any record, active or retired, before or after
// another record of the same kind, as Python catalog_move does; an unknown
// record is no_such_record. CatalogCite and CatalogUncite
// add and drop an item's cites. Each records a "catalog", "cite" or "uncite"
// line when it changes something. PlanTemplateSet, PlanPromptSet and
// PlanConfigSet plan a template, prompt override or config.json write
// without writing; Apply writes a plan that changes the file and records
// template.NAME, prompt.NAME or config.KEY from the old to the new kind or
// effective value. A template that does not render is bad_template, a blank
// prompt bad_prompt, the built-in prompt text a reset of the override, and a
// config write that would not load bad_config_value; one that changes the id
// prefix is usage, the id width once the index has items state.
//
// renumber.go gives each provisional id (ids.IsProvisional) the next official
// id, from ids.Allocate above IDFloor, and rewrites the references to it that
// are listed in Renumber's comment, as whole ids (ids.RewriteMentions): the
// index's links and texts (findings and trees included), each slice's id, file
// and texts, and the readiness digest of an item whose digest matched its spec,
// re-stamped to the rewritten spec. Everything else keeps the old id, including
// goals, non-goals, the preamble, epilogue, catalog, release target headings,
// intros and outros, item reasons, readiness notes and retraction reasons.
// Renumber reads every
// slice before it writes, returns the pairs, and with dryRun changes nothing.
// It appends one "renumber" line per renumbered item and leaves old history
// alone.
//
// Init writes the files Python `slicer init` writes, byte for byte except for
// index.json's schema version (12 since S126), the items/*.json block of
// .gitattributes (S126), and the index driver's command line in its comment,
// which passes %P (S126):
// config.json, index.json, the default templates, .gitattributes and the
// .gitignore lines (added with store.AddGitignoreLines), plus the empty
// slices/done/ folder. It runs every check
// first (already_exists without --force, a corrupt index, the id scheme,
// a starting id of the scheme, an index with items) and writes nothing when
// one fails; a .gitignore that is not UTF-8 is not one of them and fails when
// it is reached. An existing index is kept unless --id or a new scheme changes
// it, and a rewritten one keeps its schema version; history is never
// touched. With --relay-roles it then writes the example matrix under the
// project lock as `relay-roles init --render --strict` does, and keeps a
// matrix that already exists.
//
// RefreshAttributes is `setup-git --attributes`: under the project lock, and
// after the caller's merge check passes, it rewrites .slicer/.gitattributes
// when it differs from what init writes and adds the .gitignore lines init
// writes that are missing. It records no history.
//
// changelog.go ports the changelog commands (S35). They write files outside
// .slicer/ (the entry files and the changelog) through jsonio.WriteAtomic, with
// no history, no staging and no render; the caller holds the project lock. All
// are code changelog_off while changelog_path is unset. ChangelogAdd writes one
// item's entry in the layout check reads (changelog_category for a category the
// project does not allow, changelog_entry for text check would refuse, io for
// text that is not valid UTF-8, changelog_entry_exists for a file that exists,
// unless replace, and always for the same id in another case). ChangelogAssemble writes every entry under the
// Unreleased heading and deletes the files; it refuses, before writing, a
// missing changelog (changelog_missing), a missing heading
// (changelog_no_heading), any entry file that is a problem (changelog_entry,
// every problem listed) and an Unreleased section that already holds text
// (changelog_unreleased_not_empty). ChangelogImport turns the section into one
// entry file per bullet, named for the item id the bullet ends with or
// entry-NNN, all or nothing (changelog_import, every problem listed), and
// removes the files it made when a later write fails. A dry run of either
// writes nothing. ChangelogMissingEntries is the stderr lines handoff and land
// print for items with no entry file while changelog_require_entry is on.
//
// The relay-roles mutations (roles.go) edit a copy of the matrix:
// PlanRoleAdd, PlanRoleSet, PlanRoleRemove, PlanRoleMove, PlanRuleAdd,
// PlanRuleEdit and PlanRuleRemove return a RoleChange, which Apply saves
// and records as one history line (item relay-roles.ID, action
// relay-roles, the op as the note). A change that changes nothing writes
// nothing. PlanRolesApply runs a change set, all or nothing: every problem
// is collected, each naming its step, and the set is refused with the first
// problem's code. A stale expect is stale_revision. RolesInit writes the
// example matrix; with force it replaces one and numbers the example from
// the old counters.
package ops
