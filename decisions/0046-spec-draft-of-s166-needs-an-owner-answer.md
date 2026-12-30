---
{
  "id": 46,
  "title": "Spec draft of S166 needs an owner answer",
  "status": "decided",
  "key": "autopilot.s166-draft",
  "asked_by": "ork autopilot",
  "decided_by": "Jon Robbins",
  "recorded_by": "Claude",
  "via": "interactive question, orchestrator session 2026-12-30",
  "created": "2026-12-30",
  "decided_at": "2026-12-30",
  "context": "I could not read adj 1484: the brief reports the check as incomplete, and the slice calls it an ork record. The draft relies only on what the slice text says about it.\n\nQuestion: What does S166 deliver?\nOptions:\n1. Design only: S166 delivers the design document, and the build is filed as new slices after you approve it\n2. Design then build: S166 stops for your approval of the document, then its spec is rewritten and the same slice builds it\nRecommend: 1 - the slice forbids build work before approval, and a size L build is easier to cut once the design is fixed\nDecision key: roles.matrix-deliverable\n\nQuestion: What file format does the new matrix use?\nOptions:\n1. Schema 4 in place: `.slicer/relay-roles.json` moves to version 4, with entries holding ordered lists instead of rows\n2. New file: a new file with its own version 1, and the old file is removed on migration\n3. Keep schema 3: rows stay as stored, gain the new roles and the round condition, and are only shown grouped\nRecommend: 1 - the file already has a version, and older builds refuse a newer one with schema_too_new\nDecision key: roles.matrix-format\n\nQuestion: How are old matrices migrated?\nOptions:\n1. On load: old files are converted when read, and the next write stamps the new version, as schemas 1 and 2 are handled today\n2. Explicit command: a migrate command converts the whole matrix or reports every problem and writes nothing\n3. No conversion: old matrices are refused, and you replace them with a change set or `init`\nRecommend: 2 - turning overlapping rows into lists can be ambiguous, so you should see the result before it is written\nDecision key: roles.matrix-migration\n\nQuestion: How do ork and the relay contract move to the new matrix?\nOptions:\n1. Stable output: `recommend` keeps its current JSON shape and adds the new roles, so ork drops its rule-text search when ready\n2. New contract: `recommend` returns a new shape under a new relay contract version, and slicer and ork switch together\n3. Both shapes: `recommend` serves the old and new shapes for a transition period, then drops the old one\nRecommend: 1 - it keeps the change in ork small and lets the two projects move separately\nDecision key: roles.matrix-rollout\n\nQuestion: What happens to the flat `relay-roles` commands?\nOptions:\n1. Keep names: `add`, `set`, `remove` and `move` stay and act on items in an entry's list\n2. Replace them: new entry and list commands, with the row commands removed\n3. Apply only: the row commands are removed, and all edits go through `apply` change sets\nRecommend: 1 - existing habits and documentation stay mostly valid\nDecision key: roles.matrix-commands\n\nQuestion: Which conditions can the new matrix use?\nOptions:\n1. Used ones: size, round, shape (sliver, split part, whole), effort and well specified; importance and urgency are dropped\n2. Named only: size, round, sliver or whole, and effort; split parts and well specified are dropped\n3. All: every current condition stays, and round is added\nRecommend: 1 - this project's matrix uses split part and well specified, and none of its rows uses importance or urgency\nDecision key: roles.matrix-conditions\n\nQuestion: Does each list item keep the agent as well as vendor, model and effort?\nOptions:\n1. Keep agent: each item holds agent, vendor, model and effort\n2. Drop agent: each item holds vendor, model and effort, and ork chooses the agent\nRecommend: 1 - rows r48 and r49 have the same vendor, model and effort and differ by agent (claude-local, codex-local)\nDecision key: roles.matrix-item-agent",
  "decision": "roles.matrix-deliverable: 1 - design only; the build is filed as new slices after the owner approves the design. roles.matrix-format: 1 - schema 4 in place in .slicer/relay-roles.json, entries hold ordered lists. roles.matrix-migration: 2 - an explicit migrate command converts the whole matrix, or reports every problem and writes nothing. roles.matrix-rollout: 1 - recommend keeps its current JSON shape and adds the new roles. roles.matrix-commands: 1 - add, set, remove and move stay and act on list items. roles.matrix-conditions: 1 - size, round, shape (sliver, split part, whole), effort and well specified; importance and urgency are dropped. roles.matrix-item-agent: 1 - each item holds agent, vendor, model and effort.",
  "rationale": "Jon, 2026-12-30, in an interactive question: chose 'Design only', 'Same file, migrate command', 'Keep output stable' and 'Accept all three' (commands, conditions, agent).",
  "refs": [
    "S166"
  ],
  "history": [
    {
      "date": "2026-12-30",
      "event": "ask"
    },
    {
      "date": "2026-12-30",
      "event": "decide"
    }
  ]
}
---
