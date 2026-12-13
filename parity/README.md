# Parity harness

The parity harness runs each scenario through the Python slicer (the oracle)
and through slicer-go, then compares the results byte for byte.

```sh
SLICER_PY_SRC=/path/to/slicer/src go test ./parity/...
```

`SLICER_PY_SRC` names the Python checkout's `src` directory. It defaults to
`../slicer/src`. A relative path resolves against the slicer-go module root,
not the package directory where `go test` runs, so the default finds a Python
checkout next to this repository. In a linked worktree where that default
path does not exist, the default is `../slicer/src` beside the main checkout
(found with `git rev-parse --git-common-dir`). An absolute path always works.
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

- `stubs` (optional) maps a bare command name to the text of an executable
  script. The harness writes each stub, mode 0o755, into `.parity-stubs/` in
  the working directory, outside `.slicer/` so it is never compared, and puts
  that directory first on `PATH`. A scenario uses it to stand in for a tool
  such as `gh`. A name with a path separator, `.` or `..` fails to load.

- `symlinks` (optional) maps a slash-separated path, relative to the working
  directory, to the target of a symbolic link made there. The harness makes the
  links after the fixture and before the first command. The link path is
  checked like a fixture path. The target is relative to the link's directory
  and must stay inside the working directory; an empty, absolute or escaping
  target fails to load.

Unknown fields, trailing data, an empty `commands` list and a bad fixture
path make the scenario file fail to load. A new scenario needs only a new
file and no Go code.

## Sign-off scenarios

`scenarios/e2e/` holds the parity sign-off. `TestParity` does not read this
directory; two tests do:

- `TestParity_E2E_PythonOwnRoadmap` copies the Python checkout's own
  `.slicer/` (the one beside `SLICER_PY_SRC`, so it follows Python `main`) and
  runs every read command in `python-own-roadmap.json` on it, then `show` and
  `deps` for up to eight of its slice files, spread from the first to the last.
  Each command is its own subtest. The scenario's fixture stays empty; the test
  fills it. It skips when the checkout has no `.slicer/`.
- `TestParity_E2E_Mutation` runs `mutation.json`: one project from `init` to
  `done`, with edits, readiness, start, handoff, changelog and render. It
  avoids what the harness cannot compare: a note's random id and `created_at`,
  the text of `log` with its times, and an actor that defaults to the directory
  name (pass `--owner`).

The Python version is part of the sign-off. The drift job pins Python 3.12;
text such as the `jsonio` decode detail comes from CPython and may read
differently in 3.13 and later.

Accepted divergence (owner, 2026-12-09, decision key
`parity.short-title-non-string`): a `short_title` that is not a string, for
example `5`, makes Python's `graph.mermaid` fail with `AttributeError`. slicer-go
falls back to the title. Python's crash is a bug, not a contract, so the port
keeps the fallback and no scenario covers it.

Accepted divergence (owner, 2026-12-12, S114): `find --in` accepts `notes` in
slicer-go, so its unknown-field error lists "id, title, short_title, findings,
body, notes" where Python lists the first five. No scenario passes an unknown
--in field; `internal/cli/queue_test.go` covers the Go message. Notes search is
Go-only (S99), so the own-roadmap scenario's find names the five shared fields
and leaves notes out.

Known divergence (2026-12-13, S127): slicer-go's Check lint skips backticked
spans in an Acceptance block (S97) and warns when a Files directory is missing
(S103). Python does neither, and the own-roadmap fixture holds only `.slicer/`,
so the own-roadmap scenario does not run `check`. The `check` scenario compares
check on a controlled fixture.

Accepted divergence (owner, 2026-12-13, S89): the `ai instructions` text in
slicer-go also tells planners to name in Files the tests that hold literal
copies of a list a slice changes. `ai instructions`, `ai instructions --rest`
and `ai --rest` are in no scenario; `internal/ai/texts_test.go` and
`internal/cli/ai_test.go` compare the Go text with the goldens in
`internal/ai/testdata/python/`.

Accepted divergence (owner, 2026-12-13, S92, decision key
`parity.scope-words-key-listing`): slicer-go alone has the config key
`scope_words`, so the error for an unknown config key lists it after
`relay_contract`. The harness drops `, scope_words` from that list in slicer-go's
stdout and stderr before comparing. The key is written only when nonempty, so
`init` and `config` output match Python. S125 adds `commit_render` to that
Go-only list; it is omitted from config output when true.

Go-only line (S128, dropped by S132): slicer-go's Check lint warns when a live
slice's Check line holds two or more backticked commands, in text output as a
`warn:` line and in `--json` as an element of `warnings`. Python 1.24.0 has no
such lint. The harness drops that line and element from Go's stdout and stderr
before comparing; Go's own check output is unchanged.

Accepted divergence (owner, 2026-12-12, S74): `slicer check` in slicer-go also
compares the test files of live slices before review (`_test.go` paths and Go
test names in Failing tests against Files), so it prints warnings Python does
not. No scenario covers them; `internal/check/lines_test.go` covers the Go
lines. The `check` scenario names a `_test.go` file in the Files of S01 so that
both sides print the same.

