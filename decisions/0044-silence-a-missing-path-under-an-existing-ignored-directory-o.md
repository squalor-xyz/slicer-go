---
{
  "id": 44,
  "title": "Silence a missing path under an existing ignored directory, or only under a directory pattern?",
  "status": "decided",
  "key": "check.ignored-dir-silence",
  "asked_by": "Jon",
  "decided_by": "Jon",
  "created": "2026-12-21",
  "decided_at": "2026-12-21",
  "context": "Question: Silence a missing path under an existing ignored directory, or only under a directory pattern?\nOptions:\n1. [keep] Any ignored directory: a missing path under an existing directory the root .gitignore ignores gets no line, even when only a /* style pattern matches it (current code)\n2. [change] Directory patterns only: silence only when the directory is matched by a trailing-slash pattern such as .cache/; a /* style match gives the setup-gap line\nRecommend: 2 - with negations unread, a /* match hides wrong paths under directories that a !/dir line would un-ignore, and the trailing-slash directory is the setup gap this slice names.\nDecision key: check.ignored-dir-silence",
  "decision": "2 - Directory patterns only; a /* style match gives the setup-gap line.",
  "rationale": "Answered in ork on 2026-12-21: Silence a missing path under an existing ignored directory, or only under a directory pattern?",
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
