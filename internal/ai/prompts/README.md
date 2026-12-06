# Generated prompt texts

The files here are written by `../generate.py`, never by hand: each is a
module-level constant of the Python slicer's `ai.py`. A `NAME.txt` is a text
constant exactly as Python holds it; a `NAME.json` is a number, tuple, list or
dict. Run

```sh
python3 -I -B internal/ai/generate.py --py-src /path/to/slicer/src --out DIR
```

and copy `DIR/prompts/` here and `DIR/golden/` to `internal/ai/testdata/python/`.
`TestPrompts_RegenerateMatchesCommitted` fails when a committed file differs from
a fresh run, so a change in `ai.py` shows up as a diff of these files.
