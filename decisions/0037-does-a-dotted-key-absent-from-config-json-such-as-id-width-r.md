---
{
  "id": 37,
  "title": "Does a dotted key absent from config.json (such as id.width) read (unset) too?",
  "status": "decided",
  "key": "config.read-unset-dotted-key",
  "decided_by": "Jon",
  "via": "standing delegation, ork session 2026-12-21",
  "created": "2026-12-21",
  "decided_at": "2026-12-21",
  "context": "Raised by ork spec draft S152 on 2026-12-21.",
  "options": [
    {
      "label": "top-level-only",
      "summary": "Only a top-level key absent from config.json reads (unset); a dotted key reads its effective value"
    },
    {
      "label": "all-keys",
      "summary": "A dotted key whose member is absent also reads (unset)"
    }
  ],
  "recommendation": {
    "label": "top-level-only"
  },
  "decision": "top-level-only",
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
