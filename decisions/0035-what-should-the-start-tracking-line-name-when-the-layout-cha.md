---
{
  "id": 35,
  "title": "What should the start tracking line name when the layout changes which files a start writes?",
  "status": "decided",
  "key": "start.tracking-report-layout",
  "asked_by": "Jon",
  "decided_by": "Jon",
  "created": "2026-12-21",
  "decided_at": "2026-12-21",
  "context": "Context: adj 13 approved one stderr line naming `.slicer/index.json` and `.slicer/log.jsonl`. That premise predates schema 12. In the split layout a start writes `.slicer/items/ID.json` and `.slicer/log.jsonl`, not `index.json`, and the current tests pass only because they expect the fixed text. The brief fixes the exact text, so this is a change to the owner's decision.\n\nQuestion: What should the start tracking line name when the layout changes which files a start writes?\nOptions:\n1. [change] Name written files: keep the exact line for an inline index; a split start names `.slicer/items/ID.json` and `.slicer/log.jsonl`. Needs `WriteIndex` to report the paths it wrote.\n2. [change] Name by layout: inline names `.slicer/index.json` and `.slicer/log.jsonl`; split names `.slicer/items/` and `.slicer/log.jsonl`. No store API change.\n3. [keep] Keep fixed line: keep the line as adj 13 decided, and state in the docs that a split start writes `items/ID.json`, not `index.json`.\nRecommend: 1 - it is the only option that stays true for inline starts, split starts and the first save that migrates an inline index (which also creates item files); the cost is a small store API change.\nDecision key: start.tracking-report-layout",
  "decision": "1 - Jon chose 'Name written files' on 2026-12-21: an inline index keeps the exact adj 13 line; a split start names .slicer/items/ID.json and .slicer/log.jsonl, with WriteIndex reporting the paths it wrote.",
  "rationale": "Answered in ork on 2026-12-21: What should the start tracking line name when the layout changes which files a start writes?",
  "supersedes": [
    13
  ],
  "refs": [
    "S142"
  ],
  "history": [
    {
      "date": "2026-12-21",
      "event": "ask"
    },
    {
      "date": "2026-12-21",
      "event": "decide"
    },
    {
      "date": "2026-12-21",
      "event": "supersede",
      "note": "supersedes 13"
    }
  ]
}
---
