---
{
  "id": 13,
  "title": "Spec draft of S142 needs an owner answer",
  "status": "open",
  "key": "autopilot.s142-draft",
  "asked_by": "ork autopilot",
  "created": "2026-12-19",
  "context": "Question: How should start handle its index.json and log.jsonl rewrites?\nThe title allows either reporting or avoiding them. A fresh claim and its history line are stored in these two files. The drafted sections assume a report and leave its channel open. If you choose to avoid the writes, the slice needs a new spec.\nOptions:\n1. stderr-line: keep the writes and print one stderr line naming both files; stdout and JSON stay unchanged\n2. output-field: keep the writes and name both files in the text output and in a new JSON field\n3. avoid: keep claims and their history out of the tracked files at start, which needs a new storage design\nRecommend: 1 - it tells the implementer the changes are expected without changing the stdout or JSON that callers parse\nDecision key: start.tracking-report",
  "refs": [
    "S142"
  ],
  "history": [
    {
      "date": "2026-12-19",
      "event": "ask"
    }
  ]
}
---
