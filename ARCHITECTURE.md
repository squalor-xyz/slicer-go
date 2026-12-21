# Architecture

Module: `github.com/squalor-xyz/slicer-go`.

This page describes how the code is put together. What each command does for a
user is in `docs/`:

- [Commands](docs/commands.md)
- [Configuration](docs/configuration.md)
- [How it works](docs/how-it-works.md)
- [Terminal view](docs/tui.md)
- [Import and migrate](docs/import.md)
- [Agents and relays](docs/agents.md)

## Purpose and invariants

slicer-go is a Go port of the Python slicer, a roadmap tool whose state lives in
the repository it describes. Where this page says "Python", it means that
program. The port matches its text, JSON, error codes and file bytes unless a
difference is stated.

- JSON in the checkout is the canonical state. Generated Markdown and HTML are a
  projection that is never read back.
- Output is deterministic: JSON keys and formatting have a fixed order, and
  renders carry no timestamps.
- Roadmap mutations go through `ops` and `store` to `jsonio`. `queries` is
  read-only.
- The parsers for outlines and legacy trees are pure: text in, values out.
- Import and migration are all or nothing.
- Check compares render and sync output and composes verification. It repairs
  nothing.
- Project-specific paths, statuses and headings come from configuration.
- The Git command allowlist is closed. slicer does not commit, push or tag.
- Error codes are the contract. Messages may change.
- The core uses only the Go standard library. `internal/tui` alone imports
  Bubble Tea, Bubbles and Lip Gloss.

## Package map

`cmd/slicer/main.go` is the executable entry point. The map follows the Shape
section of the Python slicer's ARCHITECTURE.md; Python paths are relative to its
`src/slicer/` directory.

| Go package | Python module | Responsibility |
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
| `internal/ai` | `ai.py`, `cli_ai.py` | The agent-facing text, the PreToolUse guard and the hooks snippet and merge (read-only) |
| `internal/sync` | `sync.py` | Derived document lines |
| `internal/verify` | `verify.py` | Integrity verification |
| `internal/check` | `check.py` | Composition of render, sync and verify, and the advisory warnings |
| `internal/cli` | `cli.py` and `cli_*.py` | CLI entry, parsing and handlers |
| `internal/tui` | `tui.py`, `tui_style.py`, `tui_wizard.py` | The interactive terminal view; the only package that imports third-party code |

The built-in overridable prompts are embedded from `internal/prose/prompts/`.
The text constants of `ai` are in `internal/ai/prompts/`, committed and edited
by hand. The `ai guard` reads no state: it only checks for
files and resolves symlinks.

## Command line

### Parsing and dispatch

`internal/cli` holds the whole command table of Python `cli_parser.py` (every
subcommand, nested subcommand, alias and flag name), an argparse-compatible
parser, `--version`, `--about` and the dispatcher. A command without a handler
answers `not_implemented`.

Handlers register per command path. Each decides, per invocation, whether it
writes and so takes the project lock. For handlers that Python wraps as
`_mutating`, the dispatcher also applies the `--strict` and `--check` rules and
buffers output under `--render --strict`. It ends such a mutation with
`rendered N file(s)`, or `saved, but render failed` and exit 1.

### Before a write

The dispatcher treats an invocation as a state change when its handler's
`ChangesState` says so, `init` included. During a git merge it refuses such an
invocation with `merge_in_progress`. A `config` read and `import --dry-run` do
not count as changes.

The refusal is checked before the lock and again under it. A `config` write is
refused only under it, after the lock file exists, as in Python.

A locked state change then regenerates a stale render and prints
`regenerated stale render files before this write` on stderr:

- A plan that fails with `state`, `config`, `corrupt`, `io` or `schema_too_new`
  is left alone silently, as Python's `_heal_render` does.
- A render error, or a compare or write failure, prints a warning.

Some writing invocations have no `ChangesState`:

- `next --start` locks but is not refused. It heals unless a merge is in
  progress.
- `land`, `refs --fix` and `ai relay --init-roles` lock but are neither refused
  nor healed first.
- `issues-pull` fetches first, then locks, refuses and heals by itself.

### Output, errors and exit statuses

