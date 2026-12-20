---
{
  "id": 24,
  "title": "S141: should a renumber keep an item's readiness when it rewrites its spec text?",
  "status": "decided",
  "key": "ids.reconcile-readiness",
  "decided_by": "Jon",
  "via": "standing delegation, ork session 2026-12-20",
  "created": "2026-12-20",
  "decided_at": "2026-12-20",
  "context": "Raised by ork spec draft S141 on 2026-12-20.",
  "options": [
    {
      "label": "re-stamp",
      "summary": "When Readiness.Digest matched before the rewrite, set it to the rewritten spec's digest"
    },
    {
      "label": "leave-stale",
      "summary": "Change nothing; the rewritten spec reads stale and needs a new slicer ready"
    }
  ],
  "recommendation": {
    "label": "re-stamp"
  },
  "decision": "re-stamp",
  "rationale": "Routine; delegate took the recommendation under Jon's standing rule: an id swap is not an owner-reviewed change.",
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
