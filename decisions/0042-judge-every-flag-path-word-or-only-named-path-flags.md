---
{
  "id": 42,
  "title": "Judge every -flag=PATH word, or only named path flags?",
  "status": "decided",
  "key": "check.flag-path-words",
  "asked_by": "Jon",
  "decided_by": "Jon",
  "created": "2026-12-21",
  "decided_at": "2026-12-21",
  "context": "Question: Judge every -flag=PATH word, or only named path flags?\nOptions:\n1. [keep] Every flag: the value of any -flag=PATH word is judged as a path, as a bare path is (current code)\n2. [change] Named flags: only a fixed list of path-taking flags, for example -coverprofile and -o, is judged\nRecommend: 1 - a missing -flag=PATH file is the same mistake this slice fixes, and a fixed list would need upkeep as tools change.\nDecision key: check.flag-path-words",
  "decision": "1 every flag: judge the value of any -flag=PATH word as a path.",
  "rationale": "Answered in ork on 2026-12-21: Judge every -flag=PATH word, or only named path flags?",
  "refs": [
    "S153"
  ],
  "history": [
    {
      "date": "2026-12-21",
      "event": "ask"
    },
    {
      "date": "2026-12-21",
      "event": "decide"
    }
  ]
}
---
