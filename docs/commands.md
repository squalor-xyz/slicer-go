# Commands

```text
slicer [--root DIR] COMMAND [arguments]
```

Without `--root`, a command looks for `.slicer/config.json` in the working
directory and then in each directory above it. In a git worktree, slicer reads
the worktree's own tracking, because the worktree has its own `.slicer/`. Run
slicer from inside the worktree, or pass the worktree path as `--root`. Naming
the main checkout as `--root` reads main's tracking, not the branch's.

Other pages: [configuration](configuration.md), [how it works](how-it-works.md),
[TUI](tui.md), [import and migrate](import.md),
[agents and relays](agents.md).

## Common options

| Option | Effect |
| --- | --- |
| `--root DIR` | Start the project search at `DIR`. |
| `--json` | Print JSON instead of text. |
| `--lean` | With `--json`, print compact JSON without empty fields and redundant item metadata. |
| `--render` | On a command that changes state, render after saving. |
| `--strict` | With `--render`, render first and save only if the render succeeds. |
| `--check` | On a command that changes state, with `--render`: run `slicer check` on the result. |
| `-r`, `--recursive` | On `list`, `next`, `status`, `stats`, `check` and `snapshot`, run in every project below the start directory. |

`plan-parallel`, `list`, `deps`, `find`, `show`, `sections`, `stats`, `status` and
`log` only read: they refuse `--render` and `--strict` with a usage error (exit
status 2) that names the flag to drop and the command to run without it. Other
commands that only read, such as `check` and `goals`, refuse them with the usage
error alone.

Not every command takes every option. `--pass` is the deprecated name of
`--release-target`. An unambiguous prefix of a long option is accepted.

`slicer --version` prints `slicer` and the version. `slicer --about` prints the
name, the version, a description and where to report problems. A release build
carries the release version; a build from source without the release flags
prints `0.0.0-dev` (see [RELEASING.md](../RELEASING.md)).

## Output, errors and exit statuses

| Status | Meaning |
| --- | --- |
| 0 | Success. |
| 1 | A check or merge driver reports problems, an import or migration is refused for them, or a change was saved but its render or check failed. |
| 2 | Usage or validation error, or nothing to do. |
| 3 | `corrupt`, `locked`, `io`, `config` or `schema_too_new`. |

An error prints `slicer: MESSAGE` on stderr. With `--json` it also prints
`{"error": {"code": ..., "message": ..., "command": ...}}` on stdout. Scripts
should match the `code`: messages may change.

## Differences from the Python slicer

- Help wording is not carried over. `-h` prints the usage line and the bare
  names of the arguments and options.
- Of all the commands, only `slicer snapshot` prints the warning about where
  slicer's own code runs from.
