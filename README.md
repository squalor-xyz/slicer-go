# slicer-go

A Go port of slicer, the repository-local roadmap tool.

S01 provides the Go module, package scaffolding and version command. S02 adds
the parity harness in `parity/`, which compares slicer-go with the Python
slicer; see [parity/README.md](parity/README.md). S11 adds the full command
line: every Python command and flag parses, and `--version` and `--about`
work. A command without a ported handler fails with code `not_implemented`.
Roadmap operations arrive in later slices.

Requires Go 1.26 or later. The core has no external dependencies; the terminal
UI (`slicer tui` or `slicer ui`) uses Bubble Tea, Bubbles and Lip Gloss.

```sh
go build ./...
go run ./cmd/slicer --version
# slicer 0.0.0-dev
go vet ./...
go test ./...
```

CI runs vet and tests on Linux, macOS and Windows.

See [ARCHITECTURE.md](ARCHITECTURE.md) for the package map and
[AGENTS.md](AGENTS.md) for contribution rules and the parity command.

## License

Apache-2.0; see [LICENSE](LICENSE). The terminal UI links the third-party Go modules listed in
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md), which also carries their license texts.
