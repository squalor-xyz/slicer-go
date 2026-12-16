---
{
  "id": 4,
  "title": "The benchmark check row cannot pass as written",
  "status": "decided",
  "key": "checks.s135-bench-row",
  "asked_by": "Jon",
  "decided_by": "Jon",
  "created": "2026-12-16",
  "decided_at": "2026-12-16",
  "context": "Question: The benchmark check row cannot pass as written\nOptions:\n1. [change] Retarget: keep the graph tests as the test evidence and run BenchmarkCommands only where SLICER_BENCH_ROOT is set, recording the medians in the S135 note\n2. [change] Add test: add a Go test that runs the BenchmarkCommands commands against the worktree roadmap and fails when it is missing\n3. [keep] Keep as written: keep the row unchanged; the harness reports it red until a run sets SLICER_BENCH_ROOT and selects a test\nRecommend: 1 - the row's purpose is the medians note; `-run NONE` selects no test, so the row cannot give test evidence, and option 2 would add a test only to satisfy the check\nDecision key: checks.s135-bench-row",
  "decision": "1 (change), retarget: the graph tests are the test evidence; run BenchmarkCommands only where SLICER_BENCH_ROOT is set, and record the medians before and after in the S135 note.",
  "rationale": "Answered in ork on 2026-12-16: The benchmark check row cannot pass as written",
  "refs": [
    "S135"
  ],
  "history": [
    {
      "date": "2026-12-16",
      "event": "ask"
    },
    {
      "date": "2026-12-16",
      "event": "decide"
    }
  ]
}
---
