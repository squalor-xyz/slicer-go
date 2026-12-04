# slicer-go

A Go port of slicer, the repository-local roadmap tool.

S01 provides the Go module, package scaffolding and version command. Roadmap
operations and Python parity tests arrive in later slices.

Requires Go 1.26 or later. The core has no external dependencies.

```sh
go build ./...
go run ./cmd/slicer --version
# slicer 0.0.0-dev
go vet ./...
go test ./...
```

CI runs vet and tests on Linux, macOS and Windows.

See [ARCHITECTURE.md](ARCHITECTURE.md) for the package map and
[AGENTS.md](AGENTS.md) for contribution rules and the future S02 parity command.