All JSON comes from the `jsonio` encoder, keeps object member order and ends
with one newline. Ordinary JSON and error envelopes are indented two spaces;
lean payloads are compact.

Lean output recursively drops empty object fields, nulls other than the item and
redundant item metadata. It keeps array positions, `item: null`, opaque
`note_pack` values and the top-level fields whose empty or complete shape must
survive. The helpers return bytes; they write no stream and change no input.

| Status | Meaning |
| --- | --- |
| 0 | Success |
| 1 | A completed check reporting drift |
| 2 | Deliberate usage, validation or nothing-to-do failure |
| 3 | `corrupt`, `locked`, `io`, `config` or `schema_too_new` |

The error envelope is
`{"error":{"code":...,"message":...,"command":...}}`. `command` is null before
parsing. Optional file and line context stays on the Go error, outside the
envelope.

A usage error prints argparse's usage and error lines to stderr. With `--json`
among the options, before any `--`, the envelope goes to stdout.

## State and the single write path

### Layout and reading

`store` finds the project upward from the working directory or `--root`, owns
the `.slicer/` layout, puts a slice file in the folder its status names, loads
slices lazily with Python's lookup rules, and stages writes. In the split
layout (schema 12) `index.json` names the items and each row is in
`items/ID.json`; `store.WriteIndex` rewrites only the files whose bytes change.

`jsonio` encodes ordered JSON identically to Python, decodes keeping member
order, writes files atomically and durably, and appends to JSONL logs. Its state
and JSONL readers report `corrupt` with Python's error text.

`config` holds the typed configuration with the schema 5 defaults, identical in
bytes to Python `slicer init`. It loads older schemas with their historical
defaults and back-filled status roles, validates with Python's messages, maps
statuses to folders, and does the dotted get, set and unset, which patch the
raw file.

### The write path

`ops.RenderGated` is the single mutation path:

| Mode | Behaviour |
| --- | --- |
| No `--render` | Save |
| `--render` | Save, then render |
| `--render --strict`, and `done --render` | Stage the writes, render from the mutated state, commit only if the render succeeded |

A failed strict render leaves state and `render/` untouched. Template, prompt,
`config.json` and role-matrix writes are staged with the index, so the render
uses the proposed text.

A cite, template, prompt or config write that would change nothing writes, logs
and renders nothing.

History lines carry Python's fields in Python's order with a UTC timestamp.
`--owner` and `SLICER_CLAIM_OWNER` name the actor.

### Locking

Writers take a flock on `.slicer/lock`, with a timeout. On Windows it is a
no-op.

### Ids

`ids` checks ids and allocates them from the `next_id` high-water mark. It
refuses a reused id, a case-only clash and a lowered `next_id`, and allows a
prefix change only in letter case. `next-id` includes sibling worktrees'
counters. In a linked worktree, `add` and `import` draw a provisional id
instead (`ids.Provisional`: the prefix, an underscore and 6 hex digits), which
`next_id` does not count. `ops.SetIDPrefix` writes the index, `id.prefix` in
`config.json` and one history line. `ops.Renumber` (`slicer renumber`) gives
each provisional id (`ids.IsProvisional`) the next official id and rewrites
the references to it that `docs/commands.md` lists, inside `.slicer/`
as whole ids (`ids.RewriteMentions`): index links and texts (findings, trees,
item reasons, readiness notes and note retraction reasons included), slice ids,
files and text, and readiness digests of the rewritten specs. It appends one
`renumber` history line per item. Goals, non-goals, the preamble, epilogue,
catalog, release target headings, intros and outros, and old history lines keep
the old id.

### Render

`render` has the `{{key}}` expander, the embedded default templates and the
generators for `ROADMAP.md`, `ROADMAP.html`, the per-slice Markdown and
`RELAY-ROLES.md` (only when the project has a role matrix). The output is
identical in bytes to Python's.

Each generated file carries a banner with the render format. Planning, comparing
and writing are separate steps, so `check` reuses the first two. Orphaned files
are deleted, but a file without the banner is kept.

## Read commands and ranking

### Shared reads

