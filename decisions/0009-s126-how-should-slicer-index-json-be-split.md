---
{
  "id": 9,
  "title": "S126: how should .slicer/index.json be split?",
  "status": "decided",
  "key": "storage.index-split",
  "asked_by": "Claude",
  "decided_by": "Jon",
  "via": "interactive question, ork session 2026-12-19",
  "created": "2026-12-18",
  "decided_at": "2026-12-19",
  "context": "ork's .slicer/index.json is 3,668,318 bytes (ls, 2026-12-18); slicer-go's is 307,950. Load and save are internal/store/store.go:257 Load and :373 SaveIndex; the row type is model.Item (internal/model/model.go:37), which carries NoteRecords. A layout call is needed before S126 can be specced; S126 is size L and likely splits into schema+migrate, load/save, and merge driver slices.",
  "options": [
    {
      "label": "a",
      "summary": "One file per item: .slicer/items/ID.json holds the item row with its notes; index.json keeps the header (schema, id scheme, next_id, release targets, preamble, goals, catalog) and the ordered id list",
      "tradeoffs": "One edit rewrites one small file plus the id list only when order changes; most churn gone; biggest change (load, save, staging, merge-index driver, migrate, verify, a schema bump)"
    },
    {
      "label": "b",
      "summary": "Notes out only: each item's note records move to .slicer/notes/ID.json (or into its slice file); index.json keeps every row without notes",
      "tradeoffs": "Smaller change; notes are about half of ork's index (2.25 MB of ~4.0 MB JSON for 2110 items, measured with slicer list --json --all); status, claim and field edits still rewrite the whole index"
    },
    {
      "label": "c",
      "summary": "Shard index.json by id range (for example 100 items per file)",
      "tradeoffs": "Order-sensitive ops (move, sort) rewrite many shards; merge conflicts move rather than vanish"
    }
  ],
  "recommendation": {
    "label": "a",
    "reasoning": "The S126 title targets one edit rewriting the whole index (759 of the last 1003 ork commits touch it). Per-item files remove that for status, claim, note and field edits; the merge-index driver then only has to merge the id list and header. Depends on project.goals-after-wrapper (the current non-goal forbids a new storage format)."
  },
  "decision": "a",
  "rationale": "Jon took the recommendation (option a).",
  "refs": [
    "S126"
  ],
  "history": [
    {
      "date": "2026-12-18",
      "event": "ask"
    },
    {
      "date": "2026-12-19",
      "event": "decide"
    }
  ]
}
---
