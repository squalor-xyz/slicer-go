# The format `slicer migrate` reads

`slicer migrate --from DIR` converts a markdown tree that is already in slicer's
own legacy format: a project that ran this workflow by hand before it used
slicer. It is a one-time migration, not a general importer. For a roadmap in
another shape, write a plain outline and use `slicer import`; see
[import and migrate](import.md).

Check a tree against this page before you start. Migration is all-or-nothing:
every file must parse and write out again as exactly the bytes it came from, or
nothing is written.

## Layout

```
DIR/
  README.md                 the index, with this exact name
  S02-some-slug.md          open, parked and later slices
  done/S01-some-slug.md     finished slices
```

Only those two levels are read: `DIR/*.md` and `DIR/<done_dir>/*.md`, not
below. `done` is `done_dir` in the configuration. The index name is fixed;
there is no option to name another. A file name is free: the id comes from
inside the file. The default `DIR` is `docs/slices`.

## The index

A table is found by two exact consecutive lines:

```
| # | Slice | Size | Trees | Findings | Status |
|---|---|---|---|---|---|
```

The match is byte for byte, single spaces included. Any other text is prose and
is kept as it is. Every following line that starts with `|` is a row, and must
split into exactly six cells.

A row is an item row when its first cell is exactly a markdown link,
`[S01](path.md)`, and nothing else. Any other first cell makes it a group label
row, usually `| **Phase 0 — groundwork** | | | | | |`; its label is carried to
every item below it.

The cells of an item row, in order:

| # | Cell | Rules |
| --- | --- | --- |
| 1 | id link | `[ID](relative/path.md)`, exactly. The id must be usable as a file name. |
| 2 | short title | Free text. The roadmap shows it; the slice file's heading is kept as the title. |
| 3 | size | Capital letters, then any `` `[FLAG]` `` tokens, as in `` M `[OWNER]` ``. |
| 4 | trees | Comma-separated, unless it starts with `all` (as in `all four`): then it is kept as one literal. |
| 5 | findings | Free text. |
| 6 | status | A status label of the configuration. The defaults are `—`, `done`, `parked` and `later`. |

Prose between tables is kept as it is and split into blocks that can be
addressed. A table's pass key comes from the `# ` heading above it, matched as
`pass KEY`: `# Slice index — review pass 2 (2026-02-09)` gives key `2`. Without
a match the key is the table's number. Text after the last table is the
epilogue, which starts at its first `## ` heading.

## Slice files

```markdown
# S02 — fail loudly on a missing key

**Findings:** F2 · **Size: S** · **Tree:** core
**Depends on:** S01 (the parser has to exist first)

## Why

A typo reads as a deliberate zero.
```

1. Line 1 is `# <id> — <title>`. The separator is an em dash (U+2014) with one
   space each side. A hyphen is refused.
2. The file ends with a newline. Files are read as text, so CRLF (and a lone
   CR) line endings are read as LF.
3. Between the heading and the first `## ` heading, blocks separated by blank
   lines are collected. Exactly one must start with `**Findings:**`; none or
   two is an error. Blocks before it are kept as lead text (where a
   `**Parked**` note lives); blocks after it are kept as notes.
4. The meta line is the first line of that block:

   ```
   **Findings:** <text> · **Size: <SIZE>**[ `[FLAG]`...] · **Tree:** <trees>
   ```

   - The separators are middots (U+00B7).
   - `<SIZE>` is capital letters only.
   - The last key is `Tree` or `Trees`. Both are read, and the one you used
     is kept.
   - `<text>` may itself hold a middot: the line is read by its bold keys and
     never split at the separator.
5. A second line in the same block may be `**Depends on:** S01[, S02] (note)`:
   ids separated by commas, then an optional note in parentheses. A further line
   is an error.
6. `## ` sections run to the next `## `, and their bodies are kept as they are.
   Headings are not checked against the `sections` of the configuration: a
   heading that is not there stays in place and is only counted in the report,
   and a heading may repeat.

## What makes it refuse

A parse error stops at once with code `legacy_format` and exit status 2.
Nothing is written.
The message carries `(see docs/migrate-format.md)` for the refusals this page explains:

```console
$ slicer migrate --from docs/slices --dry-run
slicer: docs/slices/S13-atlas-tables-must-split.md: first line is not '# <id> — <title>'; an em dash (U+2014) is required (see docs/migrate-format.md)
```

The same code covers a missing final newline in a slice file, a number of
`**Findings:**` blocks other than one, extra lines in that block, a meta line
that cannot be parsed, a row that is not six cells, a file that is not UTF-8, a
slice id that occurs in two files, a missing `README.md`, and a file that does
not round-trip. A round-trip failure prints the start of a unified diff of what
would be lost.

Problems of another kind are collected while the whole tree is read, and then
the run refuses to write and exits with status 1:

```console
$ slicer migrate --from docs/slices --dry-run
...
warn       S09: prose says 'parked' but the index says 'done'; index wins
PROBLEM    S09: status 'done' disagrees with its location (open)
refusing to write: fix the problems above, or re-run with --dry-run to inspect
```

These are:
no item row in any table with the header above, an id that is repeated in the
index or unusable as a file name, a status label that is not in the
configuration, an index row with no slice file, a slice file with no index row,
a dependency on an id that is not in the index, and a status that disagrees
with the folder: `done` in the table for a file that is not under `done/`, or
the reverse.

A warning does not block. `--dry-run` writes nothing, with or without problems.

## Near misses

These are refused. The message names what was expected.

- The index is `README.md` in the source directory. `INDEX.md` is not read.
- The heading separator is an em dash, not `--` and not a hyphen.
- The table header is exactly `| # | Slice | Size | Trees | Findings | Status |`.
  A different header is prose: the tree is read, and every slice then reports
  that it has no index row.
- One extra blank line at the end of a file fails the round-trip. The message
  says that only trailing blank lines differ, and still prints the diff.

## A minimal tree

Three files.

`roadmap/README.md`:

```markdown
# Slice index — pass 1

| # | Slice | Size | Trees | Findings | Status |
|---|---|---|---|---|---|
| **Phase 0 — groundwork** | | | | | |
| [S01](done/S01-parse-the-config.md) | Parse the config file | M | core | F1 | done |
| [S02](S02-fail-on-missing-key.md) | Fail loudly on a missing key | S | core | F2 | — |
```

`roadmap/done/S01-parse-the-config.md`:

```markdown
# S01 — parse the config file

**Findings:** F1 · **Size: M** · **Tree:** core

## Why

The loader accepts anything.

## Check

Green.

**Not in this slice:** validation; that is S02.
```

`roadmap/S02-fail-on-missing-key.md`:

```markdown
# S02 — fail loudly on a missing key

**Findings:** F2 · **Size: S** · **Tree:** core
**Depends on:** S01 (the parser has to exist first)

## Why

A typo reads as a deliberate zero.

## Check

Green.

**Not in this slice:** the config schema doc.
```

```sh
slicer init
slicer migrate --from roadmap --render --strict
slicer check
```

## After migrating

`migrate` writes `.slicer/` in the `--root` directory. It does not render
unless you pass `--render`; with `--strict` as well, the previous `.slicer/` is
put back if the render fails. The markdown under `.slicer/render/` is generated
in slicer's own shape and is not byte-identical to the old files. Relative
links in the prose are rewritten so that they resolve from the new depth.
