---
{
  "id": 48,
  "title": "Spec draft of S166 needs an owner answer",
  "status": "decided",
  "key": "autopilot.s166-draft-2",
  "asked_by": "ork autopilot",
  "decided_by": "ork-autopilot",
  "created": "2026-12-30",
  "decided_at": "2026-12-30",
  "context": "Question: Where do conditions live in the new matrix?\nRoutine: yes\nOptions:\n1. On items: exactly one entry per role and size, and each list item may carry round, shape, effort and well-specified conditions\n2. On entries: a role and size may have several entries with different conditions, and the first that matches supplies the list\nRecommend: 1 - it matches the goal of one entry per role and size, and one list shows the whole fallback order\nDecision key: roles.matrix-entry-conditions\n\nQuestion: How do a sized entry and an every-size entry combine?\nRoutine: yes\nOptions:\n1. Replace: the sized entry is the whole list for that size, and the every-size entry serves other sizes\n2. Append: the sized items come first, then the every-size items\n3. No every-size entry: each role lists every size\nRecommend: 1 - migration can keep today's order exactly, at the cost of repeating general items in sized entries\nDecision key: roles.matrix-size-fallback\n\nQuestion: What works on a matrix that has not been migrated?\nRoutine: yes\nOptions:\n1. Read only: `show` and `recommend` work on the old rows, and writes are refused until `migrate` runs\n2. Nothing: every `relay-roles` command except `migrate` refuses\n3. Everything: old files keep reading and writing as schema 3 until you migrate\nRecommend: 1 - running relays keep working, and only one format needs write support\nDecision key: roles.matrix-unmigrated\n\nQuestion: Where are the adj links for history and reasons stored?\nRoutine: yes\nOptions:\n1. On entries: each entry holds a list of adj ids, and notes are removed\n2. On items: each list item holds its own adj ids, and notes are removed\n3. Outside the matrix: adj records carry the references, and the matrix holds no links or notes\nRecommend: 1 - a decision usually sets the order of a whole list\nDecision key: roles.matrix-history\n\nQuestion: How does `recommend` learn which round it is?\nRoutine: yes\nOptions:\n1. Flag: `--round first|after-fix`, with first as the default\n2. Ledger: `recommend` takes a run id and reads the round from the relay-run ledger\nRecommend: 1 - existing calls behave as before, and `recommend` stays independent of the ledger\nDecision key: roles.matrix-round-input\n\nQuestion: How does `migrate` know which reviewer rows are the spec check, spec draft or UI pass?\nRoutine: yes\nOptions:\n1. Flag: you name them with `--role ROW_ID=ROLE[,ROLE]`, and a likely row without a flag is reported as a problem\n2. Rule text: `migrate` reads the row ids from the \"Spec check row (rNN)\" and \"UI pass row (rNN)\" phrases\nRecommend: 1 - rule wording is free text and differs between matrices, so a guess could put a row in the wrong role\nDecision key: roles.matrix-migrate-roles",
  "decision": "roles.matrix-entry-conditions: 1 - On items\nroles.matrix-size-fallback: 1 - Replace\nroles.matrix-unmigrated: 1 - Read only\nroles.matrix-history: 1 - On entries\nroles.matrix-round-input: 1 - Flag\nroles.matrix-migrate-roles: 1 - Flag",
  "rationale": "Decided by ork under the owner's standing delegation (project setting auto_answer_routine): Spec draft of S166 needs an owner answer",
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
