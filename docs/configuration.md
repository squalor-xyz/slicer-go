# Configuration

A project's settings are in `.slicer/config.json`, schema 5. `slicer init`
writes it. Read and change it with `slicer config`.

## slicer config

```sh
slicer config                          # the effective configuration
slicer config id.width                 # one key; a dot reaches a member
slicer config files_section Files      # change one key
slicer config files_section --unset    # restore its default
```

- A write changes only the named key and keeps the rest of the file.
- `id.width` and `relay_contract` take an integer. Switches take `true` or
  `false`. Lists and objects take JSON. Everything else is the literal string.
- Members of `id`, `pointers`, `sync` and `tui` can be set by dotted key.
- `version` and `id.prefix` cannot be set. Use `slicer id-prefix` to change the
  letter case of the prefix.
- `id.width` cannot change once items exist.

| Code | Meaning |
| --- | --- |
| `bad_config_value` | The value is not valid for the key. |
| `usage` | The key is unknown. |
| `config` | The file does not load. |
| `schema_too_new` | A newer slicer wrote the file. |

A key stored as `null` reads `null`. A top-level key that `config.json` does not
store reads `(unset)`, even when it has a default. A stored empty string prints
nothing. Dotted keys and `commit_render` read their effective value, so an
absent `commit_render` reads `true`. Older schemas load with the defaults they had.

## Ids

| Key | Default | Meaning |
| --- | --- | --- |
| `id.prefix` | `S` | Letters before the number. |
| `id.width` | `2` | Minimum number of digits. |

## Statuses

`statuses` maps each status key to its label. `init` writes `open` (label `—`),
`done`, `parked` and `later`. The effective configuration also has `retired`,
`started`, `review` and `reviewing`.

These keys say which status plays which part:

| Key | Default | Used by |
| --- | --- | --- |
| `open_status` | `open` | new items and `next` |
| `done_status` | `done` | `done`, `land` |
| `retired_status` | `retired` | `retire` |
| `parked_status` | `parked` | `park` |
| `started_status` | `started` | `start` |
| `review_status` | `review` | `handoff` |
| `reviewing_status` | `reviewing` | work being reviewed |
| `satisfies_dependencies` | not set | the statuses that unblock a dependent; not set means `done_status` alone |

| Key | Default | Meaning |
| --- | --- | --- |
| `done_dir` | `done` | Folder under `slices/` for done items. |
| `retired_dir` | `retired` | Folder under `slices/` for retired items. |

## Slices

| Key | Default | Meaning |
| --- | --- | --- |
| `sections` | `Why`, `Files`, `Failing tests`, `Implement`, `Check`, `Git` | Section headings of a new slice. |
| `required_sections` | `Implement`, `Check` | Sections a specified slice must fill. |
| `boundary` | `**Not in this slice:**` | The line that opens the scope boundary. |
| `files_section` | empty | The section that lists an item's files. Needed by `plan-parallel`. |
| `overlap_ignore` | `[]` | Paths that never count as an overlap. |

## Queue and lifecycle

| Key | Default | Meaning |
| --- | --- | --- |
| `hold_flags` | `needs-owner` | An item with one of these waits for the owner; `slicer decide` clears them. |
| `exclude_flags` | `[]` | Items with these flags are left out of the sync pointers. |
| `note_kinds` | `[]` | The allowed note kinds; empty allows any. |
| `handoff_requires_note_kind` | empty | `handoff` needs a note of this kind. |
| `implement_finish` | `done` | How an implementer finishes: `done` or `handoff`. `handoff` needs a review status. |
| `claim_owner` | empty | The default actor name. |
| `check_command` | empty | The project's verification command, given to agents. |
| `relay_contract` | not set | Pins the relay contract version, 1 to 9999. |

A sliver counts as settled for its parent when it is done or retired. With
`implement_finish` set to `handoff`, a sliver that is in review, being reviewed
or in a satisfying status counts too.

## Checks

| Key | Default | Meaning |
| --- | --- | --- |
| `git_check` | `true` | `verify` also looks at git history. |
| `render_driver_check` | `true` | `verify` warns when a clone with several worktrees lacks the merge drivers. |
| `commit_render` | `true` | When false, `setup-git --attributes` adds `.slicer/render/` to the gitignore and `check` does not report stale or orphan local renders. Run `slicer render` in CI to publish a copy. Already tracked renders must be removed from git separately. |
| `scope_words` | not set | Phrases such as `whole module`, matched in any case; `check` warns when a note of a live slice holds one and its Implement section does not. |

## Derived document lines

`sync.targets` is a list. `slicer sync` keeps each target's lines up to date.

| Member | Meaning |
| --- | --- |
| `name` | The target's name. |
| `path` | The file, relative to the project root. |
| `match` | A regular expression that finds the text to replace. |
| `count` | How many matches there must be; default 1. |
| `template` | The replacement. |

A template may use `{{next}}`, `{{later}}`, `{{count}}`, `{{open}}` and
`{{done}}`. `sync` never creates a missing file.

`match` uses Go's regular expression syntax, in multi-line mode. This differs
from the Python slicer: lookarounds and backreferences are not available.

`pointers` shapes `{{next}}` and `{{later}}`:

| Key | Default |
| --- | --- |
| `pointers.next_format` | `**{{id}}** {{title}}` |
| `pointers.next_empty` | `nothing unmarked` |
| `pointers.later` | open items after the first, then parked, then later |

`{{next}}` is the first open row in stored order without an exclude flag. It
does not rank, and does not skip blocked or held items as `slicer next` does.

## Changelog

| Key | Default | Meaning |
| --- | --- | --- |
| `changelog_path` | empty | The changelog file; empty turns the feature off. While it is set, `check` and `promote` warn about a live slice whose spec says it needs no changelog entry, or whose Implement has no `slicer changelog add` line for its own id, and `start` warns on stderr about the same two. |
| `changelog_entries_dir` | `landed-changed` | Where the entry files are. |
| `changelog_unreleased_heading` | `## [Unreleased]` | The section `assemble` fills. |
| `changelog_categories` | `[]` | The allowed categories. |
| `changelog_require_entry` | `false` | `handoff` and `land` warn about a missing entry file. The spec warnings of `changelog_path` do not depend on it. |

## Other

| Key | Default | Meaning |
| --- | --- | --- |
| `issues_repo` | empty | `OWNER/REPO` for `feedback-report` and `issues-pull`. |
| `tui.columns` | `claim`, `size`, `score` | The cells of a [TUI](tui.md) queue row. |

## Environment variables

| Variable | Effect |
| --- | --- |
| `SLICER_CLAIM_OWNER` | The actor name, below `--owner`. |
| `SLICER_LOCK_TIMEOUT` | Seconds to wait for the project lock; default 5. |
| `SLICER_NO_CODE_WARNING` | Silences the warning of `snapshot` about slicer's code location. |
| `EDITOR` | The editor for slice text; `vi` when unset. |
| `NO_COLOR` | Turns off colour in the TUI. |
| `COLUMNS` | The width that usage messages wrap to. |
| `CLAUDE_PROJECT_DIR` | The project that `ai guard` protects. |

## Templates and prompts

Files in `.slicer/templates/` override the render templates (`roadmap.md`,
`row.md`, `slice.md`, `relay-brief.md`). Files in `.slicer/prompts/` override
the agent prompts. Change them with `slicer template set` and `slicer ai set`,
not by hand.

The roadmap table includes a `#` column only when `row.md` names
`{{position}}`. The default row template omits it.
