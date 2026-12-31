---
{
  "id": 49,
  "title": "How does an owner clear a migration problem that needs the old row changed?",
  "status": "decided",
  "key": "roles.matrix-migrate-blocked",
  "asked_by": "ork-autopilot",
  "decided_by": "ork-autopilot",
  "created": "2026-12-30",
  "decided_at": "2026-12-30",
  "context": "The slice makes an importance or urgency row a migration problem (Implement 9), and adj 48 refuses every write to an unmigrated file. So the owner could not edit such a row to clear the problem, and `migrate` could never succeed on that matrix. The same holds for a row with split yes and sliver yes. The document records this under \"Open question\".\n\nQuestion: How does an owner clear a migration problem that needs the old row changed?\nRoutine: yes\nOptions:\n1. [change] Drop flag: add `migrate --drop-row ROW_ID`; the row is left out, printed in the report, and re-added by hand afterwards\n2. [change] Strip flag: add `migrate --drop-conditions ROW_ID`; the row keeps its place without the unconvertible conditions, so it matches more slices\n3. [keep] No flag: the owner removes or edits such rows with a schema 3 slicer before migrating\nRecommend: 1 - slices the row never matched keep their picks; the document already proposes it as open, so choosing it only needs the wording settled\nDecision key: roles.matrix-migrate-blocked",
  "decision": "1 - Drop flag",
  "rationale": "Answered by ork on 2026-12-30 under the owner's standing delegation (project setting auto_answer_routine): How does an owner clear a migration problem that needs the old row changed?",
  "refs": [
    "S166"
  ],
  "history": [
    {
      "date": "2026-12-30",
      "event": "ask"
    },
    {
      "date": "2026-12-30",
      "event": "decide"
    }
  ]
}
---
