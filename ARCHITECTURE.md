# Architecture

Module: `github.com/squalor-xyz/slicer-go`. S01 implements only the version
command in `cmd/slicer`. `internal/jsonio` is ported (S05): Python-identical
ordered JSON encoding, an order-keeping decoder, atomic durable file writes
and the JSONL log append; S45 adds the state and JSONL readers, which report
code `corrupt` with Python's error text. S03 adds deliberate errors and exit statuses in
`internal/errors`, plus ordered JSON error envelopes and lean output helpers
in `internal/output`. `internal/config` is ported (S07). It covers the typed
config with the schema 5 defaults, byte-identical to Python `slicer init`. It
loads older schemas with their historical defaults and back-filled status
roles, and validates with Python's messages. It also holds the status roles,
the status-to-folder mapping, and the dotted get, set and unset of
`slicer config`, which patch the raw file. `internal/graph` is ported (S13)
except ranking: dangling dependencies, cycles, shortest paths,
dependents, the mermaid diagram, `blocked_by` including a parent's unsettled
slivers, the fixed-point effective scores and wave conflicts. Ranking moves to
`internal/queries`. S08 ports `internal/store`: discovery upward from the
working directory or `--root`, the `.slicer/` layout, folder-is-status slice
paths, lazy slice loading with Python's lookup rules, staged writes and the
`.slicer/lock` flock with its timeout (a no-op on Windows). It also adds the id
check of `internal/ids` (`IsValid`, `RequireValid`) and the pure
`internal/paths` package. S11 adds `internal/cli`: the full command table
of Python `cli_parser.py` (every subcommand, nested subcommand, alias and
flag name), an argparse-compatible parser, `--version`, `--about`, and the
dispatcher with the project lock for writing handlers and, for handlers
wrapped as Python's `_mutating`, the `--strict`/`--check` checks and
`--render --strict` output buffering. S56 adds Python's `_begin_write` to that
dispatcher: an invocation whose handler's `ChangesState` (Python's
`_changes_state`: the writes, and `init`, but not `config` reads or `import
--dry-run`) is true is refused with `merge_in_progress` during a git merge,
before the lock and again under it (a `config` write, which takes the lock
itself in Python, is refused only under it, after the lock file exists). A locked one then regenerates a stale
render, printing `regenerated stale render files before this write` on stderr.
A plan that fails with a `state`, `config`, `corrupt`, `io` or `schema_too_new` error is left
alone silently, as Python's `_heal_render` swallows every StateError whatever
its code; a render error or a compare or write failure prints a warning.
`next --start` locks but is not refused; it heals unless a merge is in
progress. Every command answers code `not_implemented` until its handler
lands. S12 ports `internal/render` (Python `render.py` and `templates.py`):
the `{{key}}` expander, the embedded default templates, ROADMAP.md,
ROADMAP.html and per-slice markdown byte-identical to Python, the generated
banner with the render format, the plan/compare/write split that `check`
will reuse, orphan deletion that keeps files without the banner, and the
`slicer render` handler. Since S29 a project with
`.slicer/relay-roles.json` also renders `RELAY-ROLES.md` from it, as Python
does. S09 adds id allocation to
`internal/ids` as a library: `Allocate` and `FormatNext` read the `next_id`
high-water mark, refuse a reused id, a case-only clash and a lowered
`next_id`, and `CheckPrefixChange` allows only a case change of the prefix.
S54 ports the `next-id` and `id-prefix` commands over it: `next-id` reads the
id the next `add` would take, sibling worktrees' counters included, and
`id-prefix` prints the prefix or changes its case through `ops.SetIDPrefix`,
which writes the index, the `id.prefix` key of `config.json` and one history
line. S17 adds the
pure `internal/prose` package and the read commands it serves, whose output
the `prose` and `prose-edge` parity scenarios compare with Python byte for
byte: `goals` (prose without its trailing newlines, with its goal and
non_goal records), `prose list` and `prose show` (the preamble, goals,
non_goals, epilogue and `pass.KEY.heading|intro|outro` blocks), `catalog
list` and `catalog show` (records grouped by kind, active before retired,
with the items that cite a record), `config` without a VALUE (the effective
config or one dotted key, read from `config.json` alone; a key the file
stores as null reads `null`, a top-level key the config lacks reads
`(unset)`), and `recommended-workflow`, which prints the embedded
`generic-recommended-project-workflow.md` unchanged. S18 ports the core of
`internal/ops`: `RenderGated` is the single mutation path. Without
`--render` it saves; with `--render` it saves, then renders; under
`--render --strict` and `done --render` it stages the writes, renders from
the mutated state and commits only when the render succeeded, so a render
failure leaves state and `render/` untouched. History lines carry Python's
fields in Python's order with a UTC timestamp, and `--owner` and
`SLICER_CLAIM_OWNER` name the actor. `slicer init` writes the same files as
Python, byte for byte, which the `init` parity scenario compares, and in a
Git work tree prints Python's merge-driver setup commands. `--check` after a
mutation runs the check gate (S28). S14 ports `internal/queries`: the ranking
`next`, `list` and the TUI share (tier, declared release target, planned
wave, effective score, queue order) and next's pool with its held, blocked,
unspecified, capped, sibling-held and claimed skips, one pickup at an offset
and dependency-ordered batches. `slicer next` prints the same text and JSON
as Python for `-n`, `--tree`, `--size`, `--flag`, `--no-flag`,
`--max-attempts`, `--status`, `--ready`, `--section`, `--notes-kind`,
`--path`, `--batch` and `--disjoint`, which the `next`, `next-empty` and
`next-blocked` parity scenarios compare; nothing eligible exits 2 with the
null item and what is blocked. `--start-to` and `--show` are code
`not_implemented` until their ports land. S14 also adds
`internal/pytext`, the Python string builtins (str.isspace, str.strip,
str.split, repr and shlex.quote) that `queries` and `next` use. S15 ports
the read commands `list`, `find`, `show` (with `--section` and `--context`),
`deps` (with `--overlap` and `--format mermaid`), `sections` and `log`
(`internal/cli/queue.go`) with Python's text and JSON, including list's `!`
blocked marker and legend, the hidden count and sibling-worktree work
(`wt:NAME` claims and `only_in_sibling`). The `reads-*` parity scenarios
compare them. `internal/queries` gains the find search, path overlap, live
spec gaps, slivers and the sibling-worktree read; `internal/model` gains the
lookups render, graph and the read commands share (display title, item and
catalog lookup, records of a kind, release-target keys, score, quadrant,
effort order and the log line). `internal/render` exports `RenderSlice`,
`HeaderLines` and `Citations` for `show`. S65 ports note packs
(`internal/queries/notepack.go`, Python `note_pack.py`): `--min-trust` and
`--notes-budget` on `show` and `next --ready` pick an item's records and legacy
slice notes by trust, then newest first, within a character budget, leave out
retracted, wrong-kind, expired (`stale_after`, which only applies while
packing) and under-trusted ones, and add the `note_pack` manifest, which the
`note-pack` parity scenario compares. S59 ports
`status` (`internal/cli/status.go`): the next pickup, progress, blocked and
skipped items and sibling-only work, with the item census in Python's text and
JSON, which the `status` parity scenario compares. `list`, `find`, `deps`,
`next` and `status` share one sibling-worktree reader (`queries.SiblingWork`)
and one display title
(`model.Item.DisplayTitle`). S19 ports `add`, `set`, `move` and `sort` (`internal/ops/items.go`,
`internal/cli/track.go`): every field flag, filing-key retries, `add
--section`, batch and stdin `set`, flag adjustments, release target, wave,
parent and discovery provenance with Python's validation codes and history
notes, which the `add-set` parity scenario compares. The dispatcher ends a
wrapped mutation as Python's `_mutating` does: "rendered N file(s)" after a
render, and "saved, but render failed" with exit 1 when `--render` fails
after the save. The parity harness compares `log.jsonl` with its timestamps
replaced by `<WHEN>`. Until their ports land, the pre-write render heal and
merge refusal are not run, and `add --id` with an id a sibling worktree has
is code `not_implemented`. S21 ports the lifecycle commands
(`internal/ops/lifecycle.go`, `internal/cli/track.go`): `start`, `release`,
`handoff`, `reject`, `park`, `unpark`, `done`, `land` and `next --start`,
with claims and owners, attempts, slice-file moves between folders, the
`slivers_open` refusal, `handoff_requires_note_kind` and Python's text, JSON
and history lines, which the `lifecycle` parity scenario compares. `start`
warns on stderr when another worktree or branch names the id, and still
claims it locally. `start` keeps an existing claim, `handoff` accepts review
work, and `start`, `handoff` and `park` refuse when the project declares no
started, review or parked status. `done --render` is always render-first.
`land` prints the git commands left to run and never runs them, then runs
`slicer check` on the landed state (S28), silent when it passes. `land`
refuses with `run_active` while a relay run that has neither ended nor gone
stale names the item (S33). The parity harness compares a claim's `at`
in `index.json` as `<WHEN>`. S24 ports `slicer import` (`internal/outline`,
`internal/ops/import.go`, `internal/cli/track.go`): the outline parser, which
is pure and reports unreadable text as code `outline` with its line;
`--skeleton`; `--dry-run`, which prints the same census an import prints;
every outline key, filing-key retries that reuse a stored item and mark it
existing, dependency and parent titles, boundary extraction and the
preamble. Every problem is collected and the whole outline refused at exit 1
before anything is written. An import whose every entry is reused writes and
renders nothing. Slice files are written before the index, and a failure
there removes the slice files that import created. The history lines follow
the index, so a history failure is code `io` saying the items were saved,
as Python's `OutlineCommittedError`. The `import` parity scenario compares
them. The apply options that only Python's other callers use (`promote_all`,
`replace_preamble`) are not ported. S20 ports the slice-text commands
(`internal/ops/slice.go`, `internal/refs`, `internal/cli/track.go`):
`promote` (seeded sections, or a one-item outline through
`internal/outline`), `edit` (sections, lead and scope boundary, with
`$EDITOR` when no body is given), `note` (kinds, owners, attempts and
`--stale-after`), `decide`, `ready` (a readiness record with the spec
digest) and `refs`, which checks `file:line` references against the files
under the root and with `--fix` rewrites moved ones through the ordinary
edit path. The `edit` parity scenario compares them; it includes no
successful `note` or `decide`, whose note ids and times differ between
runs. `promote` prints `warn:` lines from `internal/check` for the new slice
(S28), including the changelog spec and unittest-count lines.
S25 ports the prose and configuration writes (`internal/ops/text.go`,
`internal/cli/prose.go`): `prose edit`, the catalog mutations `catalog add`,
`edit`, `retire`, `move`, `cite` and `uncite`, `template show`, `set` and
`reset`, the prompt overrides `ai show`, `set` and `reset`, and `config KEY
VALUE` and `config KEY --unset`, with Python's text, JSON, codes and history
lines, which the `text-*` parity scenarios compare. Catalog ids come from
the catalog's own counter and `C` prefix, never the items'. A catalog kind is
read casefolded (`queries.Casefold`), so `--kind 'deciſion'` names
decisions. `config` writes patch only the named key of `config.json` and
keep the rest as stored. `internal/store` stages template, prompt and
`config.json` writes with the index, so under `--render --strict` the render
uses the proposed text and a failure writes nothing. A cite, template,
prompt or config write that would change nothing writes, logs and renders
nothing. The built-in prompts are embedded in `internal/prose/prompts/`.
`--render --check` after these writes runs the check gate (S28).
S28 ports `internal/check` (Python `check.py`) and `slicer check`: render
staleness with each stale file's cause (`stale_render_details`: missing,
renderer_format, unknown_provenance, conflict_markers or content) and
`stale_render_kind`, stale sync targets, the offline verify problems and
warnings, and the advisory warnings: new ids that collide with a sibling
worktree's by case or title (an id both checkouts inherited from their merge
base is one retitled item, so no warning), a leftover `relay-roles.md`, prompt
files, vague Check and Failing tests, Check-line paths, test names and
commands, a `.slicer/.gitignore` that lacks lines (`ops.MissingGitignoreLines`),
changelog spec lines that add an entry by hand or quote `--text` wrongly,
Check-line unittest counts the tree's tests contradict, empty required
sections and Files anchors, and last the `relay_contract` pin that differs from
the contract this slicer serves (`prose.PinMismatch`). The changelog entry
files are parsed by the pure `internal/changelog` and checked by
`ops.ChangelogProblems`, whose lines are problems that fail the check. The
unittest counts come from `internal/unittestscan`, which tokenizes Python test
files (Go has no Python parser) and follows imports and inheritance to name
the tests a `unittest discover` run would load; a module it cannot read
statically makes the count unknown, so no warning. `check` also reports the
`slicer ...` examples in live slices whose flags the parser rejects, `--diff`
adds each stale file's unified diff (`render.Unified`, a port of difflib), and
the closing line names the steps that clear the failures. `--check` after a
wrapped mutation and `land` run the same report (`postCheck`). The `check`
parity scenario compares them.
S29 ports the relay role matrix (`internal/roles`, `internal/store/roles.go`,
`internal/ops/roles.go`, `internal/cli/relay.go`): `.slicer/relay-roles.json`
at schema 3, where a schema 1 or 2 file loads as it is and the next write
stamps 3; rows with their conditions, including `when.sliver` (an item with
a parent); rules; and the id counters, so an id is never issued twice. The
`relay-roles` commands `show`, `init`, `add`, `set`, `remove`, `move`,
`rule-add`, `rule-edit`, `rule-remove` and `apply` print Python's text,
JSON, codes and history lines, which the `relay-roles` parity scenario
compares. `apply` runs a change set of steps, or a `replace` of the whole
matrix from which the steps are derived. It is all or nothing: every
problem is reported, naming its step, and nothing is written. An `expect`
revision that does not match is code `stale_revision`. `recommend` is read
only. It is built on `roles.Resolve`, which reads nothing from the
environment: an override, then the preferred agent, then matrix order.
`init --relay-roles` writes the example matrix after the project. A matrix
is staged with the index, so a failed `--render --strict` writes nothing.
`ai relay-roles` is not ported (S32). Casefold moves to `pytext.Casefold`,
which `roles` and `queries.Casefold` share, since `roles` sits below `queries`.
S22 ports `remove`, `retire` and `remove --purge` (`internal/ops/remove.go`,
`internal/queries/removal.go`, `internal/cli/track.go`). A retire keeps the id
claimed and moves the slice file to the retired folder; in a Git work tree it
says on stderr to stage the move, since slicer never writes the Git index. A
purge deletes the item and un-allocates its id only when it was the most recent
one, nothing was discovered from it, it has no slivers and no commit subject
names it; otherwise the id stays burned. The JSON payload says which happened
and why (`id_freed`, `reason`). Dependents, slivers and a done item block
either removal, and items discovered from it block a purge, until `--force`.
`--dry-run` previews
the same facts and writes nothing. Under `--render --strict` the slice file is
deleted only after the render succeeded. The `remove` parity scenario compares
them.
S34 ports the feedback log, `feedback-report` and `issues-pull`
(`internal/feedback`, `internal/github`, `internal/ops/issues.go`,
`internal/cli/feedback.go`). `slicer feedback` appends to, prints or exports
`.slicer/feedback.md`, a gitignored use-log that is never parsed back into
roadmap state and never rendered; it takes the project lock but touches no
index, history or render. `feedback-report` files `bug` and `feature` entries
(or the `--kind`s named) as GitHub issues, `--dry-run` previews and `--yes`
files. It records each filed entry in the gitignored sidecar
`.slicer/feedback-reported.json` under the sha256 of its header and body, and
only when the entry still hashes to what was sent, so a log edited while `gh`
ran is reported as unmarked and may be filed again. `gh` is reached only through
`internal/github`, whose allowlist accepts two exact argument forms
(`issue create --repo R --title T --body-file P` and `issue list --repo R
--state open --limit N --json number,title,url`) and refuses any other with code
`state`; a missing `gh` is code `external`. Neither command holds the project
lock while `gh` runs. `issues-pull` fetches with no lock, then takes the lock,
refuses a merge, reloads, and files one unscored open row per issue through
`ops.PullIssues`, keyed `github:REPO#N` so a second pull reuses the row in any
status; the issue body never reaches the roadmap. The parity harness gives a
scenario `stubs` (command name to script text, put first on `PATH`), which the
`feedback` scenario uses to stand in for `gh`. Commands that append an entry
stamp it with the clock and so have Go unit tests only; the scenario seeds
`.slicer/feedback.md` in its fixture.
S35 ports `slicer changelog add|assemble|import` (`internal/changelog`,
`internal/ops/changelog.go`, `internal/cli/changelog.go`): one entry file per
slice under `changelog_entries_dir`, assembled into the changelog's Unreleased
section at release. The text logic is the pure `internal/changelog` (entry
bytes, category order with the highest item id first and imported `entry-NNN`
last, finding and replacing the section by its heading, splitting a section
back into entries); `ops.ChangelogAdd`, `ChangelogAssemble` and
`ChangelogImport` read and write the files through `jsonio.WriteAtomic`. Every
refusal comes before a write: assemble and import collect every problem and
refuse the whole run, and a failed import removes the entry files it made. The
commands change no tracking state, so they take the project lock (a dry run
too) but neither refuse during a merge nor heal the render. With
`changelog_require_entry` on, `handoff` and `land` write
`ops.ChangelogMissingEntries` lines to stderr for each item with no entry file
(S35, the `changelog_missing_entries` lines of Python). The `changelog-files`
scenario compares the `handoff` lines, and `changelog-land` the `land` lines
(a `git` stub stands in for the merged branch). `changelog-files` and
`changelog-refusals` keep the entry files and the changelog under `.slicer/`
so the harness compares their bytes; `changelog` and `changelog-land` use a
root `CHANGELOG.md` and the default entries folder, which it does not compare.
S33 ports the relay-run ledger and `slicer relay-run begin|step|ask|answer|end|list|stats`
(`internal/relayrun`, `internal/cli/relayrun.go`). The ledger is an
append-only JSONL file of `begin`, `step` and `end` events, wire version 1.
It lives in the git common directory (`<common>/slicer/relay-runs.jsonl`,
under its own lock file `relay-runs.lock`, taken with the same `flock` as the
Python writers) when the project root is a worktree root, so every worktree
of a checkout writes the one ledger; otherwise it is `.slicer/relay-runs.jsonl`.
When the shared ledger or its lock cannot be written (a sandbox that makes the
main checkout's `.git` read-only), the event goes to the checkout's own
`.slicer/relay-runs.jsonl` under the project lock, with step and question ids
prefixed by a hash of the checkout path so two fallbacks cannot collide; `end`
copies the run's local events into the shared ledger. Readers fold the shared
ledger and the ledger of every worktree into runs, steps and questions: events
sort by time with a run's `begin` first, a byte-identical duplicate (compared
by its keys in sorted order) is dropped, a torn last line is ignored, and a
ledger from a newer schema is refused with `schema_too_new`. Whether a run is
active, stale (30 minutes with no event) or ended is derived from a clock
passed in, never stored; a step waiting on the owner keeps its run active. The
package is the only code that reads or writes the ledger, and `internal/ops`
imports none of it: `land` calls `relayrun.ListRuns` in `internal/cli` between
`ops.CheckLanding` and `ops.Done`. Every event stamps the clock, so the
`relay-run` parity scenario seeds a ledger of old stamps and runs only read
commands, and the commands that write have Go unit tests.
S61 ports `plan-parallel` (`internal/queries/parallel.go`,
`internal/cli/parallel.go`): next's pool, blocked items included, split into
sets of up to `--width` items (default 4). An item joins the first set where
its dependencies are in earlier sets or in flight and its `files_section`
paths, less `overlap_ignore`, overlap no item of the set; each row says why it
is not in an earlier one. Started items are listed in flight and hold their
paths out of the first set. The JSON key for the sets is `waves`, but they are
not the owner's planned waves, which only show in `wave_conflicts`. It writes
nothing, exits 2 when there is no set and needs `files_section` (code
`usage`). The `plan-parallel` parity scenario compares it.
S60 ports `slicer stats` (`internal/cli/stats.go`) with Python's text and JSON:
completion (only `done_status` is done, retired items stay in the total, and
the percent rounds half to even), counts by status, size, tree and release
target (`by_pass` is the old name of `by_release_target`) with the most
frequent first, and each tree's statuses in the order its items first show
them. The `stats` parity scenario compares them.
S30 ports the git merge drivers `merge-index`, `merge-slice` and
`merge-relay-roles` (`internal/merge`) and `setup-git`
(`internal/cli/setup.go`). A driver takes git's base, ours and theirs files and
writes its result into ours. It reads no project state or configuration, takes
no project lock and is not refused during a merge. `merge-index` merges items,
catalog records and note records by id, keeps a readiness attestation whole and
takes the largest `next_id`; it exits 1 with conflict markers in ours when both
sides changed one value (for example `items/ID/readiness`), when the merge
would break something no input already had, or when an input is not a readable
index (then it is a `git merge-file` of the texts, never reported clean).
`merge-slice` merges sections by heading and notes by text, and
`merge-relay-roles` reads every input as the current matrix schema, merges rows
and rules by id and gives a fresh id to one both sides issued; these two refuse
a conflict with code `merge_conflict` and leave ours unchanged. `setup-git`
prints the per-clone `git config` commands, `--hook` the post-merge hook, and
`--attributes` rewrites `.slicer/.gitattributes` and adds the missing
`.gitignore` lines under the project lock, refused during a merge. The
`merge-*` parity scenarios compare them.
S31 ports `slicer migrate` (`internal/legacy`, `internal/migrator`,
`internal/cli/migrate.go`), which converts a legacy markdown slice tree
(`--from`, default `docs/slices`) into the tracking directory of `--root`
itself, never of a project above it. It holds that directory's lock when it
already has a config, for a `--dry-run` too. `internal/legacy` parses an index
and a slice file and emits them again, and does no I/O; the emitters are not a
command. `internal/migrator` reads the tree and refuses it with code
`legacy_format`, showing the start of a diff, unless every file it parses emits
the same bytes. It collects every other problem and `migrate` then exits 1
having written nothing. `ops.Migrate` writes config, index, default templates
and slices, and records no history. A roadmap that has items is refused with
`already_exists` unless `--force` or `--dry-run`. Under `--render --strict`
`ops.Restoring` snapshots `.slicer/` and puts it back, or removes the one the
run created, when the write or the render fails; a refused tree then prints
nothing. The `migrate` parity scenario compares it, and a test that needs no
Python holds the scenario's copy of the legacy fixture equal to
`internal/legacy/testdata/`.
S37 ports `slicer tui` and its alias `ui` (`internal/tui`, from `tui.py` and
`tui_style.py`): the queue and detail panes, the details, dependencies and
history views, search, filters, sort and the status-preset views, reordering,
the lifecycle keys, editing through `$EDITOR`, help and colour. It reads
through `internal/store` and `internal/queries` and changes the roadmap only
through `internal/ops`; `r` writes the render as `slicer render` does. The
command takes no project lock. Each write takes it without waiting, reads the
state again under it, refuses during a git merge and heals a stale render
first, where Python writes unlocked from the state it holds. `d` uses
`ops.Done`, which records the actor. The model is a Bubble Tea model, and its
tests drive `Update` and `View` directly.
S36 ports `-r` on `list`, `check`, `status`, `stats` and `next`
(`internal/cli/recursive.go`) and `slicer snapshot` (`internal/snapshot`,
`internal/cli/snapshot.go`). `store.DiscoverAll` finds every project at or
below a directory, in path order, skipping dot directories, `node_modules` and
symlinked directories; the same handler then runs in each and its result is
collected, so a recursive read cannot differ from a single one. A snapshot is a
set of parts (items, goals, runs, status, health and optionally deps), each
with a revision (a hash of its value) and, where its files alone decide it, a
fingerprint of those files, so a `--since` caller's unchanged parts are not
read again. The parts are the command handlers' own JSON, collected over one
loaded state. Neither takes the project lock. Of the commands, only `snapshot`
prints the code-location warning so far. A fingerprint's file number is 0 on
platforms without a Unix `stat`. The `snapshot` parity scenario compares both.
S38 completes the TUI (`tui_wizard.py` and the rest of `tui.py`): the guided
wizard (`w`, and offered when the roadmap opens with no items), session-only
queue marks (`m`), relay roles (`R`), relay requests (`Q`), the relay board
(`b`) and the catalog (`C`). The wizard keeps its answers apart from the project
until the final save, which appends the items through `ops.ApplyOutline`, each
promoted to a slice, and renders under the same lock. That save also passes the
sibling worktrees' id floor (`ops.IDFloor`), which Python's wizard does not.
Relay roles and requests read the role matrix and write nothing. The board reads
the relay run ledger with `relayrun.ListRuns`, redraws on a 250 ms timer that
runs only while it is open and re-reads every two seconds. `Space` in the
catalog cites or uncites a record through `ops`.
The other internal packages contain
package documentation; their behavior will be ported in later slices.