- The [TUI](tui.md#writing) takes the project lock for each write.

## Set up a project

| Command | What it does |
| --- | --- |
| `slicer init` | Create `.slicer/` in `--root` or the working directory. |
| `slicer setup-git` | Print the `git config` commands that enable the merge drivers. |
| `slicer merge-index` | Git merge driver for `.slicer/index.json`. |
| `slicer merge-slice` | Git merge driver for slice files. |
| `slicer merge-item` | Git merge driver for an item's file, `.slicer/items/ID.json`, in the split layout. |
| `slicer merge-relay-roles` | Git merge driver for `.slicer/relay-roles.json`. |
| `slicer import` | Add items from an outline file; see [import](import.md). |
| `slicer migrate` | Convert a legacy markdown slice tree; see [migrate](import.md#migrate). |

`init` takes `--id-prefix`, `--id-width`, `--id` (the first id), `--relay-roles`
(write the example role matrix) and `--force`. In a git work tree it also prints
the merge-driver setup.

`setup-git --hook` prints a post-merge hook. The hook runs `slicer check`,
re-renders when only the roadmap render is stale, and otherwise says what to do.
`setup-git --attributes` rewrites `.slicer/.gitattributes` and adds missing
lines to `.slicer/.gitignore`.

A merge driver takes the base, ours and theirs files and writes the result into
ours; see [merging](how-it-works.md#merging-branches).

## Read the roadmap

| Command | What it shows |
| --- | --- |
| `slicer next` | The next item to work on. |
| `slicer plan-parallel` | Sets of items that can run at the same time. |
| `slicer next-id` | The next official id. In a linked worktree `add` files a provisional id instead. |
| `slicer list` | The queue, in priority order. |
| `slicer show` | One item with its slice. |
| `slicer find` | Items matching a pattern. |
| `slicer deps` | Dependencies of one item, or the unblocked open items. |
| `slicer sections` | The configured section names, required ones marked. |
| `slicer status` | The next pickup, progress, blocked and skipped items. |
| `slicer stats` | Completion and counts by status, size, tree and release target. |
| `slicer log` | History, newest first; `--oldest-first` shows the kept entries oldest first (after `--limit`). |
| `slicer goals` | The goals text with its goal and non-goal records. |

[Ranking](how-it-works.md#ranking) explains the priority order.

### next

- Choose: `-n N` (skip N picks), `--tree`, `--size`, `--flag PATTERN`,
  `--no-flag PATTERN`, `--max-attempts N`, `--status` (the review queue or a
  custom status).
- Batch: `--batch K`, with `--disjoint` for items whose files do not overlap.
- Content: `--ready` (a bounded pickup with `--section NAME` and
  `--notes-kind`), `--path`, or `--show` (the pick with its whole slice).
- Note packs: `--min-trust` and `--notes-budget N`, with `--ready`.
- Claim: `--start` starts the pick for `--owner`; `--render` and `--strict`
  apply to that start. With a custom `--status`, `--start` claims the pick and
  leaves its status alone; `--start-to KEY` also moves it to that status.

The output names what was skipped and why: held, capped, unknown files,
unspecified, in work in another worktree, and, with `--status`, claimed by
someone else. When nothing is eligible it exits 2 and lists what is blocked.

### plan-parallel

Splits the pool of `next`, blocked items included, into sets of up to `--width`
items (default 4). An item joins the first set where its dependencies are in
earlier sets or already started and its files overlap nothing in the set. It
takes `--tree`, `--size`, `--flag`, `--no-flag` and `--max-attempts`.

Each row says why the item is not in an earlier set. Started items are listed as
in flight, and their files stay out of the first set. Paths in `overlap_ignore`
never count.

It needs `files_section` in the [configuration](configuration.md), and fails
with code `usage` without it. It writes nothing and exits 2 when there is no
set. The JSON key `waves` holds these sets; they are not the planned waves,
which show in `wave_conflicts`.

### stats

Only `done_status` counts as done, retired items stay in the total, and the
percentage rounds half to even. Counts are listed most frequent first; each
tree's statuses keep the order in which its items first show them. In JSON,
`by_pass` is the old name of `by_release_target`.

### list

Done and retired items are hidden unless `--all` or `--status` asks for them.

- Views: `--status` (repeatable), `--in-work`, `--review`, `--all`, `--held`.
- Filters: `--tree`, `--flag`, `--release-target`, `--wave N`, `--parent ID`,
  `--discovered-from ID`, `--touching PATH` (repeatable; an item whose Files
  name the path or a path under it; needs `files_section`).
- Order: `--sort score` or `--sort effort` instead of priority order.
- `--json --envelope` adds the items that only a sibling worktree has.

A `!` marks a blocked item, and a legend says so. The last lines count the
hidden items. Items in work in another git worktree are shown too: a `wt:NAME`
claim names the worktree.

### show, find, deps and log

- `show ID`: `--section NAME` (repeatable) prints those sections only;
  `--context` adds title, dependencies and boundary to them. `--notes-kind`,
  `--min-trust` and `--notes-budget` select notes.
- `find PATTERN`: searches `id`, `title`, `short_title`, `findings`, `body` and
  `notes` (the note text `show` displays); `--in` names a comma-separated
  subset. `--title-exact TITLE` matches a whole title instead.
- `deps [ID]`: `--format mermaid` prints a diagram; `--overlap ID ID ...`
  prints the files each pair of items shares.
- `log`: `--item`, `--action` and `--by` (all repeatable), `--since` and
  `--until` (ISO 8601 with a time zone), `--limit` (default 20), and
  `--oldest-first` (reverses the kept entries, after `--limit`).
- `goals --retired` includes retired records.

A note pack picks notes by trust, then newest first, within `--notes-budget`
characters. It leaves out retracted, wrong-kind, expired and under-trusted notes
and reports the choice as `note_pack`. A note's `--stale-after` date matters
only to a note pack.

### Recursive reads

With `-r`, text output heads each project with `== PATH ==`. JSON output is
`{"projects": [{"path", "exit", "result"}]}`, with `error` in place of `result`
for a project that failed. The exit status is the worst one. `next -r` refuses
`--start`, `--render`, `--owner` and `--start-to`.

## Add and change items

| Command | What it does |
| --- | --- |
| `slicer add` | Add an item. |
| `slicer set` | Change fields of one or more items. |
| `slicer move` | Move an item: `--before ID`, `--after ID` or `--to N`. |
| `slicer sort` | Sort the stored queue: `--by score` or `--by effort`. |
| `slicer id-prefix` | Print the id prefix, or change its letter case. |
| `slicer renumber` | Give each provisional id its official id and rewrite the references to it. `--dry-run` previews. |
| `slicer remove` | Retire (`--reason`) or delete (`--purge`) an item. |
| `slicer retire` | Retire an item with `--reason`. |

`add TITLE` takes the fields `--short-title`, `--size`, `--tree`, `--findings`,
`--status`, `--release-target`, `--wave`, `--importance`, `--urgency`,
`--effort`, `--depends-on`, `--parent`, `--discovered-from` and `--id`.

- `--section NAME` with `--text`, `--file` or `--stdin` starts the slice.
- `--key KEY` makes a retry safe: a second `add` with the same key changes
  nothing.
- `--print-id` prints only the id.
- `--id` is refused with `id_taken_elsewhere` when another git worktree has
  filed that id, or `case_collision` when only the letter case differs.

In a linked git worktree, `add` and `import` give a new item a provisional id
when `--id` is left out: the id prefix, an underscore and 6 random lowercase hex
digits, such as `S_3f9a2c`, so two worktrees cannot file the same number. The
main checkout, a project that is not in git and a directory below a worktree's
top keep numbered ids. `--id` is taken as given in every checkout.
`import --dry-run` shows `S_??????` for each new entry. A provisional id stays
until a later renumber gives it its official number.

`set ID...` takes the same fields plus `--title`, `--group`, `--attempts`,
`--flag`, `--add-flag`, `--remove-flag`, `--no-flags` and `--no-effort`. The id
`-` reads ids from stdin.

`id-prefix` changes only the letter case of the prefix. `--dry-run` previews.

`renumber` gives each provisional id from the paragraph above the next free
official id, in index order. Inside `.slicer/` it rewrites the references to the
old id listed here, as whole ids only (`S_3f9a2c` is not inside `S_3f9a2cd`):
the item's id, dependencies, parent and discovered-from links; the item's
titles, short titles, reason, readiness note, findings, trees, note texts and
note retraction reasons; and each slice's id, file name, title, lead, section
headings and bodies, notes, boundary, and depends, findings and trees notes.
Everything else keeps the old id: goals, non-goals, the preamble, the epilogue,
the catalog, the release target headings, intros and outros.
`log.jsonl` is append-only: old lines stay, and each renumbered item gains one
`renumber` line from the old id to the new. An item whose spec was ready stays
ready: its readiness digest is re-stamped to the rewritten spec. Ids outside
`.slicer/`, such as commit messages and adj references, keep the provisional
id. `--dry-run` prints the pairs and changes nothing.

A retired item keeps its id. A purge frees the id only when it was the newest
one, no item was discovered from it, it has no slivers and no commit subject
names it. Dependents, slivers and a done item block removal, and items
discovered from it block a purge, until `--force`. `--dry-run` previews.

A purge's JSON says whether the id was freed and why (`id_freed`, `reason`).
slicer never writes the git index, so in a work tree a retire reminds you on
stderr to stage the moved slice file.

## Slice text and notes

| Command | What it does |
| --- | --- |
| `slicer promote` | Give an item a slice file. |
| `slicer edit` | Replace a section, the lead or the scope boundary. One section per call; a repeated `--section`, `--text` or `--file` is refused. |
| `slicer decide` | Record the owner's answer on a held item and clear its hold flags. |
| `slicer ready` | Record that the spec was checked (`--by NAME`, `--note`). |
| `slicer refs` | Check the `file:line` references in slice text. |
| `slicer note` | Add a note to an item. |
| `slicer note-verify` | Mark a note verified. |
| `slicer note-attest` | Mark a note verified by a named person. |
| `slicer note-retract` | Mark a note wrong, with a reason. |

- `promote ID` seeds the configured sections, or reads a one-item
  [outline](import.md#outline-format) from `--file` or `--stdin`. `--boundary`
  sets the scope boundary and `--force` promotes again. It prints `warn:` lines
  for a weak spec, including, while `changelog_path` is set, a changelog step
  that is missing from Implement or opted out in the spec.
- `edit ID` needs exactly one of `--section NAME`, `--lead` or `--boundary`.
  `--append` adds to a section.
- `edit`, `decide` and `note` read `--text`, `--file` or `--stdin`, and
  otherwise open `$EDITOR`. `--text` is taken literally, so for a body that
  contains an apostrophe or other shell-hostile characters pass it on `--stdin`
  (for example from a heredoc) or with `--file`.
- `note` takes `--kind`, `--owner` and `--stale-after`.
- `note-verify`, `note-attest` and `note-retract` need `--note-id`.
  `note-attest` needs `--owner`, and `note-retract` needs `--reason`.
- `refs [ID...]` checks every unfinished item when no id is given. It exits 1
  while a reference needs attention. `--fix` rewrites references that moved.
  A reference is anchored by the nearest backticked name before it on the same
  line, but only when the text between them is joined: spaces, parentheses,
  commas, colons, and at most one word `at` or `in`. For example
  "`OpenAsync` (`Open.cs:60`)" is anchored, while "`Pen` then `a.py:1`" is not.
  A reference with no anchor is unanchored and needs no attention. A joined
  name is always checked, so when a backticked name is not meant as an anchor,
  drop its backticks or mark the line with `<!-- example -->`.
  A path that leaves the project root is reported as `outside_root`: it is not
  read, and it does not make `refs` exit 1. A sibling repository is written as
  `../REPO/PATH`, as in `../slicer/docs/commands.md`; a bare path always means a
  file of this project.

## Lifecycle

| Command | What it does |
| --- | --- |
| `slicer start` | Claim an item and mark it started. |
| `slicer release` | Drop the claim. |
| `slicer handoff` | Move started work to review. |
| `slicer reject` | Send reviewed work back (`--note` required, `--to` picks the status). |
| `slicer park` | Set an item aside. |
| `slicer unpark` | Reopen a parked item. |
| `slicer done` | Mark an item done. |
| `slicer land` | Mark a branch's item done and print the git commands left to run. |

All but `land` take one or more ids, or `-` to read ids from stdin. `--owner`
names who acts; see [claims](how-it-works.md#claims-and-actors).

- `start` warns when another worktree or branch also names the id, and keeps an
  existing claim. While `changelog_path` is set, it also writes a `warn:` line
  to stderr for each started slice whose Implement has no `slicer changelog add
  ID` line, or whose spec says it needs no changelog entry. If the slices
  cannot be read, it writes one `warn: changelog step not checked` line
  instead. The start is not refused, and stdout is unchanged.
- `start`, when it changes a status or a claim, prints one stderr line naming
  the tracking files it wrote, in write order, as expected tracking changes: a
  slice file it moved, such as `.slicer/slices/S04.json`, then each item file,
  such as `.slicer/items/S01.json`, then the index header only when its bytes
  change, and `.slicer/log.jsonl` last. It prints none when it changes nothing.
- A command that needs a status the project does not declare is refused.
- `done` is refused with `slivers_open` while a sliver is unfinished.
- `done --render` always renders before it saves.
- `land ID --branch NAME --note TEXT` requires the branch to be merged into
  `HEAD`, and refuses with `run_active` while a relay run on the item is active.
  It renders before it saves and runs `slicer check` on the result. It prints
  the git commands left to run and does not run them.

## Render, sync and check

| Command | What it does |
| --- | --- |
| `slicer render` | Write `.slicer/render/`. |
| `slicer sync` | Update the derived lines in the configured documents. |
| `slicer verify` | Check the integrity of the state and its history in git. |
| `slicer check` | Report stale renders, stale sync targets, problems and warnings. `--item ID` keeps only that item's warnings. `--summary` prints one count line per item in place of each warning. `--errors-only` drops the warning lines. Warns when a note of a live slice names a test its Failing tests section does not list, or holds a `scope_words` phrase its Implement section does not. With `files_section` set, also warns about a live slice whose Failing tests and Files sections disagree on test files: before review, a `_test.go` path that Failing tests names and Files does not, or else a named Go test while Files names no `_test.go` path; at review, a named Go test that no `_test.go` file listed in Files defines. A list line made only of `bash -c` and a quoted script, optionally marked [AFTER LAND], is read as a command outside the Acceptance block, without backticks or a fence. Warns when a live slice's Check text line, outside fences and the Acceptance block, holds two or more backticked commands, since a runner such as ork runs only the first. Warns when a live slice's Check command names a literal test name that its Failing tests section does not list: for `go test -run` with no `-bench` word, when no test, fuzz or example function in a `_test.go` file contains it; for `-k`, other `-run` commands and `-bench` runs, when no file in the tree holds it. Warns "is not a command" when a backticked span outside the Acceptance block, or a fenced code line that is not a `#` comment, of a live slice's Check starts with a word shaped like a key, flag or file name that is not on PATH. A backticked span is not judged when it is the `[HUMAN CHECK]` tag, a lone all-caps name with an underscore, or starts with a dash; these three exceptions do not apply to fenced code lines, and the other spans on a `[HUMAN CHECK]` line still are. Warns when a live item is ready but has no size or no effort, naming the missing fields and the `slicer set` command that sets them. |

- `sync --check` writes nothing and exits 1 when a target is stale.
- `verify --landed ID` reports whether the item is done and committed on
  `--on REF` (default `HEAD`).
- `check --diff` shows the difference for each stale file. `check` exits 1 when
  it fails.
- `check --item ID` keeps only the warnings that start with ID followed by a
  space, `:` or `/`, in the text and in `--json`. Stale render, orphan render,
  stale sync and problem lines still cover the whole project, and so does the
  exit status. An unknown ID is refused as `show` refuses it, and `--item`
  cannot be combined with `-r`.
- `check --summary` replaces each warning line with one line per item that has
  warnings, `warn: ID: 2 warnings` (or `1 warning`), in index order, with
  warnings that name no item counted last as `warn: other: N warnings`. The
  problem, stale render, orphan render and stale sync lines, the closing line and
  the exit status are unchanged, and the counts line counts warnings, not these
  count lines. With `--json`, `warnings` is empty and a `warning_counts` object
  maps each ID to its count. It works with `--item`, which filters the warnings
  before they are counted.
- Every check run that prints a report ends with a counts line after the closing
  line: `check: E errors, W warnings, exit C`. E counts the stale render, orphan
  render, stale sync and problem lines of the whole project. W counts the
  warnings left after any `--item` filter, including those that `--summary` or
  `--errors-only` does not print, and C is the exit status. Each count reads
  singular at one, as in
  `check: 1 error, 0 warnings, exit 1`. `--json` prints no counts line.
- `check --errors-only` drops every `warn:` line, including `--summary`'s count
  lines. The other lines stay, with the closing line, the counts line and the
  exit status. A passing check with warnings still ends with the
  `check passed with warnings` line. With `--json`, `warnings` is empty and
  every other member is as it is without the flag.
- With `files_section` set, `check` warns when the Failing tests and Files
  sections of a live slice disagree on test files (see the row above). The
  warning is advisory and does not change the exit code.
- `check` warns when an open slice's Failing tests names a Go test that a
  `_test.go` file in the tree already declares. The warning is advisory and
  does not change the exit code.

See [check, sync and verify](how-it-works.md#check-sync-and-verify).

## Prose, catalog, templates and configuration

| Command | What it does |
| --- | --- |
| `slicer prose` | Group: the roadmap's own text. |
| `slicer prose list` | List the prose blocks. |
| `slicer prose show` | Print one block. |
| `slicer prose edit` | Replace one block. |
| `slicer prose add-pass` | Declare a release target: `--heading TEXT`, `--after KEY` (default: last). |
| `slicer prose drop-pass` | Remove a release target that no item uses. |
| `slicer catalog` | Group: records of kind `goal`, `non_goal`, `requirement`, `constraint`, `decision` or `assumption`. |
| `slicer catalog add` | Add a record: `--kind` and a title. |
| `slicer catalog list` | List records, by `--kind`; `--retired` includes retired ones. |
| `slicer catalog show` | Print one record and the items that cite it. |
| `slicer catalog edit` | Change a record's `--title` or `--body`. |
| `slicer catalog retire` | Retire a record: `--reason`, `--successor`. |
| `slicer catalog move` | Reorder: `--before ID` or `--after ID`. |
| `slicer catalog cite` | Make an item cite records. |
| `slicer catalog uncite` | Remove citations. |
| `slicer template` | Group: the render templates. |
| `slicer template list` | List the templates: `default`, `customized` or `missing`. |
| `slicer template show` | Print a template; `--default` prints the built-in one. |
| `slicer template set` | Override a template from `--file` or `--stdin`. |
| `slicer template reset` | Restore the built-in template. |
| `slicer config` | Read or change the [configuration](configuration.md). |
| `slicer recommended-workflow` | Print the recommended project workflow. |

Prose blocks are `preamble`, `goals`, `non_goals`, `epilogue` and
`pass.KEY.heading`, `pass.KEY.intro` and `pass.KEY.outro`. A write that would
change nothing says so and writes nothing.

`catalog list` groups records by kind, active before retired, and names the
items that cite each one. Record ids have their own `C` prefix and counter. A
`--kind` is matched without regard to letter case.

## Changelog

| Command | What it does |
| --- | --- |
| `slicer changelog` | Group: one entry file per item. |
| `slicer changelog add` | Write an item's entry. |
| `slicer changelog assemble` | Move the entries into the Unreleased section. |
| `slicer changelog import` | Split the Unreleased section back into entry files. |

All three need `changelog_path`. `add ID` takes `--text` or `--stdin`,
`--category` when categories are configured, and `--replace`. `assemble` and
`import` take `--dry-run`. A run with problems writes nothing.

These commands change no tracking state: they run during a merge and take no
`--render`.

## Feedback and issues

| Command | What it does |
| --- | --- |
| `slicer feedback` | Add to, print or export the local use log. |
| `slicer feedback-report` | File `bug` and `feature` entries as GitHub issues. |
| `slicer issues-pull` | Add one item for each open GitHub issue. |

- `feedback --kind KIND` with `--text`, `--file` or `--stdin` adds an entry. A
  shared entry uses `--proposal` and `--evidence`. `--tool`, `--item`, `--by`,
  `--project` and `--run` add context. With no entry it prints the log;
  `--out PATH` copies it.
- `feedback-report` needs `--dry-run` or `--yes`. It takes `--repo` (default
  `issues_repo`), `--kind` and `--item`. It records each filed entry and skips
  it next time.
- `issues-pull` takes `--repo`, `--limit` (1 to 100, default 30) and
  `--dry-run`. The issue body is never copied into the roadmap.

Both GitHub commands need the `gh` program.

## Agent text

[Agents and relays](agents.md) describes these.

| Command | What it does |
| --- | --- |
| `slicer ai` | The agent quick start; `--rest` prints the reference part. |
| `slicer ai instructions` | The same as `slicer ai`. |
| `slicer ai build-roadmap` | The prompt for building a roadmap. |
| `slicer ai getting-started` | The prompt for getting started. |
| `slicer ai show` | Print a prompt; `--default` prints the built-in one. |
| `slicer ai set` | Override a prompt from `--file` or `--stdin`. |
| `slicer ai reset` | Restore the built-in prompt. |
| `slicer ai skill` | The agent skill file: `--output PATH`, `--install`, `--force`. |
| `slicer ai hooks` | The Claude Code hooks: `--install`, `--force`. |
| `slicer ai guard` | The hook that blocks direct access to tracking files. |
| `slicer ai relay` | The relay contract; `--init-roles` writes the default matrix. |
| `slicer ai relay-orchestrator` | The orchestrator's instructions. |
| `slicer ai relay-brief` | The brief for one slice. |
| `slicer ai relay-roles` | The same as `slicer relay-roles show`. |

## Relay roles and runs

| Command | What it does |
| --- | --- |
| `slicer relay-roles` | Group: the role matrix. |
| `slicer relay-roles show` | Print the matrix. |
| `slicer relay-roles recommend` | Recommend a row per role for an item. |
| `slicer relay-roles init` | Write the example matrix (`--force`, `--replace-legacy`). |
| `slicer relay-roles add` | Add a row. |
| `slicer relay-roles set` | Change a row. |
| `slicer relay-roles remove` | Remove a row. |
| `slicer relay-roles move` | Reorder: `--before ID` or `--last`. |
| `slicer relay-roles rule-add` | Add a rule. |
| `slicer relay-roles rule-edit` | Change a rule: text argument or `--file`. |
| `slicer relay-roles rule-remove` | Remove a rule. |
| `slicer relay-roles apply` | Apply a change set: `--file` or `--stdin`, `--dry-run`. |

### Relay-run ledger

The ledger records relay runs and their steps; see
[Relay runs](agents.md#relay-runs).

| Command | What it does |
| --- | --- |
| `slicer relay-run` | Group: the record of relay runs. |
| `slicer relay-run begin` | Start a run for one or more items. |
| `slicer relay-run step` | Record a step. |
| `slicer relay-run ask` | Record a question for the owner. |
| `slicer relay-run answer` | Answer a question, or read the answer with `--get`. |
| `slicer relay-run end` | End a run. |
| `slicer relay-run list` | List runs; `--active` lists active ones. |
| `slicer relay-run stats` | Summarise runs, `--since` a date. |

#### relay-run stats measurement rules

Every rule is derived from the events in the ledger alone, so the same ledger
always gives the same bytes. `--since` keeps the runs that began at or after the
date. Runs that have not ended are counted as unended and not measured.

- **When a run is measured.** A run is measured when it has ended and has an
  implementer step in its lane. The lane is the steps that nothing spawned or
  that the orchestrator spawned; a step another role spawned is that role's
  subagent and counts under its parent. A run that ended without an
  implementer step
  is counted by outcome and listed per run, but adds nothing to the measured figures.
- **How a fix round is derived.** The ledger records no round kind, so a fix
  round is an implementer round that comes after a reviewer or gate round and
  before a later reviewer or gate round. The first implementer round is never a
  fix round. An implementer step that reruns a step that failed with a reason
  (a vendor limit or an error) is the same round, not a new one. A model that
  takes over a round by a rerun gets the round.
- **How older gate verdicts count.** A gate step counts as PASS or FAIL by the
  gate verdict recorded on it. A gate step from before the verdict was recorded
  has none and is counted by proxy: it counts as failed when its phase is `fail`
  with no reason, or when a fix round follows it, and as passed otherwise. A gate step
  that failed with a reason is a rerun and counts as neither. The output says
  how many gate rounds had a verdict and how many were counted by proxy.
- **Waits.** Time spent waiting is recorded only since waits were recorded, so
  an older run has none. Overlapping waits count once, in total and per kind.
  Only runs with a wait are in the wait median and maximum.

## Dashboard and terminal view

| Command | What it does |
| --- | --- |
| `slicer snapshot` | One JSON view of one or more projects, for dashboards. |
| `slicer tui` | The interactive [terminal view](tui.md). |
| `slicer ui` | The same as `slicer tui`. |

`snapshot` needs `--json`. It takes `--root` more than once, `-r`, `--parts`
(default `items,goals,runs,status,health`; also `deps`) and `--since FILE` (or
`-`), an earlier reply whose unchanged parts are answered without a value.
