---
{
  "id": 17,
  "title": "Spec draft of S147 needs an owner answer",
  "status": "superseded",
  "key": "autopilot.s147-draft",
  "asked_by": "ork autopilot",
  "decided_by": "Jon",
  "via": "standing delegation, ork session 2026-12-20",
  "created": "2026-12-20",
  "decided_at": "2026-12-20",
  "context": "Today any backticked identifier earlier on the line anchors the next reference, however far away it is (`internal/refs/refs.go:380-392`). The ported reports come from other projects, and I did not read their slice text. So I can't confirm how far apart the name and reference were in each one.\n\nQuestion: Which backticked names may make refs report a reference as moved or gone?\nOptions:\n1. Joined: a name anchors only when nothing but spaces, parentheses, commas, colons or one \"at\" or \"in\" lies between it and the reference.\n2. Explicit: a name anchors only as name (reference), name at reference or name in reference; a bare space no longer binds.\n3. Confirm only: any earlier name still anchors and can report ok, but only a joined name (as in 1) can report drift.\nRecommend: 1 - one binding rule, and the reported anchor is always the name that was checked.\nDecision key: refs.anchor-binding\n\nQuestion: Should a name written right beside its reference still report drift when it is a plain word or a not-yet-written symbol?\nOptions:\n1. Keep: joined names are always checked; the author drops the backticks or marks the line as an example.\n2. Skip plain words: an all-lowercase single word such as go or main can confirm a reference but never reports moved or gone.\n3. Advisory gone: symbol_gone is still listed but no longer counts as needing attention, which covers symbols a slice will create.\nRecommend: 1 - options 2 and 3 also hide real drift; the cost is that the adjacent-name cases in s707 and s708 may still be reported.\nDecision key: refs.joined-name-drift",
  "decision": "1 Joined (recommended).",
  "rationale": "Routine spec-draft question; delegate took the recommendation under Jon's standing rule.",
  "superseded_by": 22,
  "refs": [
    "S147"
  ],
  "history": [
    {
      "date": "2026-12-20",
      "event": "ask"
    },
    {
      "date": "2026-12-20",
      "event": "decide"
    },
    {
      "date": "2026-12-20",
      "event": "supersede",
      "note": "by 22"
    }
  ]
}
---
