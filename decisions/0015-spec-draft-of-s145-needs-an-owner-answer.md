---
{
  "id": 15,
  "title": "Spec draft of S145 needs an owner answer",
  "status": "open",
  "key": "autopilot.s145-draft",
  "asked_by": "ork autopilot",
  "created": "2026-12-20",
  "context": "Question: How should check treat a subcommand that the slice itself adds?\nA slice that adds a command may list it in its own Check section before the running binary has it.\nOptions:\n1. after-land: skip Check lines marked [AFTER LAND], as the Check-line path and test-name warnings do\n2. spec-named: skip after-land lines, and also any command that the slice's Failing tests or Implement section names\n3. none: warn on every unknown subcommand, after-land lines included\nRecommend: 1 - it reuses an existing marker and does not let a spec that repeats a wrong command silence its own warning\nDecision key: check.new-subcommand-exempt",
  "refs": [
    "S145"
  ],
  "history": [
    {
      "date": "2026-12-20",
      "event": "ask"
    }
  ]
}
---
