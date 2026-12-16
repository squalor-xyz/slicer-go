---
{
  "id": 2,
  "title": "What starts a squalor-slicer (Python wrapper) release?",
  "status": "decided",
  "key": "release.python-wrapper",
  "asked_by": "Claude Code",
  "decided_by": "Jon Robbins",
  "recorded_by": "Claude Code",
  "via": "chat reply, Claude Code session, 2026-12-16",
  "created": "2026-12-16",
  "decided_at": "2026-12-16",
  "context": "S122 landed the dispatch per the owner's 2026-12-13 call; its first run failed because the token secret was never set.",
  "options": [
    {
      "label": "tag",
      "summary": "A version tag pushed in squalor-xyz/slicer, through its existing publish workflow"
    },
    {
      "label": "dispatch",
      "summary": "A slicer-go GitHub Release sends a repository_dispatch to squalor-xyz/slicer"
    }
  ],
  "recommendation": {
    "label": "tag",
    "reasoning": "Reuses the existing tag-triggered publish; needs no cross-repo token; slicer-go need not know about its wrapper. Cost: one manual tag per release."
  },
  "decision": "tag",
  "rationale": "Owner: \"since the main slicer is the python project and only wraps this one, it should tag and deploy there and therefore use the existing release flow\"; then \"yes, do that\" to replacing the dispatch plan. Replaces the 2026-12-13 dispatch call (S122).",
  "refs": [
    "S122",
    "s627",
    "s628"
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
