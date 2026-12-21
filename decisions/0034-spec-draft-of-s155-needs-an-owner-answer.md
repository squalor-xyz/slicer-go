---
{
  "id": 34,
  "title": "Spec draft of S155 needs an owner answer",
  "status": "decided",
  "key": "autopilot.s155-draft",
  "asked_by": "ork autopilot",
  "decided_by": "Jon",
  "via": "standing delegation, ork session 2026-12-21",
  "created": "2026-12-21",
  "decided_at": "2026-12-21",
  "context": "Question: Which Failing tests names does the already-exists warning judge?\nOptions:\n1. Open slices, all names: judge every Go test name of a slice in the open status; started, review, reviewing, done and retired are not judged.\n2. Marked new only: judge only names whose entry carries a `(new` marker, so a slice that names an existing test to change it is never warned.\n3. Open and started: also judge started slices, so the warning fires after implementation begins.\nRecommend: 1 - a slice before start has written no tests, so an existing name is almost always the S1606 mistake; a started slice has the tests by design; no marker convention exists to rely on.\nDecision key: check.failing-test-exists-scope",
  "decision": "1 open slices, all names",
  "rationale": "Routine; delegate took the recommendation under Jon's standing rule.",
  "refs": [
    "S155"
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
