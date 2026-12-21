---
{
  "id": 31,
  "title": "How should a split merge handle a dependency one side adds and the other side's deletion removes?",
  "status": "decided",
  "key": "storage.split-merge-revision",
  "asked_by": "Jon",
  "decided_by": "Jon",
  "created": "2026-12-20",
  "decided_at": "2026-12-20",
  "context": "Context: the item driver (option 1) is built and tested. The gap below appears only when one side changes items and the other side changes the index.\n\nQuestion: How should a split merge handle a dependency one side adds and the other side's deletion removes?\nOptions:\n1. [keep] Accept gap: keep it documented; the index driver checks cross-item rules only when both sides changed `index.json`, and `slicer verify` reports the leftover reference after such a merge.\n2. [change] Revision counter: add a revision counter to the split header, bumped by every item save, so any branch that edited an item also changes `index.json` and the driver runs for every such merge.\nRecommend: 2 - option 1 lets a clean merge produce a state the merge rules exist to prevent, and option 2 costs one header field that the layout does not have today.\nDecision key: storage.split-merge-revision",
  "decision": "1 - Accept the gap. Option 2 breaks the slice's own Acceptance: a note edit on one item must change only that item's stored file, and a revision counter in the header would rewrite index.json on every item save. slicer verify reports the leftover reference.",
  "rationale": "Answered in ork on 2026-12-21: How should a split merge handle a dependency one side adds and the other side's deletion removes?",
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
