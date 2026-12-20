---
{
  "id": 21,
  "title": "Spec draft of S151 needs an owner answer",
  "status": "decided",
  "key": "autopilot.s151-draft",
  "asked_by": "ork autopilot",
  "decided_by": "Jon",
  "via": "standing delegation, ork session 2026-12-20",
  "created": "2026-12-20",
  "decided_at": "2026-12-20",
  "context": "The current error already says that `--render` and `--strict` belong on commands that change state, and gives `slicer start` and `slicer edit` as examples. It does not say what to run instead of `show ID --render`. Once you answer, the Failing tests, Implement and Check text can be narrowed to that one outcome.\n\nQuestion: What should show do when given --render?\nOptions:\n1. better-error: Keep exit 2 on every read-only command, and have the message say to drop the flag and name the command to run, such as `slicer show S01`.\n2. show-accepts: show alone accepts --render and ignores it, while --strict and other read-only commands still fail.\n3. all-reads-accept: Every read-only command accepts --render and ignores it, while --strict still fails.\nRecommend: 1 - a flag that is silently ignored suggests something was rendered, and the fix stays in the error hint.\nDecision key: cli.read-only-render",
  "decision": "1 (recommended).",
  "rationale": "Routine spec-draft question; delegate took every recommendation under Jon's standing rule.",
  "refs": [
    "S151"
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
