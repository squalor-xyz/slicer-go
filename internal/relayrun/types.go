// Package relayrun is the relay run ledger: an append-only JSONL log of the
// runs a slice-relay orchestrator drives (Python relayrun.py and the ledger
// half of ops.py).
//
// In a git repository the ledger is <git common dir>/slicer/relay-runs.jsonl,
// shared by every worktree and kept when one is removed; outside git, or for a
// project below the worktree root, it is .slicer/relay-runs.jsonl. A role whose
// sandbox cannot write the common directory writes the checkout's own
// .slicer/relay-runs.jsonl instead, and every reader folds the shared ledger
// and those local files into one set of runs. The ledger is untracked and
// disposable: never rendered, never read by check, never roadmap state. A
// run, its steps and their states exist only as the fold of the events; whether
// a run is active, stale or ended is computed at read time from a clock the
// caller passes in.
//
// This package reads, folds, appends, validates and measures. Roadmap
// mutations still go through internal/ops; nothing here touches the index,
// the history log or the render.
package relayrun

import (
	"slices"
	"time"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/roles"
)

// Ledger file names and the wire version.
const (
	LedgerName = "relay-runs.jsonl"
	// CommonDir is the directory of ours under the git common dir, which holds
	// git's own files.
	CommonDir      = "slicer"
	CommonLockName = "relay-runs.lock"
	Version        = 1
)

// StaleAfter is how long a run with no event, and no step waiting on someone
// else, stays active: past it the orchestrator probably died.
const StaleAfter = 30 * time.Minute

// The vocabularies of the ledger.
var (
	// Phases an event carries on the wire, and so the phases every slicer can
	// fold. The fold adds `wait`, recorded as a `start` event with waiting_on.
	Phases = []string{"start", "done", "fail"}
	// StepPhases is what `relay-run step --phase` takes.
	StepPhases = []string{"start", "done", "fail", "wait"}
	// WaitingOn is what a step may wait on.
	WaitingOn = []string{"owner", "approval"}
	// DefaultWaitingOn is the wait a blocker question starts.
	DefaultWaitingOn = "owner"
	Outcomes         = []string{"pass", "fail", "stopped"}
	// Verdicts close a gate round, as the gate's VERDICT: line says it.
	Verdicts = []string{"pass", "fail"}
	// LedgerRoleNames are the roles `relay-run step --role` takes: the roles
	// the relay matrix knows, then the ledger-only ui and spec-check, which
	// have no matrix row.
	LedgerRoleNames = slices.Concat(roles.Names, roles.LedgerOnly)
)

// An owner question has 2 to 4 options, as the run report's `owner needed`
// line does.
const (
	OptionsMin = 2
	OptionsMax = 4
)

// Event is one ledger line: a JSON object whose members keep their order.
type Event = jsonio.Object

// Located is an event with its 1-based line number in the file it came from.
type Located struct {
	Line  int
	Event Event
}

// Source is the events of one ledger file.
type Source struct {
	Path   string
	Events []Located
}

// Question is an owner question asked on a step, and its answer once there is
// one. AskedAt and AnsweredAt are the stamps of the events that wrote them;
// Answered is false and AnsweredAt is "" while the question is open. The
// answer is {option, text, why, by}: Option names one of the options and Text
// is "", or Text is free text and Option is "".
type Question struct {
	ID         string
	Title      string
	Options    []Option
	Recommend  string
	Blocker    bool
	Key        string
	Reasoning  string
	AskedAt    string
	AnsweredAt string
	Answered   bool
	Answer     Response
}

// Option is one answer the owner may pick.
type Option struct{ Label, Summary string }

// Response is the owner's answer to a question.
type Response struct{ Option, Text, Why, By string }

// HistoryEntry is one event the fold put into a step: its stamp, the folded
// phase and what the step waited on.
type HistoryEntry struct {
	At        string
	Phase     string
	WaitingOn string
}

// Step is one agent's turn in a run. Parent names the step that spawned it.
type Step struct {
	ID, Role, Agent, Vendor, Model, Reasoning string
	Phase                                     string
	Task, Parent                              string
	BegunAt, UpdatedAt                        string
	// WaitingOn is what the step waits on while its phase is `wait`, else "".
	WaitingOn string
	// WaitingSince is the stamp of the event that began the current wait, else
	// "". A repeat of the same wait keeps it; a start, done or fail clears it.
	WaitingSince string
	// Questions asked on the step, oldest first.
	Questions []*Question
	// Reason says why the step failed, when its latest event is a fail that
	// gave one.
	Reason string
	// Verdict closes a gate round, when the latest event is a done that gave one.
	Verdict string
	// History is every event the fold put into the step, oldest first. It is
	// not serialised: stats needs the intervals the latest-phase fold drops.
	History []HistoryEntry
}

// Run is the fold of one run's events. State is as of the clock the fold was
// given.
type Run struct {
	ID        string
	Items     []string
	Worktree  string
	BegunAt   string
	UpdatedAt string
	State     string
	Outcome   string
	Steps     []*Step
	// EndedAt is the stamp of the end event, else "". Not serialised.
	EndedAt string
}

// Report says what a relay-run write did beyond the write, for the CLI to tell
// the caller.
type Report struct {
	// FellBackFrom is the shared ledger a write could not use; WroteTo the
	// checkout's own file that took the events instead.
	FellBackFrom string
	WroteTo      string
	// Absorbed counts local events copied into the shared ledger.
	Absorbed int
	// Unreadable lists local ledgers skipped as damaged; Invalid counts local
	// events not copied because they would not fold.
	Unreadable []string
	Invalid    int
	// Orphaned lists (step, parent) pairs copied without a parent that no
	// copied event holds.
	Orphaned [][2]string
}