Accepted divergence (S75, S82, S94, S95, S124): slicer-go alone has the flags
`check --item` (S75), `list --touching` (S82), `relay-roles rule-edit --file`
(S94), `log --oldest-first` (S95) and `check --summary` (S124). The upstream
drift check accepts these extra flags.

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
  `slicer 0.0.0-dev`) becomes `slicer <VERSION>`, but only for commands
  whose args include `--version`. The `version` scenario therefore checks
  the output's shape and exit code, not the version number;
- in stdout only, a claim's `"at"` timestamp (`"at": "YYYY-MM-DDTHH:MM:SSZ"` or
  the compact form `"at":"YYYY-MM-DDTHH:MM:SSZ"`) becomes `"at": "<WHEN>"`,
  matching both with and without a space after the colon;
- in stdout only, the time of a readiness line (`Ready: true (BY, TIME)`, as
  `show` prints it) becomes `<WHEN>`; the line must match whole;
- in stdout only, for commands whose first argument is `snapshot`, the
  `"slicer"` value becomes `<VERSION>` and each 12-digit hexadecimal
  `"fingerprint"` becomes `<FINGERPRINT>`, because a fingerprint hashes the
  version with file times and file numbers. A `null` fingerprint and every
  `revision` are compared as printed. A fixture cannot name its own absolute
  path, so no scenario holds a project with `--since`; the Go tests cover that.

File contents are compared without normalisation, except that in
`.slicer/log.jsonl` each `"when": "YYYY-MM-DDTHH:MM:SSZ"` becomes
`"when": "<WHEN>"`, because each implementation stamps history lines with the
time it ran, and in every `.slicer` JSON file each `"at": "YYYY-MM-DDTHH:MM:SSZ"`
(the time a claim or readiness was taken) becomes `"at": "<WHEN>"`. A note's
`created_at` and timestamps printed by commands, such as `log`'s text, are still
compared.

A failure reports only the first command that differs, as
`command N of M: [args]`. The report lists the exit codes when they differ,
then a unified diff (`--- python`, `+++ go`) for each of stdout, stderr and
every differing `.slicer/` file. It also lists files that exist on only one
side.

## Upstream drift check

The drift check compares the CLI surface of the Python slicer with that of
slicer-go, so new upstream features show up as a failing report:

```sh
go run ./parity/drift --py-src /path/to/slicer/src
```

Run it inside the slicer-go module. `parity/drift/extract.py` runs as
`python3 -I -B` and prints the Python surface as JSON:

- commands and their option strings, from `slicer.cli_parser.build_parser()`.
  Nested subcommands are followed whatever their `dest`; a nested command's
  path joins the names with `/` (`relay-roles/recommend`). The global flags
  sit under the path `__top__`. An alias is a command path of its own on both
  sides, so one that only Python has prints `missing command` and one that
  only slicer-go has prints `extra command`;
- the schema, config, roles and render-format versions;
- the error codes: every string literal passed as `code=` under
  `src/slicer`, the `code` attribute of `SlicerError` and of every class
  derived from it, and the members of `INTERNAL_CODES` in `errors.py`.

The Go commands and flags come from the `internal/cli` command table
(`cli.Surface`), with the same `__top__` and `/` path rules; an alias such as
`ui` is its own path, as in Python. The Go versions are the constants of the
packages that own them: `config` is `config.SchemaVersion`, `render` is
`render.RenderFormat`, `roles` is `roles.Version` and `schema` is
`model.SchemaVersion`. The Go error codes are the catalog
`errors.KnownCodes()` returns; a code Python raises that the catalog lacks
reports as `missing code`. `not_implemented` is not in the catalog: it is
Go's answer for a command not ported yet and Python has no such code.

The report prints one sorted line per difference:

- `missing command|flag|version|code: ...`: in Python but not in slicer-go,
  that is not yet ported;
- `extra command|flag|version|code: ...`: in slicer-go but not in Python;
- `version NAME: Python N, Go M`: both sides have the version, with different
  values.

Flags are compared only for commands that both sides have; a command that only
Python has prints one `missing command` line. With no differences the check
prints `no drift`.

Accepted extra flags are listed in `parity/drift/main.go`
(`acceptedExtraFlags`), each as a command path and flag. They print no line and
do not fail the check. Only flags can be accepted: every missing line, every
other extra and every version mismatch still fails.

Exit codes: 0 when there is no drift, 1 when there is drift, 2 when the check
itself fails (bad flags, `extract.py` failing). Python's stderr, warnings and
tracebacks included, passes through to stderr and is never parsed as JSON.

CI runs the check in the `drift-check` job against the Python repository's
`main`, on every push and pull request, with Python 3.12. The job also runs
`go test ./parity/` with `SLICER_PY_SRC` set to that checkout. A difference
fails the job.
