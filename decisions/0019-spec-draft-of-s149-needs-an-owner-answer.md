---
{
  "id": 19,
  "title": "Spec draft of S149 needs an owner answer",
  "status": "decided",
  "key": "autopilot.s149-draft",
  "asked_by": "ork autopilot",
  "decided_by": "Jon",
  "via": "standing delegation, ork session 2026-12-20",
  "created": "2026-12-20",
  "decided_at": "2026-12-20",
  "context": "Question: Which setting turns on the missing-step and no-entry warnings?\nOptions:\n1. path-only: warn whenever changelog_path is set, which also widens the existing no-entry warning and changes its tests for require_entry unset or false\n2. require-entry: warn only when changelog_require_entry is also on, as the existing no-entry warning does today\nRecommend: 1 - the slice title and the S1991 report both say \"while changelog_path is set\"\nDecision key: changelog.spec-warning-gate\n\nQuestion: Where should a slice with a missing or opted-out changelog step be flagged?\nOptions:\n1. check-only: slicer check, check --item and promote, through the existing function\n2. check-and-start: also print the lines on stderr from slicer start without refusing it, adding internal/cli/track.go, internal/cli/doc.go and internal/cli/lifecycle_test.go\n3. check-start-brief: also add the lines to slicer ai relay-brief, adding the brief code and its tests\nRecommend: 2 - both reports ask for it at start, when the implementer can still act on it\nDecision key: changelog.spec-warning-surface\n\nQuestion: What counts as a slice's changelog step?\nOptions:\n1. add-command: only a changelog add line for the slice's own id in Implement\n2. command-or-entry-file: that line, or the slice's entry file path named in Files or Implement\nRecommend: 1 - the command line carries the entry text, which is what the implementer lacked\nDecision key: changelog.spec-step-form",
  "decision": "Q1: 1. Q2: 2. Q3: 1 (recommended).",
  "rationale": "Routine spec-draft question; delegate took every recommendation under Jon's standing rule.",
  "refs": [
    "S149"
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
