---
{
  "id": 39,
  "title": "On the first start after a migration from schema 11, how should the line name the files?",
  "status": "decided",
  "key": "start.tracking-report-migration",
  "asked_by": "Jon",
  "decided_by": "Jon",
  "created": "2026-12-21",
  "decided_at": "2026-12-21",
  "context": "Context: the owner's answer (2026-12-21) names the files each save wrote. Under that rule, the first save of a schema 11 project writes every item file plus the header, so the migration start's line names all of them. The exact adj 13 line is no longer produced by any start, because saves always write the split layout.\n\nQuestion: On the first start after a migration from schema 11, how should the line name the files?\nOptions:\n1. [keep] List every file: the notice names each item file and the header, as the written-files rule says.\n2. [change] Count item files: the notice names the header and the log, and says how many item files were created, for example `N item files`.\nRecommend: 1 - it follows the decided rule as written, and a migration happens once per project.\nDecision key: start.tracking-report-migration",
  "decision": "1 list every file, per the written-files rule (adj 35); a migration happens once per project.",
  "rationale": "Answered in ork on 2026-12-21: On the first start after a migration from schema 11, how should the line name the files?",
  "refs": [
    "S142"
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
