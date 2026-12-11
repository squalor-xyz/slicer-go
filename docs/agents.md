# Agents and relays

slicer prints the instructions a coding agent needs, can keep an agent out of
the tracking files, and records runs in which several agents share a slice.

## Instructions for an agent

Start an agent with `slicer ai`. It prints a quick start that follows the
project's finish step (`implement_finish`) and required note kind.
`slicer ai --rest` prints the reference part, which is the same everywhere.
Outside a project the text is generic, with a warning.

## Prompts

| Command | Prints |
| --- | --- |
| `slicer ai build-roadmap` | A prompt to turn a project's documents into a roadmap. |
| `slicer ai getting-started` | A prompt for getting started. |

The build-roadmap prompt has the agent read the documents, propose a roadmap,
wait for the owner to agree, then import it, render and check.

A project can override either prompt with `slicer ai set NAME`.
`slicer ai show NAME` prints it, `--default` prints the built-in one, and
`slicer ai reset NAME` restores it.

## Skill file and guard

```sh
slicer ai skill --install    # skill files for Claude Code, Codex and Grok
slicer ai hooks --install    # Claude Code hooks
```

`skill --install` writes `.claude/skills/slicer/SKILL.md`,
`.agents/skills/slicer/SKILL.md` and `.grok/skills/slicer/SKILL.md` in the
project, never in your home directory. It writes all or none; a file with other
text needs `--force`. `--output PATH` writes one copy to a path of your choice.

`hooks` prints the settings snippet. `--install` merges it into
`.claude/settings.json` and keeps your other settings. It refuses a symlink, a
file that is not a JSON object, and, without `--force`, a conflicting slicer
hook.

The hook runs `slicer ai guard`, which denies a tool call that would read or
edit tracking files directly. It answers through its output and always exits 0.

## Slice relays

In a slice relay, separate agents implement and review one slice, with an
orchestrator between them. The roles and their rules are the relay contract.
This page does not repeat it; print the current one:

| Command | Prints |
| --- | --- |
| `slicer ai relay` | The relay contract. |
| `slicer ai relay-orchestrator` | The orchestrator's instructions. |
| `slicer ai relay-brief ID` | The brief for one slice. |

`relay-brief` needs `--worktree`, `--branch`, `--run`, `--step`,
`--well-specified yes|no` and `--split yes|no`. It also takes `--parallel ID`,
`--prefer-agent` and `--select ROLE=ROW_ID`. It only reads: it records no run.

Setting `relay_contract` pins a contract version. If slicer serves another one,
the relay commands refuse with `contract_mismatch` and `check` warns.

## Role matrix

The matrix says which agent, vendor, model and reasoning level to use for each
role. It lives in `.slicer/relay-roles.json` and renders to
`.slicer/render/RELAY-ROLES.md`.

```sh
slicer relay-roles init                  # or: slicer ai relay --init-roles
slicer relay-roles show
slicer relay-roles recommend S01 --well-specified yes --split no
```

The matrix has rows for `implementer`, `reviewer`, `gate`, `architect` and
`orchestrator`. A row may carry conditions on size, effort, importance, urgency,
well-specified, split and sliver. Rules are short texts that apply to the whole
matrix. A row or rule id is never issued twice.

`recommend` picks, for each role:

1. the row named by `--select`, which must be eligible;
2. otherwise the first eligible row for `--prefer-agent`;
3. otherwise the first eligible row in matrix order.

It lists the other eligible rows as alternatives. It looks only at the item, the
matrix and these options, never at the environment.

`relay-roles apply` makes several changes at once, or replaces the whole matrix.
It is all or nothing. A change set may name the revision it expects; a
different one is refused with `stale_revision`.

`relay-roles rule-edit` takes the new rule text as an argument, or reads it from
`--file`, which avoids shell quoting (give one of the two, not both).

## Relay runs

`slicer relay-run` records what happens in a relay, so you can follow it from
the command line or the [TUI board](tui.md#catalog-roles-and-relays).

| Command | Records |
| --- | --- |
| `relay-run begin ID...` | A run; `--worktree PATH`. |
| `relay-run step RUN` | A step: `--phase start\|done\|fail\|wait`. |
| `relay-run ask RUN` | A question: `--step`, `--title`, two to four `--option LABEL:SUMMARY`. |
| `relay-run answer RUN QUESTION_ID` | The answer: `--option` or `--text`; `--get` reads it. |
| `relay-run end RUN` | The outcome: `--outcome pass\|fail\|stopped`. |

`relay-run list` shows runs and `relay-run stats` summarises them.

- A waiting step names what it waits on: `--waiting-on owner|approval`
  (default `owner`).
- A run with no event for 30 minutes and no waiting step is stale.
- `land` refuses an item while an active run names it.

The record is a local log, not roadmap state: it is not committed, rendered or
checked. In git it is shared by all worktrees
(`slicer/relay-runs.jsonl` under the common git directory). Outside git, or for
a project below the top of its worktree, it is `.slicer/relay-runs.jsonl`. A
sandbox that cannot write the shared file uses the checkout's own one, and
`end` copies the run into the shared file.
