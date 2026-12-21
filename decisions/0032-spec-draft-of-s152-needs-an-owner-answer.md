---
{
  "id": 32,
  "title": "Spec draft of S152 needs an owner answer",
  "status": "decided",
  "key": "autopilot.s152-draft",
  "asked_by": "ork autopilot",
  "decided_by": "Jon",
  "via": "standing delegation, ork session 2026-12-21",
  "created": "2026-12-21",
  "decided_at": "2026-12-21",
  "context": "Question: How should slicer config KEY report a key that is unset?\nOptions:\n1. Not-set line: print `(unset)` for an unset key and exit 0, matching the existing relay_contract behaviour.\n2. Exit non-zero: print a message to stderr and exit 1 for an unset key.\n3. Both: print `(unset)` on stdout and exit non-zero.\nRecommend: 1 - it matches the existing `(unset)` output for `relay_contract` and breaks no script that reads the value.\nDecision key: config.read-unset-key\n\nQuestion: What counts as unset for a key whose default is an empty string?\nOptions:\n1. Absent from config.json: unset means the file lacks the key, and a stored `\"\"` still reads as an empty line.\n2. Empty value: both an absent key and a stored `\"\"` read as unset.\n3. Defaults only: unset applies only to keys whose default is `\"\"`, not to empty lists such as note_kinds.\nRecommend: 1 - it keeps unset and empty apart, which is the distinction the feedback asked for.\nDecision key: config.unset-meaning",
  "decision": "config.read-unset-key: 1 print (unset), exit 0. config.unset-meaning: 1 unset means absent from config.json; a stored empty string reads as an empty line.",
  "rationale": "Routine; delegate took the recommendation under Jon's standing rule.",
  "refs": [
    "S152"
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
