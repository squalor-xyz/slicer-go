package ops

import (
	"time"

	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

// now is the clock history lines are stamped with; tests replace it.
var now = time.Now

// Timestamp is the moment a history line records: UTC to the second, as
// Python's "2026-12-05T01:29:06Z".
func Timestamp() string { return now().UTC().Format("2006-01-02T15:04:05Z") }

// Entry builds one history line stamped with the current time. An empty by
// is left out of the written line, as in Python.
func Entry(item, action, from, to, note, by string) model.LogEntry {
	return model.LogEntry{When: Timestamp(), Item: item, Action: action, From: from, To: to, Note: note, By: by}
}

// Record appends a history line to log.jsonl, or holds it for the staged
// commit of a render-first mutation.
func Record(st *store.State, item, action, from, to, note, by string) error {
	return st.Log(Entry(item, action, from, to, note, by))
}

// Actor returns who a lifecycle action names: owner (a per-call --owner),
// then SLICER_CLAIM_OWNER, then the claim_owner setting, then git user.name,
// then the worktree's or the root's name. A multi-line --owner or
// environment value is code usage.
func Actor(st *store.State, owner string) (string, error) {
	return vcs.Identity(st.Root, st.Config.ClaimOwner, owner)
}
