# Import and migrate

Two commands bring existing plans into a roadmap. Both are all or nothing: every
problem is reported, and nothing is written while there is one.

| Command | Source |
| --- | --- |
| `slicer import` | An outline file you write. |
| `slicer migrate` | A legacy markdown slice tree. |

## Import

```sh
slicer import --skeleton                 # print an outline to fill in
slicer import plan.md --dry-run          # report what would happen
slicer import plan.md --render
```

A relative path is read from `--root`. `--force` allows a title that already
exists and a preamble that differs from the stored one. `--from` belongs to
`migrate`, and is refused here with `wrong_command`.

The report lists the source, the counts by status, the dependencies, sections
that are not configured, warnings (such as unscored items), problems and the new
ids. Without `--render` it reminds you to render.

## Outline format

```markdown
# Ignored title

Text before the first item becomes the roadmap preamble.

## Add the parser
size: M
tree: core
importance: 3

Text after the keys is the slice lead.

### Implement
Write the parser.

### Check
The parser tests pass.

## Add the command
depends: Add the parser
```

- `## TITLE` starts an item.
- `key: value` lines come directly under it.
- `### HEADING` starts a section.
- HTML comments are removed. Windows line endings (CRLF) are refused.
- Headings (`#`, `##`, `###`) inside a fenced code block in an item's lead or
  section (``` or ~~~, opened at column 0) are body text, not headings. A fence
  closes on a line of only its character, at least as long as the opener; an
  unclosed fence runs to the end of the file. A fence in the preamble, before
  the first `##`, is not tracked: a `##` line there still starts an item.
  Comments are removed first, even inside a fence.
- An item with a lead or a section gets a slice file.
- A paragraph that starts with the `boundary` marker, in the lead or a section,
  becomes the slice's scope boundary. One in both is refused.

| Key | Value |
| --- | --- |
| `key` | A filing identity; importing it again reuses the item. |
| `short_title` | The title shown in the roadmap row. |
| `size` | Free text, by convention S, M or L. |
| `tree`, `trees` | Parts of the codebase, comma-separated; repeats add up. |
| `findings` | A reference to what raised the item. |
| `status` | A configured status. |
| `release_target` | The release it is aimed at; `pass` is the old name. |
| `wave` | The planned wave, 1 or more. |
| `group` | A phase label above the item. |
| `depends` | Titles from the outline, or titles or ids already in the roadmap. |
| `discovered_from` | The id of the item whose work raised this one. |
| `parent` | A title or id; the item becomes its sliver. |
| `importance`, `urgency` | 1 to 3; default 2. |
| `effort` | 1 to 3; leave out to leave unset. |

A `depends` value that is exactly a known title is that one item; otherwise
commas separate several. A sliver cannot have slivers of its own.

An unknown key is refused. A file with no items, or with text that cannot be
read, fails with code `outline` and the line number. A file that is not UTF-8
fails with code `io`.

If every item is reused through its `key`, nothing is written.

## Migrate

```sh
slicer migrate --dry-run
slicer migrate --from docs/slices --render --strict
```

`migrate` reads a `README.md` index with the table
`| # | Slice | Size | Trees | Findings | Status |` and the slice files beside or
below it. The default source is `docs/slices`.

It writes `.slicer/` in the `--root` directory itself, never in a project above
it. A roadmap that already has items is refused with `already_exists` unless you
pass `--force` or `--dry-run`.

The source must be readable without loss:

- Every parsed file must produce the same bytes again, or the run fails with
  code `legacy_format`.
- Ids must be unique and usable.
- Each slice's folder must agree with the status in its row.

Text that belongs to no slice is kept in the roadmap as it is. The report lists
what was found, including differences between the index and the slice files.

With `--render --strict`, either the migration and the render both succeed or
the directory is put back as it was.