| Package | Provides |
| --- | --- |
| `graph` | Dangling dependencies, cycles, shortest paths, dependents, the mermaid diagram, `blocked_by` (including a parent's unsettled slivers), fixed-point effective scores, wave conflicts |
| `queries` | Ranking, the `next` pool, find, path overlap, live spec gaps, slivers, note packs, parallel sets, sibling-worktree work |
| `model` | Display title, item and catalog lookup, records of a kind, release-target keys, score, quadrant, effort order, the log line |
| `render` | `RenderSlice`, `HeaderLines` and `Citations`, for `show` |
| `pytext` | `str.isspace`, `strip`, `split`, `repr`, `shlex.quote` and casefold |

`list`, `find`, `deps`, `next` and `status` share one sibling-worktree reader
(`queries.SiblingWork`) and one display title (`model.Item.DisplayTitle`).
`roles` and `queries` share `pytext.Casefold`, since `roles` sits below
`queries`.

### Ranking

`next`, `list` and the TUI share one ranking: tier, declared release target,
planned wave, effective score, queue order.

The `next` pool skips held, blocked, unspecified, capped, sibling-held and
claimed items. It yields one pickup at an offset, or a batch in dependency
order. With nothing eligible, `next` exits 2 with a null item and what is
blocked.

### Prose and configuration reads

`prose` is pure and serves `goals`, `prose list`, `prose show`, `catalog list`,
`catalog show` and `recommended-workflow`. The last prints the embedded
`generic-recommended-project-workflow.md` unchanged. `goals` drops the prose's
trailing newlines. `config` without a value reads `config.json` alone.

### Recursive reads and snapshot

`store.DiscoverAll` finds every project at or below a directory, in path order,
skipping dot directories, `node_modules` and symlinked directories. The ordinary
handler runs in each and its result is collected, so a recursive read cannot
differ from a single one.

A snapshot is a set of parts: items, goals, runs, status, health and optionally
deps. The parts are the command handlers' own JSON over one loaded state.

Each part has a revision, a hash of its value. Where its files alone decide it,
it also has a fingerprint of those files, so unchanged parts are not read again
for a `--since` caller. A fingerprint's file number is 0 on platforms without a
Unix `stat`.

Neither recursive reads nor snapshot takes the project lock.

## Mutations and lifecycle

The handlers are in `internal/cli`; the changes are in `internal/ops`.

| Area | Code | Notes |
| --- | --- | --- |
| Item fields | `ops/items.go` | `add`, `set`, `move`, `sort`; Python's validation codes and history notes; filing-key retries |
| Lifecycle | `ops/lifecycle.go` | Claims, owners, attempts, slice-file moves between folders |
| Removal | `ops/remove.go`, `queries/removal.go` | A strict render deletes the slice file only after it succeeded |
| Slice text | `ops/slice.go`, `refs` | `ready` records the spec digest; `refs --fix` rewrites through the ordinary edit path |
| Prose, catalog, templates, prompts, config | `ops/text.go` | Catalog ids come from the catalog's own counter |
| Import | `outline`, `ops/import.go` | See below |

### Lifecycle rules

- `start` warns on stderr when another worktree or branch names the id, and
  still claims it locally. It keeps an existing claim.
- `handoff` accepts review work. `handoff_requires_note_kind` is enforced.
- `start`, `handoff` and `park` refuse when the project declares no started,
  review or parked status.
- Unfinished slivers refuse `done` with `slivers_open`.
- `land` runs `ops.CheckLanding`, then asks `relayrun.ListRuns` for an active
  run on the item (`run_active`), then calls `ops.Done`.
- `land` prints the git commands left to run and never runs them. It then runs
  `check` on the landed state, silent when that passes.

### Import

The outline parser is pure and reports unreadable text as code `outline` with
its line. Every problem is collected and the whole outline refused before
anything is written. `--dry-run` prints the same census as an import.

Slice files are written before the index. A failure there removes the slice
files that the import created. History follows the index, so a history failure
is code `io` saying the items were saved.

The apply options that only Python's other callers use (`promote_all`,
`replace_preamble`) are not ported.

### Changelog

The text logic is the pure `changelog` package: entry bytes, category order
(highest item id first, imported `entry-NNN` last), finding and replacing the
section by its heading, and splitting it back into entries. `ops` reads and
writes the files through `jsonio.WriteAtomic`.

