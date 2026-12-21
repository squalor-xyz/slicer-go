---
{
  "id": 28,
  "title": "Should renumber also rewrite an item's retire reason, a note's retraction reason and the readiness note? They are per-item text that no adj record covers, and a retire reason such as \"superseded by S_3f9a2c\" is rendered in the roadmap (internal/render/render.go:232).",
  "status": "decided",
  "key": "ids.reconcile-item-reasons",
  "asked_by": "Jon",
  "decided_by": "Jon",
  "created": "2026-12-20",
  "decided_at": "2026-12-20",
  "context": "Question: Should renumber also rewrite an item's retire reason, a note's retraction reason and the readiness note? They are per-item text that no adj record covers, and a retire reason such as \"superseded by S_3f9a2c\" is rendered in the roadmap (internal/render/render.go:232).\nOptions:\n1. rewrite-item-reasons: rewrite `Item.Reason`, `NoteRecord.RetractedReason` and `Readiness.Note` as whole-id mentions\n2. leave-reasons: keep the old id in those fields and only document it\nRecommend: 1 - they are item text like the note records adj 25 already covers, and the old id no longer resolves after a renumber",
  "decision": "Yes, rewrite them too, in line with adj 25 and adj 27 (per-item text that can name an id). Do not block this landing: file it as a follow-up slice.",
  "rationale": "Answered in ork on 2026-12-21: Should renumber also rewrite an item's retire reason, a note's retraction reason and the readiness note? They are per-item text that no adj record covers, and a retire reason such as \"superseded by S_3f9a2c\" is rendered in the roadmap (internal/render/render.go:232).",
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
