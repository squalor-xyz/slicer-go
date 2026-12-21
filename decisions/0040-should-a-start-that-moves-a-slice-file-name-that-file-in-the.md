---
{
  "id": 40,
  "title": "Should a start that moves a slice file name that file in the tracking line?",
  "status": "decided",
  "key": "start.tracking-report-slices",
  "asked_by": "Jon",
  "decided_by": "Jon",
  "created": "2026-12-21",
  "decided_at": "2026-12-21",
  "context": "Context: a start that moves a slice file (for example S04 going from `slices/done/` back to the open folder, as in TestStart_ClaimsAndCountsAttempts) writes a file under `.slicer/` that the line does not name. The written-files rule (adj 35) covers the index and history files this slice's line names. Whether it covers slice moves has not been decided.\n\nQuestion: Should a start that moves a slice file name that file in the tracking line?\nOptions:\n1. [change] Name slice moves: a start that moves a slice file adds its new path to the line, such as `.slicer/slices/S04.json`.\n2. [keep] Leave slice files out: the line names only the index files and the history, as the brief's Why describes.\nRecommend: 1 - the written-files rule covers every file the start wrote, and a moved slice file shows as a change in a fresh worktree, which is the dirt this slice is meant to explain.\nDecision key: start.tracking-report-slices",
  "decision": "1 name slice moves: the written-files rule (adj 35) covers every file the start wrote, including a moved slice file.",
  "rationale": "Answered in ork on 2026-12-21: Should a start that moves a slice file name that file in the tracking line?",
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
