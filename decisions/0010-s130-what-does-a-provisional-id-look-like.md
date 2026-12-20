---
{
  "id": 10,
  "title": "S130: what does a provisional id look like?",
  "status": "decided",
  "key": "ids.provisional-format",
  "asked_by": "Claude",
  "decided_by": "Jon",
  "via": "interactive question, ork session 2026-12-19",
  "created": "2026-12-18",
  "decided_at": "2026-12-19",
  "context": "Owner calls on S130 (notes 2026-12-13): slicer sync assigns the official id; provisional ids are renumbered on pull/push with references rewritten; not CI-assigned; split in two, provisional ids at add time first. The format is needed before part 1 can be specced.",
  "options": [
    {
      "label": "a",
      "summary": "Prefix, underscore and 6 random lowercase hex digits, for example S_3f9a2c (valid under ids.IsValid, sorts after every official id, never parses as a number of the scheme)",
      "tradeoffs": "Collision odds 1 in 16.7M per pair; carries no meaning; short"
    },
    {
      "label": "b",
      "summary": "Prefix, the branch or worktree name and a counter, for example S-mybranch-1",
      "tradeoffs": "Readable; long; a branch name may hold characters ids refuse and must be slugged; two clones on the same branch name can still clash"
    },
    {
      "label": "c",
      "summary": "Official-looking id from a per-branch block of numbers (for example branch k takes next_id+1000k)",
      "tradeoffs": "No renumber for most items but blocks waste numbers and need coordination, which is the clash S130 removes"
    }
  ],
  "recommendation": {
    "label": "a",
    "reasoning": "Ids must match ids.IsValid (internal/ids/ids.go:20, letters, digits, . _ -), so a marker like ~ is out. A random hex tail needs no coordination between branches, and the underscore keeps ids.ParseID from reading it as a number of the scheme, so next_id is untouched until reconcile."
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
