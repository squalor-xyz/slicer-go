# How it works

slicer keeps a roadmap inside the repository it describes. An item is one row
of the roadmap. A slice is the written spec of an item: a unit of work small
enough to finish in one go.

## The .slicer directory

| Path | Content |
| --- | --- |
| `config.json` | The [configuration](configuration.md). |
| `index.json` | The catalog, prose, queue order and the id of each item, in order. |
| `items/ID.json` | One item's row, with its notes. |
| `slices/` | One JSON file per slice; done and retired ones in subfolders. |
| `log.jsonl` | The history, one line per change. |
| `relay-roles.json` | The [role matrix](agents.md#role-matrix), if any. |
| `templates/`, `prompts/` | Your overrides. |
| `render/` | Generated pages: `ROADMAP.md`, `ROADMAP.html`, `slices/ID.md`, `RELAY-ROLES.md`. |

The JSON files are the state. `render/` is generated from them and is never read
back. Change the state with slicer commands, not by editing the files.

The same state always produces the same bytes: JSON keys have a fixed order and
renders carry no timestamps.

## Rendering

`slicer render` writes `render/`. A command that changes state can do it too:

| Form | Behaviour |
| --- | --- |
| no flag | Save the change. Render later. |
| `--render` | Save, then render. If the render fails, the change stays and the exit status is 1. |
| `--render --strict` | Render first. Save only if the render succeeds. |

`done --render` and `land` always render first.

Most commands that change state first regenerate a stale render and say so on
stderr. During a git merge they are refused with `merge_in_progress`. The
exceptions:

- `land`, `refs --fix` and `ai relay --init-roles` are not refused during a
  merge and do not regenerate a stale render first.
- `next --start` is not refused either. It regenerates a stale render only when
  no merge is in progress.

## Locking

Commands that change state take the lock file `.slicer/lock`, so two of them
never write at once. A second one waits, then fails with code `locked` after
`SLICER_LOCK_TIMEOUT` seconds (default 5).

Windows has no such lock: do not run two writers at once there.

## Ranking

`next`, `list` and the TUI share one order:

1. Work in progress, then open items, then blocked and other items, then parked
   ones.
2. Within that, the declared release targets in their declared order.
3. Within a release target, the planned wave.
4. Then the effective score, highest first.
5. Ties keep the stored queue order, which `slicer move` and `slicer sort`
   change.

Items without a release target merge in by score.

An item's score is `importance * 10 + urgency`, each 1 to 3. An item inherits
the score of what depends on it, so a blocker of urgent work ranks as urgent.

## Dependencies and slivers

An item is blocked until everything it depends on is done. When
`satisfies_dependencies` is set, it names the statuses that count instead.

A sliver is a child item (`--parent`). A parent is blocked while it has
unsettled slivers, and `done` refuses it with `slivers_open`.

## Claims and actors

`slicer start` claims an item. The claim records who holds it. The name is the
first of:

1. `--owner`
2. `SLICER_CLAIM_OWNER`
3. `claim_owner` in the configuration
4. git `user.name`
5. the name of the worktree or project directory

`next` skips items that another git worktree has in work and this checkout has
not. With `--status` it also skips items that someone else has claimed.

## Lifecycle

| Command | Effect |
| --- | --- |
| `start` | Claims the item and marks it started. Review work becomes reviewing. |
| `release` | Drops the claim. The status stays. |
| `handoff` | Moves started work that has a slice to review and drops the claim. |
| `reject` | Sends review work back to open, or to the status named by `--to`. |
| `park`, `unpark` | Sets an item aside; returns it to open. |
| `done`, `land` | Marks the item done. `land` first requires its branch to be merged into `HEAD`. |
| `retire` | Withdraws the item. The id stays claimed. |

The status names come from the configuration. Each start of fresh work counts
an attempt, which `next --max-attempts` can cap.

## Check, sync and verify

| Command | Question it answers |
| --- | --- |
| `slicer check` | Is everything generated up to date, and is the roadmap sound? |
| `slicer sync` | Do the derived lines in my documents match the roadmap? |
| `slicer verify` | Is the state consistent, and does git history agree? |

`check` compares the renders and sync targets and runs the state checks of
`verify`, but not its git history checks. It never repairs anything. Its
findings are:

- stale render files, with the cause, and render files nothing produces;
- stale sync targets;
- problems, which fail the check, including broken changelog entry files and
  `slicer` examples in live slices that use flags slicer does not have;
- warnings, which do not: for example vague acceptance lines, empty required
  sections, missing paths or tests named in a Check line, a `git diff` in a
  Check line against `main`, `master`, `origin/main` or `origin/master` by name
  (it picks up commits main gains after the branch point; use `main...HEAD`),
  a `slicer` command in a live slice's Check that names a subcommand the
  running slicer lacks (the warning names the item, the command and, for a
  nested command, the subcommands its parent takes; for a top-level command, it
  points to `slicer --help`; a subcommand a slice adds warns until this slicer
  has it, unless its line is marked `[AFTER LAND]`),
  a directory named in
  Files that does not exist (unless its line says `(new)` or another Files path
  lies below it), a spec that says it needs no changelog entry while
  `changelog_path` is set, a slice whose Implement has no
  `slicer changelog add ID` line for its own id while `changelog_path` is set
  (the warning names the entry file to write; `start` prints both of these on
  stderr), an Implement section that names another live slice's id (whole
  word) while the slice does not depend on it, directly or through other
  slices (the warning gives the `slicer set ID --depends-on OTHER` fix), an
  Implement line that holds one of
  the eleven edit verbs (add, change, edit, update, delete, remove, rename, move,
  merge, write, replace; in any case, as a whole word, on the same line as the
  path) and backticks a path that the Not in this slice boundary backticks, or
  that lies under a directory the boundary backticks, even when Files lists it,
  or a path that Files does not cover when `files_section` is set (a line
  anchor, a leading `./`, a directory above the path or a file below a named
  directory count as covered; a path edited on two lines is reported once), a
  Not in this slice boundary that
  names an item a note on the same slice merged in (the item's title or short
  title is in the boundary and a note that is not retracted names its id, alone
  or in a range such as `S2-S4`), a slice file git does not track while its item
  is marked as having a slice (`git add` it in the same commit as
  `.slicer/items/ID.json`), a quoted list in a live slice whose last element
  differs from the line an anchored path on the same line cites, a Go list named
  in Implement whose literal copy sits in a same-package test file that Files
  does not name, or an id that collides with another worktree's.

