---
{
  "id": 30,
  "title": "Register a merge driver for item files?",
  "status": "decided",
  "key": "storage.item-merge-driver",
  "asked_by": "Jon",
  "decided_by": "Jon",
  "created": "2026-12-20",
  "decided_at": "2026-12-20",
  "context": "Owner answer applied: option 1 (item-aware merge). The item-file registration question below follows from it and was not answered.\n\nQuestion: Register a merge driver for item files?\nOptions:\n1. [change] Register an item driver: add `items/*.json merge=slicer-items` to the generated `.gitattributes`, print its config in `setup-git`, and have the index driver read item files from MERGE_HEAD and HEAD; new projects' init bytes change.\n2. [change] No item driver: git text-merges item files; the index driver checks cross-item rules on the item files it reads; two note adds to one item conflict in git.\n3. [keep] Keep the guard: a split index always conflicts; drop the clean-merge clause of TestMergeIndexSplitLayout.\nRecommend: 1 - it is the only option that merges two edits to one item by the existing rules, which the slice and your answer both require; the cost is a byte change to the Python init golden.\nDecision key: storage.item-merge-driver",
  "decision": "1",
  "rationale": "Answered in ork on 2026-12-21: Register a merge driver for item files?",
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
