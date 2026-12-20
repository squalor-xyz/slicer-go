---
{
  "id": 8,
  "title": "Revise slicer-go goals now that the Python slicer is a passthrough wrapper?",
  "status": "decided",
  "key": "project.goals-after-wrapper",
  "asked_by": "Claude",
  "decided_by": "Jon",
  "via": "interactive question, ork session 2026-12-19",
  "created": "2026-12-18",
  "decided_at": "2026-12-19",
  "context": "slicer goals --json still reads: feature parity with Python main, byte-compatible state, prove parity by a differential harness and drift check; non-goal: no new storage format and no behaviour that deliberately diverges from Python. Python v1.26.0 (2026-12-16) wraps slicer-go; its release note says platforms without wheels stay on 1.24.0. S126 (split index.json) and S130 (provisional ids) both change the stored format.",
  "options": [
    {
      "label": "a",
      "summary": "Rewrite goals: slicer-go is the slicer; drop the parity and drift-check goals and the 'no new storage format / no deliberate divergence' non-goal; keep one static binary, stdlib-only core, deterministic output, and add: state written by Python 1.24.0 still loads (one-way read compatibility)",
      "tradeoffs": "Unblocks S126 and S130 now; a repo shared with a Python 1.24.0 user stops working after a format change"
    },
    {
      "label": "b",
      "summary": "Keep the goals until S123 lands, then rewrite as in a",
      "tradeoffs": "Same end state, ordered after S123; S126 and S130 stay blocked until then"
    },
    {
      "label": "c",
      "summary": "Keep byte-compatible state as a goal (Python 1.24.0 users on platforms without wheels can still share a repo); drop only the parity/drift goals",
      "tradeoffs": "S126 (index split) and S130 (provisional ids) conflict with it and would be retired or redesigned"
    }
  ],
  "recommendation": {
    "label": "a",
    "reasoning": "Owner calls 2026-12-13 (Python s627 notes): the Python implementation is deleted and the parity harness retired; squalor-slicer v1.26.0 ships slicer-go. S126 and S130 are owner-filed and need a new state format, which the current non-goal forbids."
  },
  "decision": "a",
  "rationale": "Jon chose 'Rewrite goals (Recommended)'.",
  "refs": [
    "S123",
    "S126",
    "S130"
  ],
  "history": [
    {
      "date": "2026-12-18",
      "event": "ask"
    },
    {
      "date": "2026-12-19",
      "event": "decide"
    }
  ]
}
---
