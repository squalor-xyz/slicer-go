# slicer-go

A Go port of slicer, the repository-local roadmap tool. It keeps a roadmap, and
the written specs behind it, as JSON inside the repository it describes.

## Install

A release provides one static binary, with no runtime to install, for Linux and
macOS (amd64 and arm64) and Windows (amd64). On Linux or macOS:

```sh
curl -fsSL -o install.sh https://raw.githubusercontent.com/squalor-xyz/slicer-go/main/install.sh
sh install.sh
```

The script downloads the archive for your system, checks it against the
release's `SHA256SUMS` and installs `slicer` into `~/.local/bin`. It needs
`curl`, `tar` and `sha256sum` or `shasum`. Choose another version or directory
with `sh install.sh --version X.Y.Z --dir DIR` (or `SLICER_VERSION` and
`SLICER_INSTALL_DIR`). Add the directory to `PATH` if the script says it is
missing.

On Windows, unzip `slicer_windows_amd64.zip` from the
[releases page](https://github.com/squalor-xyz/slicer-go/releases) and put
`slicer.exe` on `PATH`. To build from source instead, see below. Maintainers:
see [RELEASING.md](RELEASING.md).

## Relation to the Python slicer

slicer-go is a port of the Python [slicer](https://github.com/squalor-xyz/slicer)
(`pip install squalor-slicer`). It matches the Python slicer's text, JSON, error
codes and file bytes, and the [parity harness](parity/README.md) compares the two
byte for byte. The comparison is against Python slicer 1.24.0; slicer-go
releases have their own version numbers, starting at 1.25.0. Some Python
commands and options are not ported; see
[the differences](docs/commands.md#differences-from-the-python-slicer).

## Build from source

Requires Go 1.26 or later. The core has no external dependencies; the terminal
UI (`slicer tui` or `slicer ui`) uses Bubble Tea, Bubbles and Lip Gloss.

```sh
go build ./...
go run ./cmd/slicer --version
# slicer 0.0.0-dev
go vet ./...
go test ./...
```

CI runs vet and tests on Linux, macOS and Windows. Without release flags the
binary prints `0.0.0-dev`.

## Documentation

| Page | Covers |
| --- | --- |
| [Commands](docs/commands.md) | Every command, options, exit statuses, differences from the Python slicer |
| [Configuration](docs/configuration.md) | `config.json` keys and environment variables |
| [How it works](docs/how-it-works.md) | State, rendering, ranking, lifecycle, check, merging |
| [Terminal view](docs/tui.md) | The TUI and its keys |
| [Import and migrate](docs/import.md) | The outline format and legacy slice trees |
| [Agents and relays](docs/agents.md) | Agent instructions, the role matrix, relay runs |

Some Python commands and options are not ported yet; see
[the differences](docs/commands.md#differences-from-the-python-slicer).

## Development

See [ARCHITECTURE.md](ARCHITECTURE.md) for the design and the package map, and
[AGENTS.md](AGENTS.md) for contribution rules and the parity command. The parity
harness compares slicer-go with the Python slicer; see
[parity/README.md](parity/README.md).

## License

Apache-2.0; see [LICENSE](LICENSE). The terminal UI links the third-party Go modules listed in
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md), which also carries their license texts.
