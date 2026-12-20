---
{
  "id": 12,
  "title": "Spec draft of S130 needs an owner answer",
  "status": "decided",
  "key": "autopilot.s130-draft",
  "asked_by": "ork autopilot",
  "decided_by": "Jon",
  "via": "standing delegation, ork session 2026-12-20",
  "created": "2026-12-19",
  "decided_at": "2026-12-20",
  "context": "Question: When does a new item get a provisional id?\nContext: adj 10 fixes the format but not when it is used. S141 has no slice yet, so provisional ids stay until it lands.\nOptions:\n1. linked-worktree: Only in a linked git worktree; the main checkout and non-git projects keep official numbers, so two clones' main checkouts can still clash\n2. opt-in: A config key turns it on, and then every add and import is provisional; off by default\n3. always: Every add and import is provisional; no clash from new ids, but no official numbers until S141, and parity scenarios that add items no longer match\n4. off-default-branch: Provisional on any branch but the default one; covers clones on feature branches, but needs a way to know the default branch\nRecommend: 1 - it matches the one-worktree-per-slice workflow, needs no new config, and `vcs.LinkedWorktreeCommonDir` already detects it\nDecision key: ids.provisional-scope\n\nQuestion: What does `next-id` print where provisional ids apply?\nContext: A random id cannot be predicted, and `next-id` is documented as the id the next add would take.\nOptions:\n1. official: Keep printing the next official number and document that add will not take it here\n2. refuse: Fail with an error code that says ids are provisional here\n3. sample: Print a freshly drawn provisional id, which the next add will not reuse\nRecommend: 1 - existing callers keep working, and the number stays useful for `--id`\nDecision key: ids.next-id-provisional\n\nQuestion: What does `import --dry-run` show for provisional ids?\nContext: The dry run lists the ids an apply would hand out, but an apply draws new random ones.\nOptions:\n1. drawn: Show drawn ids in the usual fields and document that apply draws different ones\n2. placeholder: Show a fixed placeholder such as S_?????? for each new provisional entry\nRecommend: 2 - it cannot be mistaken for an id that will exist\nDecision key: ids.import-dry-run",
  "decision": "Q1: 1 linked-worktree. Q2: 1 official. Q3: 2 (recommended).",
  "rationale": "Routine spec-draft question; delegate took the recommendation under Jon's standing delegation (answer myself unless low confidence), 2026-12-20.",
  "refs": [
    "S130"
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
