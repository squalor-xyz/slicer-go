# Releasing

A release is a version tag `vX.Y.Z`. The tag's version is the version stamped
into the binary, and it matches the Python slicer version that the parity
sign-off compared against (`slicer.__version__` in the Python repository's
`src/slicer/__init__.py`). Tagging, creating the GitHub Release and uploading
its files are owner actions. The workflow only builds artifacts.

## What the workflow does

`.github/workflows/release.yml` runs when a `v*` tag is pushed, or by hand from
the Actions tab with a version. It:

1. refuses a version that is not `X.Y.Z`;
2. runs `go vet ./...` and `go test ./...`;
3. builds static binaries (`CGO_ENABLED=0`, `-trimpath`, `-s -w`) with
   `-ldflags "-X github.com/squalor-xyz/slicer-go/internal/cli.Version=X.Y.Z"`
   for `linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64` and
   `windows/amd64`;
4. writes `slicer_OS_ARCH.tar.gz` (`.zip` for Windows), each holding `slicer`
   (`slicer.exe`), `LICENSE` and `THIRD_PARTY_NOTICES.md`, and a `SHA256SUMS` file;
5. checks the Linux binary prints `slicer X.Y.Z`;
6. uploads the archives and `SHA256SUMS` as a workflow artifact named
   `slicer-X.Y.Z`.

It creates no GitHub Release and pushes nothing.

## Checklist

From a clean `main`:

```sh
go vet ./...
go test ./...
SLICER_PY_SRC=/path/to/slicer/src go test ./parity/...
GOOS=windows go build ./cmd/slicer
GOOS=darwin go build ./cmd/slicer
```

Then, as the owner:

```sh
git tag vX.Y.Z
git push origin vX.Y.Z
```

Watch the Release build workflow. When it is green, download the
`slicer-X.Y.Z` artifact, create the GitHub Release for the tag and attach every
file in it, including `SHA256SUMS`. The install script reads the files by those
names from the release.

## Try a build locally

```sh
go build -trimpath -ldflags "-X github.com/squalor-xyz/slicer-go/internal/cli.Version=X.Y.Z" -o slicer ./cmd/slicer
./slicer --version
# slicer X.Y.Z
```

Without the `-ldflags` option the binary prints `slicer 0.0.0-dev`.
