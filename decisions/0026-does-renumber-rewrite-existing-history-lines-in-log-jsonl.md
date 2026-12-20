---
{
  "id": 26,
  "title": "Does renumber rewrite existing history lines in log.jsonl?",
  "status": "decided",
  "key": "ids.reconcile-history",
  "decided_by": "Jon",
  "via": "standing delegation, ork session 2026-12-20",
  "created": "2026-12-20",
  "decided_at": "2026-12-20",
  "context": "Raised by ork spec draft S141 on 2026-12-20.",
  "options": [
    {
      "label": "append-only",
      "summary": "Leave old lines; add one renumber line per item from old id to new"
    },
    {
      "label": "rewrite",
      "summary": "Change the item field of earlier lines to the new id"
    },
    {
      "label": "append-alias",
      "summary": "Keep old lines and rely on the renumber line as an alias"
    }
  ],
  "recommendation": {
    "label": "append-only"
  },
  "decision": "append-only",
  "rationale": "Routine; delegate took the recommendation under Jon's standing rule: history stays append-only.",
  "refs": [
    "S141"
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
