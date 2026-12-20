---
{
  "id": 11,
  "title": "S130: what runs the renumber of provisional ids, since slicer never pulls or pushes?",
  "status": "decided",
  "key": "ids.reconcile-trigger",
  "asked_by": "Claude",
  "decided_by": "Jon",
  "via": "interactive question, ork session 2026-12-19",
  "created": "2026-12-18",
  "decided_at": "2026-12-19",
  "context": "Second half of S130 per the owner's 2026-12-13 split. internal/ops/items.go:311 refuseIDTakenElsewhere already refuses an explicit id a sibling worktree filed; ops.IDFloor (items.go:304) keeps new ids clear of siblings.",
  "options": [
    {
      "label": "a",
      "summary": "A slicer command (for example slicer sync --ids, or slicer renumber) that the landing tool runs on main after a merge: it gives each provisional id the next free official id and rewrites references inside .slicer/ (depends_on, parent, discovered_from, cites, slice files and their names, notes, log lines), then renders",
      "tradeoffs": "Explicit and testable; ork's land step must call it (an ork slice); references outside .slicer/ (adj refs, commit messages) keep the provisional id"
    },
    {
      "label": "b",
      "summary": "The merge-index git driver renumbers during the merge",
      "tradeoffs": "Automatic, but a merge driver sees only the three index versions, so it cannot rename slice files or rewrite their text"
    },
    {
      "label": "c",
      "summary": "A git post-merge hook that slicer setup-git installs runs the command in a",
      "tradeoffs": "Automatic for anyone who ran setup-git; hooks are per clone and skipped by some tools"
    }
  ],
  "recommendation": {
    "label": "a",
    "reasoning": "AGENTS.md: the VCS allowlist stays closed and slicer does not commit or push, so slicer cannot act on pull/push itself. The owner's call names slicer sync; today slicer sync only rewrites derived doc lines (internal/sync/doc.go), so the renumber needs its own flag or command that a lander runs."
  },
  "decision": "a",
  "rationale": "Jon took the recommendation (option a).",
  "refs": [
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
