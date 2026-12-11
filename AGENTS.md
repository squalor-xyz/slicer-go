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