A missing Check path that the root `.gitignore` ignores is reported as a setup
gap, not a wrong path: the line says to create the directory before the command
runs, and no line is given once the directory that holds it exists and a trailing-slash pattern in the root `.gitignore` ignores that directory. `check` reads only
the root `.gitignore`, and only plain names (at any depth), a trailing `/` for a
directory, a leading `/` anchored at the root and `*` within one segment.
A pattern without a trailing slash, such as `/*`, does not silence the paths under
the directories it matches. Nested `.gitignore` files, `!` negations and
`.git/info/exclude` are not read.
A path after `-flag=` in a Check command is read as a path.

A Check line is read as a command for these warnings, except in an Acceptance
block: a line starting with `Acceptance` (after an optional list marker) and
the lines after it up to a blank line are prose, and their backticked spans
are not judged.

The last line says what to do about a failure.

## Merging branches

Two branches can both change the roadmap. `slicer setup-git` prints the commands
that register slicer's merge drivers in a clone; run them once per clone.

| File | Merge |
| --- | --- |
| `index.json` | By item, record and note id; the larger id counter wins. In the split layout (schema 12) the rows are read from the item files of the merge base, `HEAD`, and the commit that git names for the merge: the `GITHEAD_` commit git gives the driver, or `MERGE_HEAD` when git gives none. `git merge` is tested end to end. Other operations (rebase, cherry-pick, stash) are not tested, and where git names no commit the split index is a conflict. The cross-item rules (dependencies, parents, citations, unique ids and filing keys) are checked here, but only when git calls this driver, which is when both sides changed `index.json`. A dependency that one side added and the other side's deletion removed can merge clean when only the other side changed `index.json`; `slicer verify` reports it afterwards. |
| `items/ID.json` | By field and note id, with the same rules as a row of the inline index (the `slicer-items` driver that `setup-git` prints). Edits to different fields merge; two edits to one field conflict. |
| slice files | By section heading and note text. |
| `relay-roles.json` | By row and rule id; an id both sides issued is reissued. |
| `render/` | Keeps one side. Render again afterwards. |

When both sides changed the same value, the merge stops with a conflict. In the split layout a conflict inside one item leaves the `index.json` header written clean and marks only that item's file. The driver still exits non-zero and names the conflict, so git keeps `index.json` in conflict until it is staged again after the item is resolved. A cross-item problem that the merge creates, such as a dependency cycle made by one edit on each side, is not a row conflict: the driver keeps the whole `index.json` with conflict markers and names the problem.

## Layout and migration

Schema 12 keeps each item in its own file: `index.json` lists the item ids in
order, and `items/ID.json` holds the row. A save rewrites only the files whose
content changed, so an edit to one item leaves the others' bytes and times as
they were.

An existing schema 11 index is read as it is. Its first save writes the split
layout and replaces the inline items in the same save; no separate command runs
the conversion. Users of Python slicer 1.24.0 cannot share the repository after
that save (decision adj 8).

The split layout keeps one file per id. An index that lists an id twice cannot
be saved, and an id that is not a usable file name stops a save: the save is
refused, no index is written and no slice file moves. `verify` still reports
both. A save deletes only the item files that the index it replaces listed. A
file that no index names, which a merge can leave, stays until someone removes
it, and `verify` reports it as `item file has no index row`.

A merge across the migration conflicts. When one side's `index.json` is still inline and the other's is split, the driver keeps both index texts whole behind one conflict. So does a merge whose common ancestor is still inline, as when two branches each migrated from it. Merge the open branches before the first save in the split layout.

A project made before the item driver existed needs `slicer setup-git
--attributes` once, which adds the `items/*.json` line to
`.slicer/.gitattributes`, and the `setup-git` commands in each clone, which
define `slicer-items`. Without the driver an item's two edits merge by git's
text merge.

## Platform notes

- Linux, macOS and Windows are supported; CI runs the tests on all three.
- Windows has no project lock (see [Locking](#locking)).
- On macOS, a save flushes to the disk itself (`F_FULLFSYNC`).
