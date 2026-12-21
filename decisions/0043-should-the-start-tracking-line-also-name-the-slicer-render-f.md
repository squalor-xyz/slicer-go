---
{
  "id": 43,
  "title": "Should the start tracking line also name the `.slicer/render/` files that `start --render` writes?",
  "status": "decided",
  "key": "start.tracking-report-render",
  "asked_by": "Jon",
  "decided_by": "Jon",
  "created": "2026-12-21",
  "decided_at": "2026-12-21",
  "context": "Context: `start --render` also writes files under `.slicer/render/`. The owner's rule (adj 35) names every file a start wrote, and the line does not name render output today. I read the rule as covering tracking state only, because generated render output is not state and listing it would add a line of paths for every roadmap render.\n\nQuestion: Should the start tracking line also name the `.slicer/render/` files that `start --render` writes?\nOptions:\n1. [keep] Leave render output out: the line names only tracking state (slice moves, item files, index header, history), as I read adj 35.\n2. [change] Name render files too: the line also lists each `.slicer/render/` file the start wrote.\nRecommend: 1 - render output is generated and never read back as state, and naming it would flood the line on every render.\nDecision key: start.tracking-report-render",
  "decision": "1 - Leave render output out; the line names only tracking state, as you read adj 35.",
  "rationale": "Answered in ork on 2026-12-21: Should the start tracking line also name the `.slicer/render/` files that `start --render` writes?",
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
