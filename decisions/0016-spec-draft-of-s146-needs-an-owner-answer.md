---
{
  "id": 16,
  "title": "Spec draft of S146 needs an owner answer",
  "status": "decided",
  "key": "autopilot.s146-draft",
  "asked_by": "ork autopilot",
  "decided_by": "Jon",
  "via": "standing delegation, ork session 2026-12-20",
  "created": "2026-12-20",
  "decided_at": "2026-12-20",
  "context": "The slice title settles that these spans are not judged. The questions below set how far that goes.\n\nQuestion: How much of a HUMAN CHECK line should go unjudged?\ns641 asked for the whole line to be skipped, while the title names only the tags. s641 also reported a warning for profile.py, which skipping the tag alone would keep if that span sat on a HUMAN CHECK line.\nOptions:\n1. tag-only: skip just the tag span; other backticked spans on the line are still judged\n2. whole-line-commands: skip every span on a HUMAN CHECK line in the \"is not a command\" warning only\n3. whole-line-all: skip those lines in the command, missing-path and test-name warnings\nRecommend: 1 - it matches the title, and a runner may still run other spans on that line\nDecision key: check.human-check-lines\n\nQuestion: Which spans count as an env var name?\nExisting tests warn on RELEASE_KEY, on SOME_KEY with an argument, and on TARGET_X after &&. Both options need an all-caps name containing an underscore.\nOptions:\n1. lone-span: only a span that is the name and nothing else\n2. any-command-word: the name is also unjudged as the first word of a longer or chained command\nRecommend: 1 - a quoted name stops warning, while a mistyped command with arguments is still caught\nDecision key: check.env-var-spans\n\nQuestion: Which flag spans should go unjudged?\nA lone flag such as --oops is warned about today, and two tests expect that kind of warning.\nOptions:\n1. all-flag-spans: any span whose first word starts with a dash, lone flags included\n2. multi-word-only: only spans of two or more words that start with a dash, such as -I -B\nRecommend: 1 - a span that starts with a dash is quoted text, not a command someone meant to run\nDecision key: check.flag-spans\n\nQuestion: Should unjudged spans also be left out of the count of backticked commands on one line?\nA line with one command and one quoted tag, env var name or flag is currently reported as holding 2 commands.\nOptions:\n1. leave-out: the count ignores tags, env var names and flag spans\n2. keep: the count stays as it is, since a runner such as ork runs only the first span of a line\nRecommend: 2 - if the quoted text comes first on the line, the runner would run it instead of the command\nDecision key: check.multi-command-count",
  "decision": "Q1: 1 tag-only. Q2: 1 lone-span. Q3: 1 (recommended). Q4: 2 (recommended).",
  "rationale": "Routine spec-draft question; delegate took the recommendation under Jon's standing delegation (answer myself unless low confidence), 2026-12-20.",
  "refs": [
    "S146"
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
