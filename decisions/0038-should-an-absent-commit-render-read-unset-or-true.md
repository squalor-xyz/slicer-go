---
{
  "id": 38,
  "title": "Should an absent commit_render read (unset) or true?",
  "status": "decided",
  "key": "config.read-unset-commit-render",
  "decided_by": "Jon",
  "via": "standing delegation, ork session 2026-12-21",
  "created": "2026-12-21",
  "decided_at": "2026-12-21",
  "context": "Raised by ork spec draft S152 on 2026-12-21. Exception to adj 32/37 for the one top-level key written only when false.",
  "options": [
    {
      "label": "unset",
      "summary": "Absent reads (unset)"
    },
    {
      "label": "effective-true",
      "summary": "Keep the special case: absent commit_render reads true, the documented default"
    }
  ],
  "recommendation": {
    "label": "effective-true"
  },
  "decision": "effective-true",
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
