# Parity harness

The parity harness runs each scenario through the Python slicer (the oracle)
and through slicer-go, then compares the results byte for byte.

```sh
SLICER_PY_SRC=/path/to/slicer/src go test ./parity/...
```

`SLICER_PY_SRC` names the Python checkout's `src` directory. It defaults to
`../slicer/src`. A relative path resolves against the slicer-go module root,
not the package directory where `go test` runs, so the default finds a Python
checkout next to this repository. In a worktree, set an absolute path.
`TestParity` skips with a message when that directory has no `slicer` package
or `python3` is not on `PATH`. Python runs from source as
`PYTHONPATH=<src> python3 -m slicer`. slicer-go is built from `./cmd/slicer`
once per run. The harness never writes to the Python checkout, and
`PYTHONDONTWRITEBYTECODE=1` stops Python writing `__pycache__` there.

`go test ./parity/ -run TestHarness` tests the harness itself with a fake
implementation and needs no Python.

## Scenarios

Each `scenarios/NAME.json` file is one scenario. `TestParity/NAME` runs it.

```json
{
  "fixture": {".slicer/config.json": "{}\n"},
  "commands": [["--version"], ["show", "S01"]]
}
```

- `fixture` maps a slash-separated path, relative to the working directory, to
  the file's content. Paths must be relative and stay inside the directory.
- `commands` lists the commands in order. Each one is an argument array
  without the program name. Arguments are passed as they are, with no shell.

Unknown fields, trailing data, an empty `commands` list and a bad fixture
path make the scenario file fail to load. A new scenario needs only a new
file and no Go code.

## What is compared

The harness writes the fixture into two fresh directories, one per
implementation. It runs every command in each with that directory as the
working directory. After each command it compares:

- the exit code;
- stdout and stderr;
- every file under `.slicer/`, by path and content. Empty directories are not
  compared.

Each command runs with a fixed environment. Only `PATH` (and `SYSTEMROOT` on
Windows) comes from the caller. `HOME` and `USERPROFILE` are the working
directory. The rest is fixed: `SLICER_NO_CODE_WARNING=1`, `TZ=UTC`,
`LANG` and `LC_ALL` set to `C.UTF-8`, `COLUMNS=80`, the temp directory and the Python I/O
settings.

Before comparison, stdout and stderr are normalised:

- the working directory, in any spelling (as given, absolute, with symlinks
  resolved, or with forward slashes), becomes `<ROOT>`;
- in stdout only, a version token after `slicer ` (`slicer 1.4.2`,
  `slicer 0.0.0-dev`) becomes `slicer <VERSION>`. The `version` scenario
  therefore checks the output's shape and exit code, not the version number.

File contents are compared without normalisation.

A failure reports only the first command that differs, as
`command N of M: [args]`. The report lists the exit codes when they differ,
then a unified diff (`--- python`, `+++ go`) for each of stdout, stderr and
every differing `.slicer/` file. It also lists files that exist on only one
side.
