# Releasing

A release is a version tag `vX.Y.Z`. The tag's version is the version stamped
into the binary. Versions are slicer-go's own, starting at 1.25.0: parity is
pinned to Python slicer 1.24.0, and a Python wrapper release takes the version
of the Go binary it bundles. Tagging, creating the GitHub Release and uploading
its files are owner actions. The build workflow only builds artifacts. The
Python wrapper is released from its own repository, `squalor-xyz/slicer`, by a
version tag there; nothing here triggers it.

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

## Profile-guided optimization

`BenchmarkCommands` (`cmd/slicer/bench_test.go`) runs six read commands in
process: `check`, `plan-parallel --json`, `list --json --lean`,
`status --json --lean`, `next --ready --json --lean` and `relay-roles show`.
It runs them against a copy of the `.slicer/` directory of the project named
by the `SLICER_BENCH_ROOT` environment variable, so that project is never
written. Exit status 2 is accepted; the benchmark skips when the variable is
unset. Run every command below from the module root, with `SLICER_BENCH_ROOT`
set to a project directory, for example `/path/to/project`.

1. Baseline without a profile, 10 runs for the median:

   ```sh
   SLICER_BENCH_ROOT=/path/to/project go test ./cmd/slicer -run '^$' -bench BenchmarkCommands -count 10 -pgo off
   ```

2. Collect the profile into `cmd/slicer/default.pgo`:

   ```sh
   SLICER_BENCH_ROOT=/path/to/project go test ./cmd/slicer -run '^$' -bench BenchmarkCommands -benchtime 20x -pgo off -cpuprofile cmd/slicer/default.pgo
   ```

   `go test` leaves a `slicer.test` binary in the module root; delete it and
   never commit it.

3. Measure with the profile: the command of step 1 with `-pgo auto` in place
   of `-pgo off`. Compare the binary size with and without the profile:

   ```sh
   go build -pgo off -o slicer.nopgo ./cmd/slicer
   go build -o slicer.pgo ./cmd/slicer
   ls -l slicer.nopgo slicer.pgo
   ```

   Delete both binaries afterwards.

The profile is kept only if the sum of the median ns/op over the six
sub-benchmarks is at least 3% lower with the profile and no sub-benchmark is
more than 2% slower.

Outcome: not adopted. Measured on 2026-12-15 on the ork roadmap, 10 runs per sub-benchmark: the sum of the median ns/op was 4.65% higher with the profile (829 ms without, 867 ms with), so it misses the 3% bar; `plan-parallel` was 28.11% slower and `next` 26.24% slower, both over the 2% limit; the binary grew from 12171042 to 12362211 bytes (+1.57%). Run-to-run swings of 13-30% were seen. No profile is committed.
