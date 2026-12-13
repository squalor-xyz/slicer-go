# Releasing

A release is a version tag `vX.Y.Z`. The tag's version is the version stamped
into the binary, and it matches the Python slicer version that the parity
sign-off compared against (`slicer.__version__` in the Python repository's
`src/slicer/__init__.py`). Tagging, creating the GitHub Release and uploading
its files are owner actions. The build workflow only builds artifacts; publishing
the GitHub Release also starts the Python repo's publish (see below).

## What the workflow does

`.github/workflows/release.yml` runs when a `v*` tag is pushed, or by hand from
the Actions tab with a version. The build job does not run when a GitHub Release
is published. It:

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

When a GitHub Release is published (see the checklist), its `dispatch` job sends
one `repository_dispatch` (event type `slicer-go-release`, with the bare version
in `client_payload.version`) to `squalor-xyz/slicer`. That starts the Python
repo's Publish workflow, which publishes `squalor-slicer` from the release's
files. The job fails if the secret is missing or the tag is not `vX.Y.Z`.

Manual prerequisite (owner, by hand, once): create a fine-grained personal access
token with access to the `squalor-xyz/slicer` repository only, with Contents set
to read and write, and save it as the repository secret
`SLICER_PY_DISPATCH_TOKEN` in slicer-go. Without it the dispatch job fails and
the Python repo does not publish.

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

Publishing the release runs the `dispatch` job, which triggers the Python repo's
publish. Watch the Publish workflow in `squalor-xyz/slicer` until it is green;
the dispatch job's own run only shows that the dispatch was sent.

## Try a build locally

```sh
go build -trimpath -ldflags "-X github.com/squalor-xyz/slicer-go/internal/cli.Version=X.Y.Z" -o slicer ./cmd/slicer
./slicer --version
# slicer X.Y.Z
```

Without the `-ldflags` option the binary prints `slicer 0.0.0-dev`.
