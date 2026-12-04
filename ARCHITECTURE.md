# Architecture

Module: `github.com/squalor-xyz/slicer-go`. S01 implements only the version
command in `cmd/slicer`. `internal/jsonio` is ported (S05): Python-identical
ordered JSON encoding, an order-keeping decoder, atomic durable file writes
and the JSONL log append. The other internal packages contain package
documentation; their behavior will be ported in later slices.

The package map follows the Shape section of the Python slicer ARCHITECTURE.md.
Python paths below are relative to its `src/slicer/` directory.

| Go package | Python module | Port responsibility |
| --- | --- | --- |
| `internal/errors` | `errors.py` | Error codes and human-readable errors |
| `internal/model` | `model.py` | Data structures and serialization |
| `internal/config` | `config.py` | Configuration and defaults |
| `internal/jsonio` | `jsonio.py` | Deterministic, atomic JSON I/O |
| `internal/ids` | `ids.py` | Identifier rules |
| `internal/store` | `store.py` | Discovery and on-disk state layout |
| `internal/graph` | `graph.py` | Dependency edges |
| `internal/vcs` | `vcs.py` | Allowlisted Git operations |
| `internal/queries` | `queries.py` | Read-only ranking and readiness |
| `internal/ops` | `ops.py` | Single roadmap mutation path |
| `internal/render` | `render.py` | Generated views and byte comparison |
| `internal/sync` | `sync.py` | Derived document lines |
| `internal/verify` | `verify.py` | Integrity verification |
| `internal/check` | `check.py` | Composition of render, sync and verify |
| `internal/cli` | `cli.py` and `cli_*.py` | CLI entry, parsing and handlers |

`cmd/slicer/main.go` is the executable entry point. `parity` is test support
only: it runs JSON scenarios through the Python slicer and slicer-go and
compares their output and `.slicer/` trees (see `parity/README.md`). Additional
Python modules
listed in Shape, including templates, migration and the TUI, are outside this
scaffold.

As behavior is ported, JSON in the checkout remains canonical and generated
Markdown remains a projection that is never read back. Roadmap mutations go
through ops and store to jsonio; queries remain read-only. Check compares render
and sync output and composes verification without repairing state. The core uses
only the Go standard library.
