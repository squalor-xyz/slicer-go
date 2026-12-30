---
{
  "id": 47,
  "title": "Spec draft of S167 needs an owner answer",
  "status": "decided",
  "key": "autopilot.s167-draft",
  "asked_by": "ork autopilot",
  "decided_by": "ork-autopilot",
  "created": "2026-12-30",
  "decided_at": "2026-12-30",
  "context": "Question: Should a plain bash -c line in Check become a command, or only silence the warning?\nRoutine: yes\nThe draft above covers what both options share: the line no longer draws the warning.\nOption 1 also has checkCommandSpans return these lines, outside Acceptance blocks and as non-span commands, so CommandsNow and the other Check lints judge them. An [AFTER LAND] line stays out of the commands run now. It adds to Implement \"Edited symbols: checkCommandSpans\", a test that CommandsNow returns the line, and a docs sentence saying the line is read as a command.\nA code comment on CheckLineCommands says a relay runs each backticked span and code line. I did not verify whether ork runs a plain line.\nOptions:\n1. command: the line counts for the warning and is also returned by CommandsNow and judged by the other Check lints\n2. silence: the line only stops the warning, and CommandsNow and the other Check lints ignore it\nRecommend: 1 - the title says to recognize the line as a command, and lints should judge what check accepts as one\nDecision key: check.plain-bash-line",
  "decision": "check.plain-bash-line: 1 - command",
  "rationale": "Decided by ork under the owner's standing delegation (project setting auto_answer_routine): Spec draft of S167 needs an owner answer",
  "refs": [
    "S167"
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
