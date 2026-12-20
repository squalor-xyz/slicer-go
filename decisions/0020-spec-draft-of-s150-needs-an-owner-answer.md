---
{
  "id": 20,
  "title": "Spec draft of S150 needs an owner answer",
  "status": "decided",
  "key": "autopilot.s150-draft",
  "asked_by": "ork autopilot",
  "decided_by": "Jon",
  "via": "standing delegation, ork session 2026-12-20",
  "created": "2026-12-20",
  "decided_at": "2026-12-20",
  "context": "Question: Which file paths in Implement count as files to edit?\nOptions:\n1. Every path: each backticked file path in Implement counts, including files cited only for reference.\n2. Edit verbs: a path counts only when its line holds add, change, edit, update, delete, remove, rename, move, merge, write or replace as a whole word, in any case.\nRecommend: 2 - Implement often cites files only to read or imitate, and warning on those would be noise.\nDecision key: check.implement-edit-paths\n\nQuestion: How should the Not in this slice boundary affect the warning?\nOptions:\n1. Files only: ignore the boundary, because its free prose is hard to judge and an edit outside Files is already reported.\n2. Boundary paths too: also warn when a file that Implement edits is backticked in the boundary, or lies under a directory backticked there, even if Files lists it.\nRecommend: 2 - the title names the boundary, and backticked paths give a deterministic test, though a boundary that limits only part of a file's change would also warn.\nDecision key: check.implement-boundary",
  "decision": "Q1: 2. Q2: 2 (recommended).",
  "rationale": "Routine spec-draft question; delegate took every recommendation under Jon's standing rule.",
  "refs": [
    "S150"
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
