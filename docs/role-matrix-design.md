# Role matrix redesign

**Status: a design. None of it is built.** For how the matrix works today, see
[Agents and relays](agents.md#role-matrix). The owner approves this document, or
asks for changes, before any build slice is filed.

A detail marked "proposed" is covered by no decision, and the owner may change
it. [Choices to check](#choices-to-check) lists those details.

## Problem and goal

The role matrix is a flat table. Jon approved drafting a redesign on 2026-12-30
(ork adj 1484) and wants to see the design before it is built. On that date
ork's matrix had 28 rows: the same model chain was repeated for slivers, split
parts and whole slices, and order in the file decided the fallback. Three jobs
have no role of their own. Spec check and UI pass are reviewer rows that ork
finds by searching rule text for "Spec check row (rNN)" and "UI pass row (rNN)",
and spec drafting shares the spec check's row. A gate after a fix round is found
the same way.

The goal is one entry per role and size, each holding an ordered list of models
with agent, vendor, model and effort. Spec check, UI pass and spec draft become
real roles. A condition can name the round (first or after a fix), the shape
(sliver, split part or whole), the effort and whether the slice is well
specified. History and reasons live in adj links, not in notes.

## Settled choices

| Subject | Choice | Decision |
| --- | --- | --- |
| Deliverable | Design only; build slices are filed after approval | adj 46 |
| Format | Schema 4 in place in `.slicer/relay-roles.json`; entries hold ordered lists | adj 46 |
| Migration | An explicit `migrate` command converts everything, or reports every problem and writes nothing | adj 46 |
| Rollout | `recommend` keeps its JSON shape and adds the new roles | adj 46 |
| Commands | `add`, `set`, `remove` and `move` stay and act on list items | adj 46 |
| Conditions | Size, round, shape, effort, well specified; importance and urgency are dropped | adj 46 |
| Item | Agent, vendor, model and effort | adj 46 |
| Where conditions live | On items; one entry per role and size | adj 48 |
| Sized and every-size | The sized entry replaces the every-size entry | adj 48 |
| Unmigrated files | `show` and `recommend` work; writes are refused | adj 48 |
| History | adj ids on entries; no notes | adj 48 |
| Round input | `--round first\|after-fix`, default `first` | adj 48 |
| Rows that change role | `migrate --role ROW_ID=ROLE[,ROLE]` | adj 48 |
| Rows that cannot convert | `migrate --drop-row ROW_ID` leaves the row out and prints it; the owner adds it again by hand | adj 49 |

## Roles

The roles, in the order every list and report uses:

1. `implementer`
2. `reviewer`
3. `gate`
4. `architect`
5. `orchestrator`
6. `ui`
7. `spec-check`
8. `spec-draft`

`ui` and `spec-check` are the names the relay-run ledger already records, today
as `roles.LedgerOnly`. With the new list every ledger role is a matrix role, so
`LedgerOnly` goes away and the ledger takes the eight names. `spec-draft` is new
to the ledger. The order of the first seven is today's ledger order, so
`relay-run stats` keeps its row order.

## File format

`.slicer/relay-roles.json`, schema 4. This is a complete, valid file. Its lineup
is an illustration that shows each feature; what `init` writes is under [The
example matrix](#the-example-matrix). Short objects are put on one line here;
the writer indents every level, as it does today.

```json
{
  "version": 4,
  "entries": [
    {
      "role": "implementer",
      "size": null,
      "adj": [46, 48],
      "items": [
        {"id": "r1", "agent": "Claude Code", "vendor": "Claude", "model": "haiku", "effort": "high",
         "when": {"round": null, "shape": ["sliver", "split"], "effort": [], "well_specified": null}},
        {"id": "r2", "agent": "Claude Code", "vendor": "Claude", "model": "haiku", "effort": "high",
         "when": {"round": null, "shape": ["whole"], "effort": [], "well_specified": true}},
        {"id": "r3", "agent": "Codex", "vendor": "OpenAI", "model": "gpt-6.1-terra", "effort": "high",
         "when": {"round": null, "shape": [], "effort": [], "well_specified": null}},
        {"id": "r4", "agent": "Claude Code", "vendor": "Claude", "model": "sonnet", "effort": "high",
         "when": {"round": null, "shape": [], "effort": [], "well_specified": null}}
      ]
    },
    {
      "role": "reviewer",
      "size": null,
      "adj": [],
      "items": [
        {"id": "r5", "agent": "Claude Code", "vendor": "Claude", "model": "opus", "effort": "high",
         "when": {"round": null, "shape": [], "effort": [3], "well_specified": null}},
        {"id": "r6", "agent": "Claude Code", "vendor": "Claude", "model": "opus", "effort": "medium",
         "when": {"round": null, "shape": [], "effort": [], "well_specified": null}}
      ]
    },
    {
      "role": "gate",
      "size": null,
      "adj": [],
      "items": [
        {"id": "r7", "agent": "Claude Code", "vendor": "Claude", "model": "sonnet", "effort": "medium",
         "when": {"round": "after-fix", "shape": [], "effort": [], "well_specified": null}},
        {"id": "r8", "agent": "Claude Code", "vendor": "Claude", "model": "opus", "effort": "medium",
         "when": {"round": null, "shape": [], "effort": [], "well_specified": null}}
      ]
    },
    {
      "role": "architect",
      "size": "L",
      "adj": [],
      "items": [
        {"id": "r9", "agent": "Claude Code", "vendor": "Claude", "model": "opus", "effort": "high",
         "when": {"round": null, "shape": [], "effort": [], "well_specified": null}}
      ]
    },
    {
      "role": "orchestrator",
      "size": null,
      "adj": [],
      "items": [
        {"id": "r10", "agent": "Claude Code", "vendor": "Claude", "model": "opus", "effort": "high",
         "when": {"round": null, "shape": [], "effort": [], "well_specified": null}},
        {"id": "r11", "agent": "Codex", "vendor": "OpenAI", "model": "gpt-6.1-sol", "effort": "high",
         "when": {"round": null, "shape": [], "effort": [], "well_specified": null}}
      ]
    },
    {
      "role": "ui",
      "size": null,
      "adj": [],
      "items": [
        {"id": "r12", "agent": "Claude Code", "vendor": "Claude", "model": "opus", "effort": "medium",
         "when": {"round": null, "shape": [], "effort": [], "well_specified": null}}
      ]
    },
    {
      "role": "spec-check",
      "size": null,
      "adj": [],
      "items": [
        {"id": "r13", "agent": "Claude Code", "vendor": "Claude", "model": "sonnet", "effort": "medium",
         "when": {"round": null, "shape": [], "effort": [], "well_specified": null}}
      ]
    },
    {
      "role": "spec-draft",
      "size": null,
      "adj": [],
      "items": [
        {"id": "r14", "agent": "Claude Code", "vendor": "Claude", "model": "sonnet", "effort": "medium",
         "when": {"round": null, "shape": [], "effort": [], "well_specified": null}}
      ]
    },
    {
      "role": "spec-draft",
      "size": "L",
      "adj": [],
      "items": [
        {"id": "r15", "agent": "Claude Code", "vendor": "Claude", "model": "opus", "effort": "medium",
         "when": {"round": null, "shape": [], "effort": [], "well_specified": null}}
      ]
    }
  ],
  "rules": [
    {"id": "u1", "text": "A reviewer never wrote code in the slice it reviews."},
    {"id": "u2", "text": "A row whose agent is not installed is skipped; the role takes its next matching row."}
  ],
  "next_row": 16,
  "next_rule": 3
}
```

### Key order

| Object | Keys, in order |
| --- | --- |
| File | `version`, `entries`, `rules`, `next_row`, `next_rule` |
| Entry | `role`, `size`, `adj`, `items` |
| Item | `id`, `agent`, `vendor`, `model`, `effort`, `when` |
| `when` | `round`, `shape`, `effort`, `well_specified` |
| Rule | `id`, `text` |

### Rules of the format

- There is at most one entry for a role and size. `size` is `null` for the role's
  every-size entry, which is optional.
- An entry has at least one item. Removing its last item removes the entry
  (proposed).
- Item order is the fallback order.
- `round` is `null`, `"first"` or `"after-fix"`.
- `shape` is a list drawn from `"sliver"`, `"split"`, `"whole"`.
- `when.effort` is a list drawn from 1, 2 and 3.
- `well_specified` is `null`, `true` or `false`.
- `adj` is a list of the project's adj record ids, as positive integers
  (proposed).
- Text values hold no newline, as today.

A file with two entries for one role and size, an entry with no items, a
repeated id, an unknown role or a value outside these sets is `corrupt`; a newer
version is `schema_too_new`, as today.

Entry order carries no meaning. The writer puts entries in role order, within a
role the every-size entry first, then `S`, `M`, `L`, then other sizes by text. It
sorts `adj` and `when.effort`, drops duplicates, writes `shape` in the order
above, and writes a `shape` with all three as `[]`. A reader accepts any order.

### Id counters

Item ids keep the form `rN` and the counter keeps the name `next_row`
(proposed), so rule text, `--select` and history lines that name a row stay
readable. Rules keep `uN` and `next_rule`. An id is unique across the whole
file. A counter only moves forward, so an item id is never issued twice, also
after its item or entry is removed or `init --force` replaces the matrix. (A
corrupt file has no counters to keep, as today.)

## History

Each entry holds a list of adj ids in `adj`. There are no notes. The reason for
an order, and its history, is read with `adj show ID`. Every edit still writes
its history line as today.

## Conditions

The entry gives the size. An item may also name:

| Condition | Values | Compared with |
| --- | --- | --- |
| `round` | `first`, `after-fix` | `recommend --round` |
| `shape` | any of `sliver`, `split`, `whole` | the slice's shape |
| `effort` | any of 1, 2, 3 | the slice's effort |
| `well_specified` | `true`, `false` | `recommend --well-specified` |

An unset condition (`null` or `[]`) matches anything. Every set condition must
hold. A slice with no effort matches only items that name none. Importance and
urgency are dropped (adj 46).

A slice has exactly one shape (proposed):

1. `sliver` if it has a parent, whatever `--split` says;
2. otherwise `split` with `--split yes`;
3. otherwise `whole`.

The item's `effort` and the condition `when.effort` are different things. The
item's `effort` is the model's reasoning level, free text such as `medium` or
`high`. `when.effort` is the slice's effort score, 1 to 3. On the command line
they stay `--reasoning` and `--effort`, as today.

## Selection

`recommend` handles each role on its own:

1. Take the role's sized entry for the slice's size. If there is none, take its
   every-size entry. A slice with no size takes the every-size entry. The sized
   entry replaces the every-size entry: no item of the latter is added, also when
   nothing in the sized entry matches.
2. Keep the items of that entry whose conditions match, in list order. These are
   the pick and its alternatives.
3. The pick is the item named by `--select`, which must be one of them;
   otherwise the first of them on `--prefer-agent`; otherwise the first in list
   order.

`recommend` takes `--round first|after-fix`, with `first` as the default. An item
with no round serves both. So an `after-fix` item placed before a general item is
picked after a fix round and skipped on the first round, as `r7` in the example
is.

`--select` accepts the new role names. It names one item id, so with copies of a
row in several entries only the copy in the entry that applies to the slice can
be selected. Another id is refused with `bad_role_field`, and the message lists
the ids that match.

## Output

`recommend` keeps its JSON shape: `id`, `well_specified`, `split`, `sliver`,
`roles` and `unmatched`. Each element of `roles` keeps `role`, `row`,
`alternatives` and `selected_by`. `roles` now has eight elements. No key is
added; the round is what the caller passed.

`row`, and each alternative, is filled like this:

| Key of `row` | Filled from |
| --- | --- |
| `id` | the item's `id` |
| `role` | the entry's `role` |
| `when.size` | `[size]` of the entry, `[]` for the every-size entry |
| `when.effort` | the item's `when.effort` |
| `when.importance` | always `[]` |
| `when.urgency` | always `[]` |
| `when.well_specified` | the item's `when.well_specified` |
| `when.split`, `when.sliver` | the item's `when.shape`, by the table below |
| `agent`, `vendor`, `model` | the item |
| `reasoning` | the item's `effort` |
| `note` | always `""` |

| `shape` | `when.split` | `when.sliver` |
| --- | --- | --- |
| `[]` | `null` | `null` |
| `["sliver"]` | `null` | `true` |
| `["split"]` | `true` | `false` |
| `["whole"]` | `false` | `false` |
| `["split", "whole"]` | `null` | `false` |
| `["sliver", "whole"]` | `false` | `null` |
| `["sliver", "split"]` | `null` | `null` |

The old pair of keys cannot say "sliver or split part", so the last line loses
that condition in the output (proposed). The pick is still right.

A role with no eligible item has `row` `null`, `alternatives` `[]` and
`selected_by` `unmatched`, and its name is in `unmatched`, in role order.
`selected_by` keeps its other values: `override`, `preferred_agent` and
`matrix_order`. The text output keeps its lines, with the new roles.

`ai relay-brief` (proposed):

- Its `--json` `roles` has the eight first-round picks. The after-fix picks are
  not in it. They are only in the text, which `--json` carries as `brief`; a
  caller that needs them as data runs `recommend --round after-fix`.
- Its text has no `spec-check` or `spec-draft` line, because those run before the
  worktree exists. It has a `ui` line only when `ui` has a pick, so the brief
  for an unmigrated matrix does not change.
- Where the `--round after-fix` pick of a role differs from the first-round pick,
  it adds a line for it, such as `- gate after a fix: r7 | ...`.
- `--select` applies to each round in which its item matches. In the other round
  the role is picked as if nothing were selected. So in the example
  `--select gate=r7` names the after-fix gate only, and an item with no round,
  such as `r8`, is picked in both. An item that matches in neither round is
  refused with `bad_role_field`. A role takes one `--select`, as today, so the
  brief cannot name a different item for each round.

## Old files

Until a file is migrated:

- `show` and `recommend` work on the old rows, with today's matching. `--round`
  is accepted and has no effect, because old rows have no round. The three new
  roles are unmatched.
- Every write is refused with the new code `roles_unmigrated` (exit 2), and the
  message names `slicer relay-roles migrate`. This covers `add`, `set`,
  `remove`, `move`, `rule-add`, `rule-edit`, `rule-remove`, `apply` (with
  `--dry-run` too) and `init --force`.
- `init --replace-legacy` without `--force` still removes a leftover
  `relay-roles.md`, because it does not write the matrix (proposed).
- A schema 3 file may not name the new roles. One that does is `corrupt`.
- The rendered `RELAY-ROLES.md` is unchanged, so `check` does not report it stale
  after an upgrade.

## Migration

```sh
slicer relay-roles migrate [--role ROW_ID=ROLE[,ROLE]]... [--drop-row ROW_ID]... [--dry-run] [--json]
```

It converts the whole matrix, or reports every problem and writes nothing.
`--dry-run` prints the same result, writes nothing and takes no lock. A real run
takes the project lock, renders, and writes one history line. On a schema 4 file
it reports that there is nothing to do and exits 0 (proposed). A schema 1 or 2
file is read as today, then converted. A problem has the code `bad_role_field`
(proposed).

### Dropped rows

Writes to an old file are refused, so `set` and `remove` cannot repair a row
that does not convert. `--drop-row ROW_ID` leaves that row out of the result.
The report prints the row, and the owner adds what is wanted afterwards with
`add` (adj 49).

A dropped row takes no part in what follows: it makes no sized entry, its note's
adj ids go to no entry, and its problems are not reported. A slice that it
matched loses it; a slice that it did not match keeps its pick. A role whose rows
are all dropped is unmatched. Its id is not issued again, and the report names
each rule that still mentions it.

The flag may be repeated, and any row may be dropped, not only one with a
problem. A `--drop-row` that names no row, and a row given to both `--drop-row`
and `--role`, are problems (proposed).

### Roles

A row keeps its role unless `--role` names it. `--role` takes `reviewer` rows
only, and its roles are `ui`, `spec-check`, `spec-draft` and `reviewer`. With
more than one role the row is copied into each, so `--role
r12=spec-check,spec-draft` splits today's shared row. `reviewer` in the list
keeps a copy where it was; alone, it says that a row which mentions the spec
check or the UI pass is an ordinary reviewer row (proposed).

A reviewer row is a problem when it has no `--role` flag and its note, or a rule
that names its id, mentions the spec check or the UI pass. The phrases looked
for are "spec check", "spec-check", "UI pass" and "UI-pass", in any case
(proposed). So is a `--role` that names a row that does not exist or is not a
reviewer row, or two flags for one row.

### Sizes and ids

After the roles are set, each role gets:

- an every-size entry, if one of its rows has no size;
- a sized entry for every size any of its rows names.

A row with no size goes into the every-size entry and is also copied into each
sized entry of its role. A row with several sizes goes into each of them. Within
every entry, items stay in matrix order. So for any size, the list that applies
holds the same rows in the same order as today.

The first copy keeps the row id and later copies get new ids from `next_row`.
"First" is by role order, then entry order (every-size, `S`, `M`, `L`, others).
New ids are given row by row in matrix order, so the same input and flags give
the same file.

On 2026-12-30 the 20 rows of slicer-go's matrix would become 45 items with
`--role r18=spec-check`, and its 11 implementer rows would become 33, in four
entries of 7, 10, 8 and 8. So a model change that applies to every size is made
once in each of those entries: that is what the sized entry replacing the
every-size one costs (adj 48).

### Conditions

| Old condition | New |
| --- | --- |
| `size` | the entry, as above |
| `effort` | `when.effort`, unchanged |
| `well_specified` | `when.well_specified`, unchanged |
| `importance` or `urgency` set | a problem |
| no round | `when.round` is `null` |

`split` and `sliver` become `shape`:

| `split` | `sliver` | `shape` |
| --- | --- | --- |
| any | any | `[]` |
| any | yes | `["sliver"]` |
| any | no | `["split", "whole"]` |
| yes | any | `["split"]` |
| yes | no | `["split"]` |
| yes | yes | a problem |
| no | any | `["sliver", "whole"]` |
| no | no | `["whole"]` |
| no | yes | `["sliver"]` |

For rows that are neither moved by `--role` nor dropped, the picks and
alternatives are the same models in the same order as today for every slice
except one input: a sliver given `--split yes`. It now counts as a sliver only.
Rows that ask for `split` without `sliver` no longer match it, and rows that ask
for no split now do. A row with both `yes` would match only that input, so it is
a problem. Ids differ where the pick is a copy.

`--drop-row` clears either kind of problem in these tables.

A gate after a fix round has no condition in the old file; only rule text says
which row it is. `migrate` does not guess it. Afterwards the owner sets the
round and the order on each copy of that row, in every gate entry that holds
one; a row with no size has a copy in each sized gate entry. In one entry that
is, for example, `set r7 --round after-fix` and `move r7 --before r8`. This is
done before the next relay run: a rule still names only the first copy, which a
slice with its own sized gate entry cannot select.

### Other fields and rules

| Old | New |
| --- | --- |
| `agent`, `vendor`, `model` | unchanged |
| `reasoning` | the item's `effort` |
| `note` | dropped; the report prints it |
| adj ids in a note | the `adj` list of every entry that receives the row |
| rules and their ids | kept as written, in order |
| `next_row` | continues past the new copies |
| `next_rule` | unchanged |

An adj id in a note is each `adj N` written in it, in any case (proposed). The
report prints the ids it took beside the dropped text, so a reference to another
project's record can be removed afterwards.

Some notes and rules hold more than reasons: the relay contract expects the
matrix to name the skills for the UI pass and the roles whose diffs the
orchestrator reads itself. Where that is in a note, move it to a rule with
`rule-add` after migrating.

The report lists each rule that names a row id, with the copies made of those
rows. Rules are not rewritten; a named id still points at the first copy.

`--json` prints (proposed): `dry_run`, `changed`, `revision_before`, `revision`,
`items` (`row`, `id`, `role`, `size`), `dropped_rows` (each row in the old form),
`dropped_notes` (`row`, `note`, `adj`), `rules_naming_rows` (`rule`, `rows`),
`entries` and `rules`.

## Commands

### Item flags

`add` and `set` take:

| Flag | Meaning |
| --- | --- |
| `--role ROLE` | the entry's role; required by `add` |
| `--size SIZE` | the entry's size, one value; `any`, or not given to `add`, is the every-size entry |
| `--round first\|after-fix\|any` | the round condition |
| `--shape LIST\|any` | `sliver`, `split`, `whole`, comma-separated |
| `--effort LIST\|any` | the slice-effort condition |
| `--well-specified yes\|no\|any` | the condition |
| `--agent`, `--vendor`, `--model` | the item |
| `--reasoning TEXT` | the item's `effort` |
| `--adj LIST\|any` | replaces the entry's adj ids; `any` clears them (proposed) |

`--split`, `--sliver`, `--importance`, `--urgency` and `--note` leave `add` and
`set` and are then usage errors. `recommend` and `relay-brief` keep `--split`.

- `add` appends one item to one entry and creates the entry if needed. Without
  `--size` it adds to the every-size entry only, not to sized entries. This
  differs from today, where a row with no size applies to every size. When `add`
  creates a sized entry beside an every-size one, it says that the new list
  replaces the every-size list for that size.
- `set ID` changes the given fields. `--role` or `--size` moves the item to the
  end of that entry and keeps its id (proposed); an entry left empty is removed.
  `--adj` changes the entry that holds the item after the move.
- `remove ID` removes the item, and its entry if that was the last one.
- `move ID --before ID` and `move ID --last` reorder within one entry. A
  `--before` item of another entry is a `usage` error. `--last` is the end of the
  item's own entry.

`rule-add`, `rule-edit` and `rule-remove` do not change.

### `apply`

`ops` keeps `add`, `set`, `remove`, `move` and the three rule ops, with `ref` and
`@ref` as today. `add` and `set` take the keys `role`, `size`, `round`, `shape`,
`effort`, `well_specified`, `agent`, `vendor`, `model`, `reasoning` and `adj`,
named and meant as the flags: `size` is text or `"any"`, and `shape`, `effort`
and `adj` are lists or `"any"`.

```json
{"expect": "REVISION", "ops": [
  {"op": "add", "role": "gate", "round": "after-fix", "model": "sonnet", "reasoning": "medium", "ref": "g"},
  {"op": "move", "id": "@g", "before": "r8"},
  {"op": "set", "id": "r8", "adj": [48]}
]}
```

`replace` mirrors the file: `{"replace": {"entries": [...], "rules": [...]}}`,
with entries and items in the file's form. In this form an item's reasoning level
is `effort` and the slice condition is `when.effort`. An item with an `id` is
kept, also when it moved to another entry; one without is new; an item left out
is removed. Entry order in the input does not matter, item order does. A missing
`adj` or condition is empty. Two entries for one role and size are a problem. A
`replace` with `rows` is a `usage` error on a schema 4 file.

As today, every problem is reported and nothing is written.

### `show`, the render and the TUI

`show` and `.slicer/render/RELAY-ROLES.md` have one table per entry, under the
matrix heading, in file order:

```markdown
# Relay roles

## Matrix

### implementer, every size

adj: 46, 48

| ID | When | Agent | Vendor | Model | Effort |
| --- | --- | --- | --- | --- | --- |
| r1 | sliver or split part | Claude Code | Claude | haiku | high |
| r2 | whole slice, well specified | Claude Code | Claude | haiku | high |
| r3 | every slice | Codex | OpenAI | gpt-6.1-terra | high |

### architect, size L

| ID | When | Agent | Vendor | Model | Effort |
| --- | --- | --- | --- | --- | --- |
| r9 | every slice | Claude Code | Claude | opus | high |

## Rules

- u1: A reviewer never wrote code in the slice it reviews.
```

An entry with no adj ids has no `adj:` line.

`show --json` keeps `relay_roles`, `rows`, `rules` and `revision`, and adds
`entries` in the file's form (proposed). `rows` lists every item in the `row`
shape of [Output](#output). The `apply` result keeps `rows` and adds `entries`
in the same way.

`rows` is for display. It has no round, and an every-size item has `size` `[]`
also where a sized entry replaces it, so a reader picks with `recommend` or
reads `entries`. For a file that is not migrated, `rows` is as today and there
is no `entries` key (proposed).

The TUI view (`R`) shows the same Markdown. `Enter` still asks the two questions
and shows the first-round picks, now with the new roles. The relay board's
pipeline line stays implementer, reviewer, gate, with the architect in front
when a run has one.

### The example matrix

`init`, `init --relay-roles` and `ai relay --init-roles` write schema 4, with
these items, all in every-size entries except the architect's:

| ID | Role | When | Model | Effort |
| --- | --- | --- | --- | --- |
| r1 | implementer | sliver or split part | haiku | high |
| r2 | implementer | whole slice, well specified | haiku | high |
| r3 | implementer | every slice | gpt-6.1-terra | high |
| r4 | implementer | every slice | sonnet | high |
| r5 | reviewer | every slice | opus | medium |
| r6 | gate | every slice | opus | medium |
| r7 | architect (size L) | every slice | opus | high |
| r8 | orchestrator | every slice | opus | high |
| r9 | orchestrator | every slice | gpt-6.1-sol | high |
| r10 | ui | every slice | opus | medium |
| r11 | spec-check | every slice | sonnet | medium |
| r12 | spec-draft | every slice | sonnet | medium |

Four implementer items give the same models in the same order as today's nine
rows; only a sliver with `--split yes` lists fewer alternatives. No entry has
adj ids. The example rules keep their
meaning; the one that calls the UI pass and spec check rows "reviewer rows with
notes" is rewritten to name the roles.

## Merge driver

`merge-relay-roles` on three schema 4 files:

- Items merge by id across the whole file, field by field. The entry an item is
  in (role and size) is one of those fields, so a move on one side and a model
  change on the other merge.
- The entries of the result are those that hold an item.
- Item order merges per entry with today's ordering rule. Two different
  reorderings of one entry are a conflict.
- `adj` merges as a set: what either side added is kept and what either side
  removed is dropped (proposed).
- Removing an item on one side and editing it on the other is a conflict.
- An id that both sides issued is reissued for theirs from the larger
  `next_row`, as today.
- Rules merge as today.
- A conflict refuses the whole merge and leaves ours unchanged, with
  `merge_conflict`.

When all three inputs are schema 1 to 3, the driver merges rows as today and
writes schema 3; it never migrates (proposed).

When the inputs mix schema 4 and older, for example one branch migrated while the
other edited rows, the driver refuses with `merge_conflict` and leaves ours
unchanged. It cannot convert the old side, because that needs the owner's
`--role` flags. The message says to keep the schema 4 side and redo the other
side's edits with `relay-roles`. An empty base (the file was added on both
branches) is allowed when both sides are on the same format.

An older slicer refuses a schema 4 input with `schema_too_new`, so every clone's
`slicer` must be upgraded before a migrated matrix is merged.

## ork and the relay contract

This design changes nothing in ork. ork's code was not read for it.

### What ork can stop searching for

Once `recommend` serves the new roles:

- "Spec check row (rNN)": use the `spec-check` pick.
- "UI pass row (rNN)": use the `ui` pick.
- The spec drafter sharing the spec check's row: use the `spec-draft` pick.
- The rule phrase for a gate after a fix round: run `recommend --round
  after-fix` and use the `gate` pick, once the project's matrix sets the round.

### Relay prompt sentences

| Where | Today | Change |
| --- | --- | --- |
| `RELAY_ROLES.json` (`spec_check`), `RELAY_HEAD.txt` | "It has no matrix row, so the owner names its agent, model and reasoning effort at Setup like any role." | Its lineup is the matrix role `spec-check`, which the owner accepts or overrides at Setup; with no eligible item the owner names it. |
| `ROLES_PROPOSE.txt` | "`slicer relay-roles recommend ID --well-specified yes\|no --split yes\|no`" | Add `[--round first\|after-fix]`. |
| `ROLES_PROPOSE.txt` | "The matrix order decides which row a role gets" | The list order of the role's entry decides. |
| `ORCHESTRATOR_RULES.txt`, `RELAY_ORDER.txt` (fix rounds) | "after FAIL, resume the agent that raised the blockers"; a small fix round and a merge regate also resume a read-only role. No mention of the round. | A review or gate round that follows a fix round and starts a fresh agent takes the brief's "after a fix" pick where there is one (proposed). The resume rules win, and so does an earlier role switch: a resumed agent and a switched role keep their row. |
| `RELAY_FALLBACK.txt`, `RELAY_CONFORMANCE.json` (`role_fallback`), `ORCHESTRATOR_RULES.txt` | "next matching row"; "Rows only move forward" | The next row is counted from the place of the row in use in the full entry, as below (proposed). |

When the row in use ends in a vendor limit or an error exit, the next row is
found as follows:

1. The full entry is the one that applies to the slice: the sized entry for its
   size, else the every-size entry. The caller reads it, in order and with every
   item, from `entries` in `show --json`.
2. The matching items are `row` and `alternatives` of the role in `recommend ID
   --round ROUND`, without `--select`, where `ROUND` is the round being run.
3. The next row is the first item after the row in use in the full entry that is
   among the matching items. The row in use marks the place also when it does not
   match the round. On out of credits, later items on the same vendor are
   skipped, as today. With no item left, the contract's stop rule applies.

For example, take a gate entry `A, B, C, D`, where `A` and `B` are first round
only, `C` is after a fix only and `D` serves both. A retained `B` that errors
after a fix is followed by `C`. In the order `A, C, B, D` it is followed by `D`.
The matching items are `C, D` in both, so `recommend` alone cannot tell the two
apart. On a file that is not migrated no row has a round, so today's rule
stands.

The sentences about what "the project's role matrix names" for the UI pass stay,
with that text in a rule. The design adds no spec-draft role to the contract
prose.

These change behaviour, so the build proposes relay contract 14 with a
`RELAY_CHANGES` entry. adj 41 kept version 13 for a wording fix only.

### Order of rollout

The order, and what each project does at each step, is proposed:

1. **slicer releases** schema 4 support, `--round`, the new roles and `migrate`.
   Old matrices give the same picks for the old roles. `roles` and `unmatched`
   now also carry the three new roles, so before this release ork must be
   checked to accept both.
2. **ork** takes the new roles from `recommend`, falls back to its rule-text
   search when a new role is unmatched, and passes `--round after-fix`. For the
   gate it keeps the rule-text search while the `first` and `after-fix` picks
   are the same row, because an old file accepts `--round` and ignores it. It
   needs step 1 first: an older slicer refuses the flag.
3. **Each project migrates**, after step 2 and after every `slicer` that reads
   the matrix is upgraded. Migrating before step 2 would leave the old search
   naming ids that are no longer reviewer rows. A project with a gate after a
   fix round sets it on every copy as part of migrating, before the next relay
   run (see [Migration](#migration)).
4. **ork drops** the rule-text search once its projects are migrated, and the
   owner removes the row-id phrases from their rules.

## Build slices

Proposed, in dependency order. Each updates the documentation for what it changes
in the same diff, as the project requires.

| # | Slice | Size | Packages | Tests must prove |
| --- | --- | --- | --- | --- |
| 1 | Schema 4 model, selection and render | M | `internal/roles`, `internal/relayrun` | A schema 4 file round-trips byte for byte; each format rule refuses; each condition and the sized-replaces-every-size rule pick correctly; schema 3 loads and picks as before, and its writes still stamp 3 and refuse the new roles; every command still refuses a schema 4 file; the ledger accepts `spec-draft`. |
| 2 | `recommend`, `show` and the brief | M | `internal/roles`, `internal/store`, `internal/ops`, `internal/cli`, `internal/render`, `internal/tui`, `docs/` | `--round` defaults to `first`; every `row` key is filled as in the table; eight roles are reported; a schema 3 render and brief keep their bytes; a schema 4 render is checked by `check`; the brief's `--select` reaches each round its item matches and refuses one that matches neither; writes and the merge driver still refuse a schema 4 file, and `add --role ui` is still refused. |
| 3 | Merge driver | M | `internal/merge`, `internal/verify`, `docs/` | Moves merge with edits; reorder conflicts; reissued ids; `adj` set merge; three old files still merge and are written as schema 3; mixed formats refuse and leave ours unchanged; the driver warning names items. |
| 4 | `relay-roles migrate` | M | `internal/roles`, `internal/ops`, `internal/cli`, `docs/` | Picks before and after match for every size, round, shape, effort and well-specified input, except the sliver with `--split yes`; every problem is reported and nothing is written; `--drop-row` leaves the row out, prints it and clears its problems; `--dry-run` writes nothing; ids and output are the same on every run. |
| 5 | Edit commands and example matrix | L | `internal/roles`, `internal/ops`, `internal/cli`, `internal/errors`, `docs/` | Each command and `apply` op on entries; `replace` reaches the given matrix; ids are never reused; a refused change set writes nothing; every write on an old file is `roles_unmigrated`; `init` writes the example matrix. |
| 6 | Relay contract 14 | S | `internal/ai`, `internal/cli`, `docs/` | The new sentences are in the text and `--json`; the version and change entry agree; a project pinned to 13 is told; for two gate entries `A, B, C, D` and `A, C, B, D` as under [Relay prompt sentences](#relay-prompt-sentences), the fallback rule applied to `show --json` and `recommend --round after-fix` follows a retained `B` with `C` in the first and `D` in the second. |

Slice 1 adds the schema 4 code beside the schema 3 code and changes no matrix
command. `roles.Version` stays 3, and `roles.Names` keeps the five roles that a
schema 3 row may name; the board pipeline is built from it and does not change.
Schema 4 gets its own version number and the list of eight roles. Callers take
them one slice at a time:

- Slice 1: the relay-run ledger takes the eight names.
- Slice 2: `recommend`, `show`, `relay-brief`, the TUI and the render read
  schema 4 and report eight roles.
- Slice 3: the merge driver reads schema 4.
- Slice 4: `migrate` writes schema 4.
- Slice 5: the edit commands, `apply` and `init` write schema 4 and take the new
  roles, and writes to an old file are refused with `roles_unmigrated`.

Until its slice, a command or the merge driver refuses a schema 4 file with
`schema_too_new`.

Release slices 4 and 5 together: between them a migrated matrix could not be
edited. The user documentation to update is `docs/agents.md`,
`docs/commands.md`, `docs/how-it-works.md`, `docs/tui.md` and `ARCHITECTURE.md`.

## Choices to check

These are proposals, not decisions:

- One shape per slice, and a sliver counts as a sliver whatever `--split` says.
  `shape` is a list, so old "not a sliver" and "whole slice" rows convert.
- Item ids stay `rN` and the counter stays `next_row`.
- `adj` holds integers from the project's own log, merged as a set.
- An entry with no items is removed, with its adj ids.
- A `["sliver", "split"]` shape loses its condition in the `recommend` output.
- The `row` shape has no round, so in the `recommend` output and in `show
  --json` `rows` an after-fix item does not say that it is one.
- `show --json` has no `entries` key for a file that is not migrated.
- `add` without `--size` touches only the every-size entry.
- `--adj` replaces the entry's whole list, so with `add` it overwrites the adj
  ids of an existing entry.
- `set --role` or `set --size` moves the item to the end of the new entry.
- `migrate` on a schema 4 file exits 0.
- A `migrate` problem has the code `bad_role_field`.
- An unknown `--drop-row` id, or a row given to both `--drop-row` and `--role`,
  is a problem.
- `--role ROW_ID=reviewer` marks a likely row as an ordinary reviewer.
- `--drop-row` takes any row, not only one with a problem.
- The phrases that mark a likely spec check or UI pass row.
- An adj id is read from a note as each `adj N` written in it.
- The new code `roles_unmigrated`, and the `--json` keys named above.
- Old files still merge, and `init --replace-legacy` still removes the old
  Markdown file.
- The brief's extra "after a fix" lines, how its `--select` applies to the two
  rounds, and `--json` `roles` holding the first-round picks only.
- The "after a fix" pick applies only to a round that starts a fresh agent; a
  resumed agent and a switched role keep their row.
- After a vendor limit or an error exit, the next row is counted from the place
  of the row in use in the full entry, also when that row does not match the
  round.
- The order of rollout, including when ork still searches rule text and when a
  project sets its after-fix gate.
- The build slices: their order, and which callers each one switches.
- Relay contract 14.