The package map follows the Shape section of the Python slicer ARCHITECTURE.md.
Python paths below are relative to its `src/slicer/` directory.

| Go package | Python module | Port responsibility |
| --- | --- | --- |
| `internal/errors` | `errors.py` | Error codes and human-readable errors |
| `internal/output` | `cli_common.py`, `model.lean`, `cli._error_envelope` | JSON envelopes and lean emission |
| `internal/model` | `model.py` | Data structures and serialization |
| `internal/config` | `config.py` | Configuration and defaults |
| `internal/jsonio` | `jsonio.py` | Deterministic, atomic JSON I/O |
| `internal/ids` | `ids.py` | Identifier rules |
| `internal/pytext` | Python `str`, `repr`, `shlex.quote`, `fnmatch` and `datetime.fromisoformat` | Python string semantics the port must match (pure) |
| `internal/changelog` | `changelog.py` | Changelog entry files: parsing, the imported-name rule, the Unreleased layout and its split back into entries (pure) |
| `internal/unittestscan` | `unittest_scan.py` | The tests a `unittest discover` run would load, found by tokenizing Python files (read-only) |
| `internal/store` | `store.py` | Discovery and on-disk state layout |
| `internal/paths` | `paths.py` | Paths named in slice text (pure) |
| `internal/graph` | `graph.py` | Dependency edges |
| `internal/vcs` | `vcs.py` | Allowlisted Git operations |
| `internal/queries` | `queries.py` | Read-only ranking and readiness |
| `internal/snapshot` | `snapshot.py` | The dashboard view of one project: revisioned and fingerprinted parts (read-only) |
| `internal/outline` | `outline.py` | The `slicer import` outline parser (pure) |
| `internal/feedback` | `feedback.py` | The local feedback log, its reported-issues sidecar and the issue title and body |
| `internal/github` | `github.py` | The only reach of `gh`: two allowlisted argument forms, a missing `gh` as `external` |
| `internal/refs` | `refs.py` | `file:line` references in slice text: finding, checking and rewriting |
| `internal/roles` | `roles.py` | The relay role matrix, change sets and the environment-free resolve (pure) |
| `internal/relayrun` | `relayrun.py` | The relay-run ledger across worktrees: append under a lock with a local fallback, fold, derived state, owner questions, stats |
| `internal/merge` | `mergeindex.py`, `mergeslice.py`, `mergeroles.py` | The git merge drivers for `index.json`, slice files and `relay-roles.json`: they write only git's ours file |
| `internal/legacy` | `legacy.py` | The legacy markdown slice tree: parser, emitters and round-trip check (pure) |
| `internal/migrator` | `migrator.py`, `legacy.read_tree` | Reads a legacy tree and builds the roadmap and report from it (read-only) |
| `internal/ops` | `ops.py`, `land.py` (git checks), `migrator.write`, `cli_common._migrate_strict` (restore) | Single roadmap mutation path |
| `internal/render` | `render.py`, `templates.py` | Generated views, default templates and byte comparison |
| `internal/prose` | `prose.py`, `workflow.py`, the overridable prompt texts of `ai.py`, the prose and catalog reads of `cli_prose.py` | Prose blocks, previews, catalog selection, catalog kinds, the recommended workflow and the built-in prompts (pure) |
| `internal/ai` | `ai.py`, `cli_ai.py` | The agent-facing text: `ai instructions`, `--rest`, `build-roadmap`, `getting-started`, `relay`, `relay-orchestrator` and `skill`; the PreToolUse guard and the hooks snippet and merge (read-only: the guard checks for files and resolves symlinks, and reads no state). The Python text constants are generated into `internal/ai/prompts/` by `internal/ai/generate.py` |
| `internal/sync` | `sync.py` | Derived document lines |
| `internal/verify` | `verify.py` | Integrity verification |
| `internal/check` | `check.py` | Composition of render, sync and verify, and the advisory warnings |
| `internal/cli` | `cli.py` and `cli_*.py` | CLI entry, parsing and handlers |
| `internal/tui` | `tui.py`, `tui_style.py`, `tui_wizard.py` | The interactive terminal view; the only package that imports third-party code |

