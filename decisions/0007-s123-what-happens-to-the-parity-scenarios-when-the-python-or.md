---
{
  "id": 7,
  "title": "S123: what happens to the parity scenarios when the Python oracle is retired?",
  "status": "decided",
  "key": "parity.retire-scenarios",
  "asked_by": "Claude",
  "decided_by": "Jon",
  "via": "interactive question, ork session 2026-12-19",
  "created": "2026-12-18",
  "decided_at": "2026-12-19",
  "context": "S123 retires the Python comparison now that pip installs slicer-go (Python v1.26.0, s627 done). The scenarios in parity/scenarios/ only compare against Python today; internal/cli/track_test.go:545 and :854 read two of them as fixtures. Python s628 (delete the Python implementation) waits on S123.",
  "options": [
    {
      "label": "a",
      "summary": "Delete parity/ whole (harness, drift check, 50 scenarios, e2e sign-off); move the two fixtures internal/cli tests read (begin-write, begin-write-heal) into internal/cli/testdata",
      "tradeoffs": "Smallest slice (S); drops about 50 end-to-end byte checks of whole command runs; internal/cli unit and golden tests remain the only coverage"
    },
    {
      "label": "b",
      "summary": "Keep the scenarios as Go-only golden runs: the harness runs slicer-go only and compares stdout, exit code and .slicer/ bytes with committed golden files (go test ./parity -update rewrites them); delete the Python oracle, the drift check and its CI job",
      "tradeoffs": "Keeps end-to-end byte coverage of .slicer/ trees (the determinism invariant) at the cost of a size M slice and ~50 golden files to review on intended output changes"
    }
  ],
  "recommendation": {
    "label": "a",
    "reasoning": "Owner call 2026-12-13 (Python s627 notes) says the parity harness is retired when the wrapper ships; the wrapper shipped in squalor-slicer v1.26.0 (2026-12-16). internal/cli already has per-command tests and goldens, and AGENTS.md keeps suites lean. Pick b if the e2e .slicer byte checks are worth keeping."
  },
  "decision": "a",
  "rationale": "Jon took the recommendation (option a).",
  "refs": [
    "S123"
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