Every refusal comes before a write, and a failed import removes the entry files
it made. These commands change no tracking state: they take the project lock,
for a dry run too, but are not refused during a merge and do not heal the
render. The missing-entry lines of `handoff` and `land` come from
`ops.ChangelogMissingEntries`.

### Feedback and GitHub issues

`.slicer/feedback.md` is a gitignored use log, never parsed back into the
roadmap and never rendered. Writing it takes the project lock but touches no
index, history or render.

`feedback-report` records each filed entry in the gitignored
`.slicer/feedback-reported.json` under the sha256 of its header and body. It
does so only if the entry still hashes to what was sent. An entry edited while
`gh` ran is reported as unmarked and may be filed again.

`gh` is reached only through `internal/github`. Its allowlist accepts two exact
forms and refuses anything else with `state`; a missing `gh` is `external`:

- `issue create --repo R --title T --body-file P`
- `issue list --repo R --state open --limit N --json number,title,url`

Neither command holds the project lock while `gh` runs. `issues-pull` fetches,
takes the lock, refuses a merge, reloads, and files one unscored open item per
issue through `ops.PullIssues`. The key `github:REPO#N` makes a second pull
reuse the item in any status.

## Check, sync and verify

`check` composes the render comparison, `sync` and the offline part of
`verify`, then adds advisory warnings. `--check` after a mutation, and `land`,
run the same report (`postCheck`).

A stale render file has a cause in `stale_render_details`: `missing`,
`renderer_format`, `unknown_provenance`, `conflict_markers` or `content`, with
`stale_render_kind` beside it. `--diff` adds a unified diff (`render.Unified`, a
port of difflib). The closing line names the steps that clear the failures.

Problems include the changelog entry problems (`ops.ChangelogProblems`) and
`slicer` examples in live slices whose flags the parser rejects.

Warnings, in no case failures:

- New ids that collide with a sibling worktree's by letter case or title. An id
  both checkouts inherited from their merge base is one retitled item.
- A leftover `relay-roles.md`, and prompt files.
- Vague Check and Failing tests sections.
- Paths, test names and commands in Check lines that do not hold up.
- `slicer` commands in a live slice's Check that name a subcommand the command
  table lacks (`sliceSubcommandWarnings`, which parses each with `parseKnown`
  and reads `UsageError.BadSubcommand` and `UsageError.Choices`; the command
  lines come from `check.CommandsNow`).
- A `.slicer/.gitignore` that lacks lines (`ops.MissingGitignoreLines`).
- Changelog spec lines that add an entry by hand or quote `--text` wrongly.
- Check-line unittest counts that the tree's tests contradict.
- Empty required sections and Files anchors.
- An Implement section that names another live slice's id as a whole word
  when the slice does not reach it through `depends_on`
  (`ImplementDependencyWarnings`, using `graph.Reaches`).
- Last, a `relay_contract` pin that differs from the served contract
  (`prose.PinMismatch`).

`promote` prints the `warn:` lines of `check` for the new slice.

Go has no Python parser, so `unittestscan` tokenizes the test files and follows
imports and inheritance. A module it cannot read statically makes the count
unknown, and there is no warning.

## Relay roles and the relay-run ledger

### Role matrix

The matrix is `.slicer/relay-roles.json`, schema 3. A schema 1 or 2 file loads
as it is and the next write stamps 3. It holds rows with their conditions,
rules, and the id counters, so an id is never issued twice.

`apply` runs a change set of steps, or a `replace` of the whole matrix from
which the steps are derived. Every problem is reported, naming its step, and
nothing is written. A wrong `expect` revision is `stale_revision`.

`recommend` is read-only, built on `roles.Resolve`: an override, then the
preferred agent, then matrix order. `init --relay-roles` writes the example
matrix after the project.

### Relay-run ledger

The ledger is an append-only JSONL file of `begin`, `step` and `end` events,
wire version 1. `relayrun` is the only code that reads or writes it, and `ops`
does not import it.

It lives at `<git common dir>/slicer/relay-runs.jsonl` when the project root is
a worktree root, so all worktrees write one ledger. Its lock file,
`relay-runs.lock`, uses the same flock as the Python writers. Otherwise the
ledger is `.slicer/relay-runs.jsonl`.

