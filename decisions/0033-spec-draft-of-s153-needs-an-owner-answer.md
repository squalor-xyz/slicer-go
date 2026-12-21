---
{
  "id": 33,
  "title": "Spec draft of S153 needs an owner answer",
  "status": "open",
  "key": "autopilot.s153-draft",
  "asked_by": "ork autopilot",
  "created": "2026-12-21",
  "context": "Question: How does check decide that a missing Check path is gitignored?\nOptions:\n1. Parse .gitignore: read the root `.gitignore` in pure stdlib code and match the path against its simple rules (plain names, directory suffix `/`, leading `/`, `*`). Nested files, negations and `.git/info/exclude` are not read.\n2. git check-ignore: run `git check-ignore` on the path. It is exact, but it needs a new entry in the closed VCS command allowlist.\n3. Configured list: a config key lists the ignored directories (such as `.cache/`), so check hardcodes no path.\nRecommend: 1 - it keeps the core stdlib-only and needs no allowlist change, and it covers the `.cache/` case in the feedback.\nDecision key: check.ignored-path-detection",
  "refs": [
    "S153"
  ],
  "history": [
    {
      "date": "2026-12-21",
      "event": "ask"
    }
  ]
}
---
