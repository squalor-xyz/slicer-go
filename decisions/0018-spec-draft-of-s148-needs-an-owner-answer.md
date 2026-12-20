---
{
  "id": 18,
  "title": "Spec draft of S148 needs an owner answer",
  "status": "decided",
  "key": "autopilot.s148-draft",
  "asked_by": "ork autopilot",
  "decided_by": "Jon",
  "via": "standing delegation, ork session 2026-12-20",
  "created": "2026-12-20",
  "decided_at": "2026-12-20",
  "context": "Question: What should slicer refs do with a path that leaves the project root, such as ../REPO/PATH?\nThe answer also settles whether `outside_root` makes `refs` exit 1. The draft above covers only what all three options share. Option 2 also needs the sibling location worked out from a linked worktree, because `../slicer` from `.worktrees/ID` does not reach the sibling checkout.\nOptions:\n1. report: never read outside the root; report outside_root and count it as clean, so it does not make refs exit 1\n2. resolve: check the file in the sibling checkout beside the main checkout, with --fix rewriting moved lines; report outside_root as clean only when the sibling is absent\n3. flag: never read outside the root; report outside_root and count it as needing attention, so refs still exits 1\nRecommend: 1 - it ends the false missing_file reports, and results do not depend on what is checked out beside the project\nDecision key: refs.outside-root\n\nQuestion: What should slicer refs do with a bare path that the text means for a sibling repository?\nIn s659 and s680, `docs/agents.md:340` meant the Python repository, but this project has a file at the same path, so `refs` reported `out_of_range`. Option 2 would add code, tests and files beyond the draft above.\nOptions:\n1. explicit: leave bare paths as project paths; document that a sibling reference is written ../REPO/PATH\n2. infer: when a bare path fails here and the slice cites a ../REPO/ path, try it against that sibling and report it as outside the root if it fits\nRecommend: 1 - guessing from other citations can hide real drift in a project file\nDecision key: refs.sibling-paths",
  "decision": "Q1: 1. Q2: 1 (recommended).",
  "rationale": "Routine spec-draft question; delegate took every recommendation under Jon's standing rule.",
  "refs": [
    "S148"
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
