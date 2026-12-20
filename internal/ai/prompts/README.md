# Prompt texts

The files here are slicer-go's own. They are committed and edited by hand; they
are no longer generated from the Python slicer's `ai.py`. A `NAME.txt` is a
text constant (`text` in `../texts.go`); a `NAME.json` is a number, tuple, list
or dict (`decode` in `../texts.go`).

S89 (owner, 2026-12-13) added to `INSTRUCTIONS.txt` and `PLAN.txt` (which
`--rest` prints) the sentence about naming the tests that hold literal copies of
a list, and the goldens `instructions.txt`, `instructions-kind.txt`,
`instructions-handoff.txt`, `instructions-handoff-kind.txt` and `rest.txt` under
`../testdata/python/` carry the same sentence.