When the shared ledger or its lock cannot be written, as in a sandbox with a
read-only main `.git`, the event goes to the checkout's own ledger under the
project lock. Its step and question ids carry a hash of the checkout path, so
two fallbacks cannot collide. `end` copies the run's local events to the shared
ledger.

Readers fold the shared ledger and every worktree's ledger into runs, steps and
questions:

- Events sort by time, with a run's `begin` first.
- A byte-identical duplicate, compared with its keys sorted, is dropped.
- A torn last line is ignored.
- A ledger from a newer schema is refused with `schema_too_new`.

Active, stale (30 minutes with no event) and ended are derived from a clock
passed in, never stored. A step waiting on someone keeps its run active.

## Git merge drivers and migrate

### Merge drivers

A driver takes git's base, ours and theirs files and writes the result into
ours. It takes no lock and runs during a merge. Drivers read no project state
or configuration, with one exception: `merge-index` on a split index (schema 12)
reads the item files of the base, ours and theirs commits from the project that
`%P` names, and resolves the theirs commit from `GITHEAD_`, else `MERGE_HEAD`.

| Driver | Merges | On conflict |
| --- | --- | --- |
| `merge-index` | Items, catalog records and note records by id; a readiness attestation stays whole; the largest `next_id` wins. A split index (schema 12) is merged from the item files of the merge base, `HEAD` and the commit git names for the merge (`GITHEAD_`, else `MERGE_HEAD`), and conflicts when git names none | Exit 1. A conflict inside one item row leaves the split header clean and marks that item's file; any other conflict, or a broken cross-item rule, keeps conflict markers in ours |
| `merge-item` | One item's row (`items/ID.json`): fields by name, notes by id, readiness whole, as a row of the inline index | Exit 1 with conflict markers in ours |
| `merge-slice` | Sections by heading, notes by text | `merge_conflict`, ours unchanged |
| `merge-relay-roles` | Rows and rules by id, reading every input at the current schema; an id both sides issued gets a fresh one | `merge_conflict`, ours unchanged |

`merge-index` conflicts when both sides changed one value (such as
`items/ID/readiness`) or the merge would break something no input already had.
An input that is not a readable index gets a `git merge-file` of the texts,
never reported clean.

`setup-git` prints per-clone commands. `--attributes` does write: it rewrites
`.slicer/.gitattributes` and adds missing `.gitignore` lines under the project
lock, and is refused during a merge.

### Migrate

`migrate` writes the tracking directory of `--root` itself, never of a project
above it. When that directory already has a config, it holds its lock, for a
dry run too.

- `legacy` parses an index and a slice file and emits them again, with no I/O.
  The emitters are not a command.
- `migrator` reads the tree. Unless every parsed file emits the same bytes, it
  refuses with `legacy_format` and shows the start of a diff. It collects every
  other problem, and then nothing is written.
- `ops.Migrate` writes config, index, default templates and slices, and records
  no history.

Under `--render --strict`, `ops.Restoring` snapshots `.slicer/`. If the write or
the render fails, it puts the snapshot back, or removes the directory the run
created. A refused tree then prints nothing.

## Terminal view

`internal/tui` is a Bubble Tea model; its tests drive `Update` and `View`
directly. It reads through `store` and `queries` and changes the roadmap only
through `ops`.

Opening it takes no lock. Each write takes the lock without waiting, reads the
state again, refuses during a merge and heals a stale render first. Python
instead writes unlocked from the state it holds. `d` uses `ops.Done`, which
records the actor, and `r` renders as `slicer render` does.

The wizard keeps its answers apart from the project until the final save, which
appends the items through `ops.ApplyOutline`, each promoted to a slice, and
renders under the same lock. It passes the sibling worktrees' id floor
(`ops.IDFloor`), which Python's wizard does not.

The relay-role and relay-request screens read the matrix and write nothing. The
board reads the ledger with `relayrun.ListRuns`, redraws on a 250 ms timer that
runs only while it is open, and re-reads every two seconds. `Space` in the
catalog cites or uncites through `ops`.

## Platform notes

- CI runs vet and tests on Linux, macOS and Windows.
- Windows has no flock: the project lock does nothing there.
- On macOS, durable writes use `F_FULLFSYNC`.
- Without a Unix `stat`, snapshot fingerprints use file number 0.
