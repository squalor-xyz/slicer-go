# Working on slicer-go

Read the slice and relevant source before changing code. This repository ports
the Python slicer; see ARCHITECTURE.md for the package map. User-facing
behaviour is in `docs/`; a test requires `docs/commands.md` to name every
command.

## Commands

Use Go 1.26 or later. Only the TUI (`internal/tui`) has external Go
dependencies: Bubble Tea, Bubbles and Lip Gloss, with the modules they require.

```sh
go build ./...
go vet ./...
go test ./...
go run ./cmd/slicer --version
```

The version command prints `slicer 0.0.0-dev`.

The parity harness (`parity/`, see `parity/README.md`) compares slicer-go with
the Python slicer. From a checkout next to the Python slicer repository, run:

```sh
SLICER_PY_SRC=../slicer/src go test ./parity/...
```

A relative `SLICER_PY_SRC` resolves against the module root. Set an absolute
path to the actual reference checkout when using a worktree. Without the
Python source or `python3`, `TestParity` skips.
Do not modify the Python reference repository.

## What a change must not break

These invariants carry over from Python AGENTS.md and govern the port as the
corresponding features arrive:

- JSON is canonical state. Generated output under `.slicer/render/` is never
  parsed back as state.
- Output is deterministic: checks compare bytes, JSON keys and formatting have
  fixed order, and renders contain no timestamps.
- The core uses only the Go standard library. Add no third-party dependencies.
  The one exception is the TUI: `internal/tui` alone may import
  `charm.land/bubbletea/v2`, `charm.land/bubbles/v2` and
  `charm.land/lipgloss/v2` (owner decision 2026-12-04).
- Project-specific paths, statuses and headings belong in configuration, never
  hardcoded in the core.
- Roadmap mutations go through `internal/ops`, never CLI or UI handlers.
  `internal/queries` remains read-only. Legacy and outline parsers, when ported,
  remain pure: text in, structured values out, no I/O.
- The VCS command allowlist stays closed. The slicer product does not commit,
  push or tag.
- Import and migration are all-or-nothing: collect every problem and refuse
  the entire input before writing anything.
- Error codes are the contract; human-readable messages may change, codes change
  only when their meaning changes.

## Decisions (adj)

This repo logs decisions with `adj`. Agents ask, check and read; only the owner decides, so never run `adj decide`, `adj reject`, `adj supersede` or `adj narrow`.

**Exception: the owner states the decision.** If the owner states a decision in the session, either in a chat reply or in answer to an interactive question, the agent records it on the owner's behalf:
- Run `adj ask` first if the question is not recorded yet.
- Then run `adj decide`, and `adj supersede` or `adj reject` if the owner's decision calls for it.
- Pass `--by` with the owner's name, `--recorded-by` with the agent's name, and `--via` with how and where the owner said it (for example "interactive question, Claude Code session ID, date").
- Quote the owner's words in `--why`.

Anything the owner did not decide stays an open question.

- Before you ask, check: `adj check "storage.engine"`. The query is one quoted substring of a title, key, tag, ref or decision. Line 1 is `decided`, `open`, `closed` or `not found`; the exit code is 0 for all four. If `decided`, follow it. If `open`, the question is already waiting: do not ask again. If `closed` (rejected, withdrawn or superseded), read its Rationale (`adj show ID`) before asking, and do not re-ask a rejected question. If `not found`, ask.
- Read decisions in force: `adj context --key-prefix storage`. One record: `adj show ID`.
- Ask once: `adj ask "Title" --option "a:Summary" --option "b:Summary" --recommend a --reasoning "Why" --key area.topic --context "Why it matters"`. Repeat `--ref ID` for slice or catalog references. No option fits? Use `--recommend-text "Text"`. Set `ADJ_ASKED_BY` to your name (or pass `--by NAME`).
- Withdraw your own question when you no longer need it: `adj withdraw ID --why "Reason" --by NAME` (never another agent's or the owner's).
- The owner answers from `adj inbox` (oldest first).
- Fix the title, context or option text of an open question: `adj amend ID --title "New"`, also `--context`, `--summary a:Text`, `--tradeoffs a:Text`. Only the owner amends a decided record.
- JSON: `adj show ID --json`, `adj list --json`, `adj inbox --json`, `adj check "QUERY" --json`, `adj context --format json`.
- Exit codes: 0 success, 1 failed (no repo, unknown ID, record not open), 2 usage error.
- If a command reports no repo, tell the owner; do not run `adj init`. Likewise for a duplicate ID: tell the owner; do not run `adj renumber`.

## Slice workflow

Add a test only when it guards a behavior that no test at another level already
verifies (a unit test below it, or a CLI or golden test above it). Keep every
test that definitively prevents breakage or bad behavior; cut a test that is
questionable or repeats another level's check.

Use one new feature branch and one worktree under `.worktrees/<id>` per slice.
Create the worktree before claiming or implementing the slice; never implement
on main. Keep `.worktrees/` out of version control through a local Git exclude.
Do not commit, push or merge unless the owner explicitly asks; in an ork relay,
follow the relay contract for tracking, review and commits.

Read and change tracking state only through the slicer CLI. Never open, search,
parse or edit tracking files, including generated renders. Use `slicer show`,
`slicer config` and the relevant mutation commands.

Write tests first, run focused checks while iterating, and run the full Go test
suite and vet before review. Update behavior documentation in the same diff.
Format Go code with gofmt.
