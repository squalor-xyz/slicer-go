# Generated prompt texts

The files here are written by `../generate.py`, not by hand (except the
divergences below): each is a module-level constant of the Python slicer's
`ai.py`. A `NAME.txt` is a text
constant exactly as Python holds it; a `NAME.json` is a number, tuple, list or
dict. Run

```sh
python3 -I -B internal/ai/generate.py --py-src /path/to/slicer/src --out DIR
```

and copy `DIR/prompts/` here and `DIR/golden/` to `internal/ai/testdata/python/`.
`TestPrompts_RegenerateMatchesCommitted` fails when a committed file differs from
a fresh run, so a change in `ai.py` shows up as a diff of these files.

## Divergences from Python

slicer-go is primary and Python parity is frozen, so a few files are edited by
hand. The test ignores them; do not copy them over from a run.

- S89 (owner, 2026-12-13): `INSTRUCTIONS.txt`, `PLAN.txt` (which `--rest`
  prints) and the goldens `instructions.txt`, `instructions-kind.txt`,
  `instructions-handoff.txt`, `instructions-handoff-kind.txt` and `rest.txt` add
  the sentence about naming the tests that hold literal copies of a list.
