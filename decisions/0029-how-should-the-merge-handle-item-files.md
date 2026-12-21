---
{
  "id": 29,
  "title": "How should the merge handle item files?",
  "status": "decided",
  "key": "storage.item-merge",
  "asked_by": "Jon",
  "decided_by": "Jon",
  "created": "2026-12-20",
  "decided_at": "2026-12-20",
  "context": "Context, all open:\n- Merge design: a split index is always a conflict. Item files merge by git's default text merge (no driver registered). Cross-item checks (dangling deps, status vs reason) are no longer done at merge time.\n- Verify performance: IndexAt runs one git show per item at the commit. Alternatives need a change to the closed VCS allowlist. Accept the cost, or change the allowlist?\n- Duplicate ids: writes refuse them. Is duplicate-id support required?\n- Migration: the first save converts an inline index silently. Explicit `slicer migrate` step instead?\n- Python 1.24.0 compatibility: split repos cannot be shared with Python 1.24.0 after the first save (adj 8). Confirm this is acceptable.\n- Load and save cost: every load and save reads all item files. Acceptable for large projects?\n\nQuestion: How should the merge handle item files?\nOptions:\n1. [change] Item-aware merge: the index merge driver reads each side's item files and merges per item, then re-runs the cross-item checks on the result.\n2. [change] Text merge for item files: register no driver, keep the split-index conflict guard, and move cross-item checks to verify.\n3. [keep] Current state: keep git's text merge and the guard; drop TestMergeIndexSplitLayout from the slice.\nRecommend: 1 - it keeps the slice's rule that edits to different items merge without a conflict, and it keeps the cross-item checks that option 2 would drop.\nDecision key: storage.item-merge",
  "decision": "1",
  "rationale": "Answered in ork on 2026-12-21: How should the merge handle item files?",
  "refs": [
    "S126"
  ],
  "history": [
    {
      "date": "2026-12-20",
      "event": "ask"
    },
    {
      "date": "2026-12-20",
      "event": "decide"
    }
  ]
}
---
