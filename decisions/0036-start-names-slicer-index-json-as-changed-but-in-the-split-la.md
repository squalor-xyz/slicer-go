---
{
  "id": 36,
  "title": "`start` names `.slicer/index.json` as changed, but in the split layout it changes `.slicer/items/ID.json` instead. Should the line name the files really written? CONFIRMED by my probe.",
  "status": "decided",
  "key": "start.tracking-report",
  "asked_by": "Jon",
  "decided_by": "Jon",
  "created": "2026-12-21",
  "decided_at": "2026-12-21",
  "context": "Question: `start` names `.slicer/index.json` as changed, but in the split layout it changes `.slicer/items/ID.json` instead. Should the line name the files really written? CONFIRMED by my probe.\nOptions:\n1. actual-files: name `.slicer/items/ID.json` for each changed id plus `.slicer/log.jsonl`, and add `.slicer/index.json` only when the save rewrites it\n2. generic: name `.slicer/items/` and `.slicer/log.jsonl`, plus `.slicer/index.json` when the save rewrites it\n3. as-specified: keep the literal line from the slice, naming `index.json` and `log.jsonl`\nRecommend: 1 - the line exists to explain a dirty worktree, and today it names a clean file and omits the dirty one",
  "decision": "Yes - answered with the run question (Jon, 2026-12-21: name the files really written).",
  "rationale": "Answered in ork on 2026-12-21: `start` names `.slicer/index.json` as changed, but in the split layout it changes `.slicer/items/ID.json` instead. Should the line name the files really written? CONFIRMED by my probe.",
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
    }
  ]
}
---