`cmd/slicer/main.go` is the executable entry point. `parity` is test support
only: it runs JSON scenarios through the Python slicer and slicer-go and
compares their output and `.slicer/` trees (see `parity/README.md`). Additional
Python modules listed in Shape are outside this scaffold.

As behavior is ported, JSON in the checkout remains canonical and generated
Markdown remains a projection that is never read back. Roadmap mutations go
through ops and store to jsonio; queries remain read-only. Check compares render
and sync output and composes verification without repairing state. The core uses
only the Go standard library; `internal/tui` alone imports Bubble Tea, Bubbles
and Lip Gloss.

Output uses the jsonio encoder throughout: ordinary JSON and error envelopes
have two-space indentation; lean payloads use compact separators. All JSON
ends with one newline and keeps object member order. Lean recursively drops
empty object fields, non-item nulls and redundant item metadata, preserves
array positions, `item: null` and opaque `note_pack` values, and supports
top-level fields whose empty or complete shape must survive filtering.
These helpers return bytes without writing streams or changing input values.

Exit statuses are 0 for success, 1 for a completed check reporting drift,
2 for deliberate usage, validation or nothing-to-do failures, and 3 for
`corrupt`, `locked`, `io`, `config` and `schema_too_new`. The error
envelope is `{"error":{"code":...,"message":...,"command":...}}`;
`command` is null before parsing. Optional file/line context is kept on
the Go error, outside this envelope. A usage error prints argparse's usage
and error lines to stderr; with `--json` among the options (before any
`--`) the envelope goes to stdout. Command handlers register per command path and decide per
invocation whether they write and so take the lock; they land with their
slices.
