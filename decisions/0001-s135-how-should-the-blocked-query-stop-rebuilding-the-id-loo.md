---
{
  "id": 1,
  "title": "S135: how should the blocked query stop rebuilding the id lookup?",
  "status": "decided",
  "key": "autopilot.s135-draft",
  "asked_by": "Claude",
  "decided_by": "Jon",
  "recorded_by": "Claude",
  "via": "interactive question, Claude Code session, 2026-12-16",
  "created": "2026-12-16",
  "decided_at": "2026-12-16",
  "context": "S133's profile (2026-12-15) shows graph.lookup rebuilding a map of the whole index on every BlockedBy call, about 51% of CPU. From ork's S135 spec draft.",
  "options": [
    {
      "label": "lookup-value",
      "summary": "A lookup type in graph, built once by each looping caller and passed in",
      "tradeoffs": "Also changes internal/queries, internal/cli/queue.go, internal/tui and possibly queries.Tier"
    },
    {
      "label": "index-cache",
      "summary": "model.Index builds the map lazily and keeps it; every mutation must invalidate it",
      "tradeoffs": "Callers stay as they are, but a missed invalidation returns stale results"
    },
    {
      "label": "no-map",
      "summary": "BlockedBy uses the existing model.Index.Get scan for each dependency",
      "tradeoffs": "Only graph.go and its test change, but each call costs dependencies times items"
    }
  ],
  "recommendation": {
    "label": "lookup-value",
    "reasoning": "It builds the map once, as the slice asks, and has no cache that can go stale"
  },
  "decision": "lookup-value",
  "rationale": "Jon chose \"Pass a lookup value (Recommended)\": built once by each looping caller, nothing can go stale",
  "supersedes": [
    17
  ],
  "refs": [
    "S135"
  ],
  "history": [
    {
      "date": "2026-12-16",
      "event": "ask"
    },
    {
      "date": "2026-12-16",
      "event": "decide"
    },
    {
      "date": "2026-12-20",
      "event": "supersede",
      "note": "supersedes 17"
    }
  ]
}
---
