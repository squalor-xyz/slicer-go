---
{
  "id": 14,
  "title": "Spec draft of S143 needs an owner answer",
  "status": "decided",
  "key": "autopilot.s143-draft",
  "asked_by": "ork autopilot",
  "decided_by": "Jon",
  "via": "standing delegation, ork session 2026-12-20",
  "created": "2026-12-19",
  "decided_at": "2026-12-20",
  "context": "Question: How should check show the final counts and exit status?\nThe title asks for the line at the end. Some feedback (s683, s693) saw only the start of cut output, which a last line does not help; `--summary` shortens the output but does not guarantee that it fits.\nOptions:\n1. separate-line: keep today's closing lines as they are and add one fixed-format last line in every outcome, such as \"check: 4 errors, 9 warnings, exit 1\"\n2. merged-line: fold the counts and exit status into today's closing lines, so the output gains no line\nRecommend: 1 - one format for every outcome is easy to find and read, and the existing closing lines stay the same\nDecision key: check.summary-line\n\nQuestion: Does check also need an errors-only mode besides --summary?\n`--summary` (S124) still prints one line for each item with warnings, so it grows with the roadmap. The draft adds no new flag; option 2 would also change `internal/cli/commands.go` and add a test, and option 3 would change the default output.\nOptions:\n1. summary-is-enough: add no flag, since `--summary` already meets the title's \"summary-only or errors-only mode\"\n2. errors-only-flag: add `--errors-only`, which drops all warning lines and keeps the error lines, closing line and counts\n3. summary-by-default: print per-item warning counts by default and full warnings only on request (asked for in s650; S124 left this to the owner)\nRecommend: 2 - its output does not grow with the number of warnings, and default behaviour does not change\nDecision key: check.errors-only",
  "decision": "Q1: 1 separate-line. Q2: 2 errors-only-flag.",
  "rationale": "Routine spec-draft question; delegate took the recommendation under Jon's standing delegation (answer myself unless low confidence), 2026-12-20.",
  "refs": [
    "S143"
  ],
  "history": [
    {
      "date": "2026-12-19",
      "event": "ask"
    },
    {
      "date": "2026-12-20",
      "event": "decide"
    }
  ]
}
---
