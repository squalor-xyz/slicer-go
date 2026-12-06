package relayrun

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// The write side of the ledger (Python ops.py, "relay run ledger").
//
// The ledger is an untracked, append-only log, not roadmap state: nothing here
// touches the index, history or render. Each call validates before it appends,
// so a refused call leaves the ledger as it was, and holds the ledger lock
// across the append.
//
// A role whose sandbox may write only inside its slice worktree cannot write the
// common dir. A write the shared ledger or its lock refuses goes to the
// checkout's own .slicer/relay-runs.jsonl under the project lock instead, one
// write at a time; the readers fold both, and End copies a run's local events
// into the shared ledger.

// Test seams: the append of one event line, and the suffix of a new run id.
var (
	appendEvent  = appendLine
	randomSuffix = func() string {
		var b [2]byte
		if _, err := io.ReadFull(rand.Reader, b[:]); err != nil {
			return "0000"
		}
		return hex.EncodeToString(b[:])
	}
)

// denied reports whether a sandbox or a read-only mount said no, as opposed to
// a ledger that is broken.
func denied(err error) bool {
	return errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EPERM) ||
		errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EROFS)
}

// appendLine appends one event line. The caller holds the ledger lock. Without
// path the event goes to the ledger root writes to. A path is a fallback
// target, the checkout's own file: it never touches the ignore rules, because a
// write a sandbox forced must not put a tracked change into the slice's commit.
func appendLine(root string, e Event, path string) error {
	if path == "" {
		if common, ok := CommonLedgerPath(root); ok {
			path = common
		} else {
			if err := store.EnsureGitignore(root, LedgerName); err != nil { // the ledger sits in the checkout
				return err
			}
			path = LegacyLedgerPath(root)
		}
	}
	if err := ensureFinalNewline(path); err != nil {
		return err
	}
	return jsonio.AppendJSONL(path, e)
}

// ensureFinalNewline ends the last line of the file at path when it lacks its
// newline (a hand edit): a complete last event stays its own line. A torn one
// never gets here, because every writer reads the ledger strictly before it
// appends.
func ensureFinalNewline(path string) error {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	var last [1]byte
	_, err = f.ReadAt(last[:], info.Size()-1)
	f.Close()
	if err != nil {
		return err
	}
	if last[0] == '\n' {
		return nil
	}
	w, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	if _, err := w.WriteString("\n"); err != nil {
		w.Close()
		return err
	}
	return w.Close()
}

// ledger is where one call's events go: the shared ledger, or after a refusal
// the checkout's own file.
type ledger struct {
	root        string
	report      *Report
	releases    []func()
	canFallBack bool
	fallback    bool
}

func (l *ledger) close() {
	for i := len(l.releases) - 1; i >= 0; i-- {
		l.releases[i]()
	}
}

// fallBack switches to the checkout's own file, serialised by the project lock.
func (l *ledger) fallBack() error {
	if l.fallback {
		return nil
	}
	release, err := store.ProjectLock(l.root, store.LockTimeout())
	if err != nil {
		return err
	}
	l.releases = append(l.releases, release)
	l.fallback = true
	l.report.FellBackFrom = LedgerPath(l.root)
	l.report.WroteTo = LegacyLedgerPath(l.root)
	return nil
}

// withLedger serialises appenders to the ledger root writes to and runs fn
// with the Ledger that says where an event goes.
//
// The shared ledger is written from every worktree, and worktrees do not share
// .slicer/lock, so it has a lock file beside it (relay-runs.lock, the file the
// Python slicer locks too). A ledger inside the checkout is guarded by the
// project lock as before. When the lock file cannot be opened because the
// sandbox refuses writes there, fn's ledger is already on the checkout's own
// file under the project lock.
func withLedger(root string, report *Report, fn func(*ledger) error) error {
	if report == nil {
		report = &Report{}
	}
	common, shared := CommonLedgerPath(root)
	l := &ledger{root: root, report: report, canFallBack: shared}
	defer l.close()
	if !shared {
		release, err := store.ProjectLock(root, store.LockTimeout())
		if err != nil {
			return err
		}
		l.releases = append(l.releases, release)
	} else {
		release, err := store.FileLock(filepath.Join(filepath.Dir(common), CommonLockName), store.LockTimeout())
		switch {
		case err == nil:
			l.releases = append(l.releases, release)
		case denied(err):
			if err := l.fallBack(); err != nil {
				return err
			}
		default:
			return err
		}
	}
	return fn(l)
}

// appendShared appends to the shared ledger. It reports false once the shared
// ledger is refused and the call is local.
//
// The shared ledger is read strictly, so an event for a run it holds no begin
// of, or a step whose parent it holds no step for, would make it corrupt once
// the file that does is gone. An update of a step held only locally would lose
// its role and agent. The run's local events are copied first in these cases,
// preserving the step's creation.
func (l *ledger) appendShared(e Event, absorbing bool) (bool, error) {
	if l.fallback {
		return false, nil
	}
	if l.canFallBack && !absorbing && kind(e) != "begin" {
		read, err := ReadEvents(LedgerPath(l.root), false)
		if err != nil {
			return false, err
		}
		runID := str(e, "run")
		var held []Event
		for _, x := range read {
			if str(x.Event, "run") == runID {
				held = append(held, x.Event)
			}
		}
		hasStep := func(events []Event, step string) bool {
			return slices.ContainsFunc(events, func(x Event) bool { return kind(x) == "step" && str(x, "step") == step })
		}
		parent := str(e, "parent")
		parentHeld := parent == "" || hasStep(held, parent)
		// An answer for a question only a local file holds would dangle once that file is gone.
		questionHeld := true
		if v, ok := get(e, "answer"); ok {
			if a, isObj := v.(jsonio.Object); isObj {
				want, _ := get(a, "question")
				questionHeld = slices.ContainsFunc(held, func(x Event) bool {
					q, ok := get(x, "question")
					obj, isObj := q.(jsonio.Object)
					if !ok || !isObj {
						return false
					}
					id, _ := get(obj, "id")
					return pyStr(id, true) == pyStr(want, true)
				})
			}
		}
		localStep := false
		if kind(e) == "step" && !hasStep(held, str(e, "step")) {
			local, _, _ := LocalRunEvents(l.root, runID)
			localStep = hasStep(local, str(e, "step"))
		}
		hasBegin := slices.ContainsFunc(held, func(x Event) bool { return kind(x) == "begin" })
		if !hasBegin || !parentHeld || localStep || !questionHeld {
			if err := absorb(l.root, l, runID); err != nil {
				return false, err
			}
			if l.fallback {
				return false, nil
			}
		}
	}
	err := appendEvent(l.root, e, "")
	if err == nil {
		return true, nil
	}
	if !(l.canFallBack && denied(err)) {
		return false, err
	}
	return false, l.fallBack()
}

// append appends an event to whichever ledger this call writes to.
func (l *ledger) append(e Event) error {
	_, err := l.appendPlanned(func(string) (Event, error) { return e, nil })
	return err
}

// appendPlanned appends the event plan builds for whichever ledger this call
// writes to, and returns it.
//
// plan takes the step-id prefix of that ledger ("" for the shared one). It runs
// under the lock of the ledger it is for: the shared lock, or the project lock
// once the write has fallen back. After a refused shared write it runs again,
// so a step is numbered from what the checkout's own file holds when the step
// is written.
func (l *ledger) appendPlanned(plan func(prefix string) (Event, error)) (Event, error) {
	if !l.fallback {
		e, err := plan("")
		if err != nil {
			return nil, err
		}
		ok, err := l.appendShared(e, false)
		if err != nil {
			return nil, err
		}
		if ok {
			return e, nil
		}
	}
	e, err := plan(FallbackStepPrefix(l.root))
	if err != nil {
		return nil, err
	}
	local := LegacyLedgerPath(l.root)
	if _, err := ReadEvents(local, false); err != nil { // a damaged file is refused before anything is added to it
		return nil, err
	}
	return e, appendEvent(l.root, e, local)
}

// openRun is the run, in any ledger root reads, that a step or end may extend.
// With reading the run may have ended and a torn last line is an append in
// progress: what a read that takes no lock needs.
func openRun(root, runID string, now time.Time, reading bool) (*Run, error) {
	runs, err := LoadAll(root, now, true, reading)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(runs, func(r *Run) bool { return r.ID == runID })
	if i < 0 {
		return nil, stateErr("unknown_run",
			"no relay run %s in %s or the checkouts' own %s; `relay-run begin` makes one and `relay-run list` shows them. "+
				"In a git repo every worktree shares that ledger", pytext.Repr(runID), LedgerPath(root), LedgerName)
	}
	run := runs[i]
	if run.State == "ended" && !reading {
		return nil, stateErr("run_ended", "relay run %s ended with outcome %s; begin a new run instead", runID, run.Outcome)
	}
	return run, nil
}

// absorb copies the run's events from the local ledgers into the shared one,
// those not yet there.
//
// A step whose parent no copied event holds is copied without that parent, and
// listed in the report's Orphaned. The shared ledger folds a step only beside
// its parent, so the dangling reference would make the whole ledger corrupt; the
// parent's own record sits in a local file this call could not read, or in none.
func absorb(root string, l *ledger, runID string) error {
	shared, err := ReadEvents(LedgerPath(root), false)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, x := range shared {
		have[eventKey(x.Event)] = true
	}
	events, damaged, invalid := LocalRunEvents(root, runID)
	l.report.Unreadable, l.report.Invalid = damaged, invalid
	steps := map[string]bool{}
	for _, x := range shared {
		if str(x.Event, "run") == runID && kind(x.Event) == "step" {
			steps[str(x.Event, "step")] = true
		}
	}
	for _, e := range events {
		if kind(e) == "step" {
			steps[str(e, "step")] = true
		}
	}
	for _, e := range events {
		lost := ""
		if parent := str(e, "parent"); kind(e) == "step" && parent != "" && !steps[parent] {
			lost = parent
			cp := slices.Clone(e)
			for i := range cp {
				if cp[i].Key == "parent" {
					cp[i].Value = jsonio.String("")
				}
			}
			e = cp
		}
		key := eventKey(e)
		if have[key] {
			continue
		}
		ok, err := l.appendShared(e, true)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		have[key] = true
		l.report.Absorbed++
		if lost != "" {
			l.report.Orphaned = append(l.report.Orphaned, [2]string{str(e, "step"), lost})
		}
	}
	return nil
}

func hasSpace(s string) bool { return strings.IndexFunc(s, pytext.IsSpace) >= 0 }

// Begin starts a run on these items. worktree defaults to the checkout it is
// recorded in.
func Begin(root string, items []string, worktree *string, now time.Time, report *Report) (*Run, error) {
	now = orNow(now)
	clean := make([]string, len(items))
	for i, item := range items {
		var err error
		if clean[i], err = OneLine("item", item, true); err != nil {
			return nil, err
		}
	}
	if len(clean) == 0 {
		return nil, badField("a run needs at least one item")
	}
	if slices.ContainsFunc(clean, hasSpace) {
		return nil, badField("an item id may not contain whitespace")
	}
	from := root
	if worktree != nil {
		if _, err := OneLine("worktree", *worktree, true); err != nil {
			return nil, err
		}
		from = *worktree
	}
	name, err := OneLine("worktree", pathName(resolve(from)), true)
	if err != nil {
		return nil, err
	}
	var out *Run
	err = withLedger(root, report, func(l *ledger) error {
		// A damaged ledger is refused before anything is added to it.
		all, err := LoadAll(root, now, true, false)
		if err != nil {
			return err
		}
		taken := map[string]bool{}
		for _, r := range all {
			taken[r.ID] = true
		}
		var id string
		for {
			id = fmt.Sprintf("run-%s-%s", now.UTC().Format("20060102-150405"), randomSuffix())
			if !taken[id] {
				break
			}
		}
		if err := l.append(BeginEvent(id, now, clean, name)); err != nil {
			return err
		}
		runs, err := LoadAll(root, now, true, false)
		if err != nil {
			return err
		}
		out = findRun(runs, id)
		return nil
	})
	return out, err
}

func findRun(runs []*Run, id string) *Run {
	i := slices.IndexFunc(runs, func(r *Run) bool { return r.ID == id })
	if i < 0 {
		return nil
	}
	return runs[i]
}

// StepArgs are the inputs of RecordStep. Step is nil for a new step; Verdict is
// nil when none was given.
type StepArgs struct {
	Phase                                                                  string
	Step, Verdict                                                          *string
	Role, Agent, Vendor, Model, Reasoning, Task, Parent, WaitingOn, Reason string
}

// RecordStep records an agent's step, or with Step a later phase of one already
// recorded.
//
// A new step needs a role and an agent. Parent nests a subagent under the step
// that spawned it. An update names only what changes; the rest stays as
// recorded. A task that differs from the one the step was recorded with is
// refused, though a step recorded without one may take its first: a new task is
// a new step. A new step's id is a plain number in the shared ledger and
// carries FallbackStepPrefix in the checkout's own file, so the two writers
// never issue the same id.
//
// Phase `wait` says the step waits on the owner (WaitingOn owner, the default,
// or approval), and a run with a waiting step is never stale. It is written as
// a `start` event that carries waiting_on, which an older slicer folds as a
// heartbeat. Any later event of the step, start, done or fail, ends the wait.
// WaitingOn with another phase is usage: it would be dropped, and the caller
// meant a wait.
//
// Reason says why a step failed, such as a classified vendor limit; it goes
// with phase fail and is usage with another. Verdict (pass or fail) closes a
// gate round: it goes with phase done on a gate step and is bad_run_field on
// any other step or phase. The event carries each only when given.
func RecordStep(root, runID string, a StepArgs, now time.Time, report *Report) (*Run, *Step, error) {
	now = orNow(now)
	phase, err := Choice("phase", a.Phase, StepPhases)
	if err != nil {
		return nil, nil, err
	}
	waitingOn := pytext.Strip(a.WaitingOn)
	if phase == "wait" {
		if waitingOn == "" {
			waitingOn = DefaultWaitingOn
		}
		if waitingOn, err = Choice("waiting_on", waitingOn, WaitingOn); err != nil {
			return nil, nil, err
		}
	} else if waitingOn != "" {
		return nil, nil, stateErr("usage", "--waiting-on needs --phase wait")
	}
	reason, err := OneLine("reason", a.Reason, false)
	if err != nil {
		return nil, nil, err
	}
	if reason != "" && phase != "fail" {
		return nil, nil, stateErr("usage", "--reason needs --phase fail")
	}
	verdict := ""
	if a.Verdict != nil {
		if verdict, err = Choice("verdict", pytext.Strip(*a.Verdict), Verdicts); err != nil {
			return nil, nil, err
		}
		if phase != "done" {
			return nil, nil, badField("--verdict needs --phase done, which closes a gate round")
		}
	}
	var fields Fields
	for _, f := range []struct {
		name string
		in   string
		out  *string
	}{
		{"role", a.Role, &fields.Role}, {"agent", a.Agent, &fields.Agent}, {"vendor", a.Vendor, &fields.Vendor},
		{"model", a.Model, &fields.Model}, {"reasoning", a.Reasoning, &fields.Reasoning}, {"task", a.Task, &fields.Task},
	} {
		if *f.out, err = OneLine(f.name, f.in, false); err != nil {
			return nil, nil, err
		}
	}
	parent, err := OneLine("parent", a.Parent, false)
	if err != nil {
		return nil, nil, err
	}
	if fields.Role != "" {
		if _, err := Choice("role", fields.Role, LedgerRoleNames); err != nil {
			return nil, nil, err
		}
	}

	// plan is the event for this call, numbered with prefix and checked against
	// the run as it is.
	plan := func(prefix string) (Event, error) {
		run, err := openRun(root, runID, now, false)
		if err != nil {
			return nil, err
		}
		var stepID, recordedRole string
		if a.Step == nil {
			if fields.Role == "" {
				return nil, badField("a new step needs --role")
			}
			if fields.Agent == "" {
				return nil, badField("a new step needs --agent")
			}
			if parent != "" && run.step(parent) == nil {
				return nil, badField("parent step %s is not in run %s", pytext.Repr(parent), runID)
			}
			stepID = NextStepID(run, prefix)
		} else {
			recorded := run.step(*a.Step)
			if recorded == nil {
				return nil, badField("step %s is not in run %s", pytext.Repr(*a.Step), runID)
			}
			if parent != "" {
				return nil, badField("a step's parent is set when it is created, not on update")
			}
			if fields.Task != "" && recorded.Task != "" && fields.Task != recorded.Task {
				return nil, badField("step %s is recorded with task %s, not %s. Record a new step without --step for another task, "+
					"or leave out --task to keep this one", *a.Step, pytext.Repr(recorded.Task), pytext.Repr(fields.Task))
			}
			stepID, recordedRole = *a.Step, recorded.Role
		}
		if a.Verdict != nil {
			role := fields.Role
			if role == "" {
				role = recordedRole
			}
			if role != "gate" {
				shown := role
				if shown == "" {
					shown = "unknown"
				}
				return nil, badField("--verdict closes a gate round, and this step is role %s", pytext.Repr(shown))
			}
		}
		wire := phase
		if phase == "wait" {
			wire = "start"
		}
		return StepEvent(StepSpec{Run: runID, At: now, Step: stepID, Phase: wire, Parent: parent, WaitingOn: waitingOn,
			Reason: reason, Verdict: verdict, Fields: fields}), nil
	}

	var run *Run
	var step *Step
	err = withLedger(root, report, func(l *ledger) error {
		written, err := l.appendPlanned(plan)
		if err != nil {
			return err
		}
		if run, err = openRun(root, runID, now, false); err != nil {
			return err
		}
		step = run.step(str(written, "step"))
		return nil
	})
	return run, step, err
}

// located is the step and the question with this id, or code unknown_question.
func located(run *Run, id string) (*Step, *Question, error) {
	if s, q := run.FindQuestion(id); q != nil {
		return s, q, nil
	}
	var known []string
	for _, s := range run.Steps {
		for _, q := range s.Questions {
			known = append(known, q.ID)
		}
	}
	tail := "; it has asked none"
	if len(known) > 0 {
		tail = "; its questions are " + strings.Join(known, ", ")
	}
	return nil, nil, stateErr("unknown_question", "relay run %s has no question %s%s. `relay-run ask` asks one and `relay-run list` shows them",
		run.ID, pytext.Repr(id), tail)
}

// openBlockers are the unanswered blocker questions asked on the step, except
// the one named besides.
func openBlockers(s *Step, besides string) []*Question {
	var out []*Question
	for _, q := range s.Questions {
		if q.Blocker && !q.Answered && q.ID != besides {
			out = append(out, q)
		}
	}
	return out
}

// AskArgs are the inputs of Ask.
type AskArgs struct {
	Step, Title               string
	Options                   []string
	Recommend, Key, Reasoning string
	Blocker                   bool
}

// Ask asks the owner a question on a step of the run. A blocker puts the step in
// the owner wait.
//
// The fields are those of the run report's `owner needed` line (QuestionFields
// checks them). The event is a `start` step event with a `question` object, and
// with waiting_on owner for a blocker, so an older slicer folds it as a
// heartbeat. A question that is not a blocker leaves the step running, so the
// orchestrator asks it as it arises and goes on; it keeps a wait the step is
// already in (an approval, or a blocker still open) and never starts one. The
// question's id is `q` and a number, run-wide; a fallback file's carries its
// checkout prefix, as a step id does. A step that is done or failed asks nothing
// (bad_run_field). A blocker asked on a step that waits on an approval is
// bad_run_field, and one asked on a step that waits on an unanswered blocker is
// question_open: answer the first.
func Ask(root, runID string, a AskArgs, now time.Time, report *Report) (*Run, *Step, *Question, error) {
	now = orNow(now)
	title, parsed, recommend, key, reasoning, err := QuestionFields(a.Title, a.Options, a.Recommend, a.Key, a.Reasoning)
	if err != nil {
		return nil, nil, nil, err
	}
	stepID, err := OneLine("step", a.Step, true)
	if err != nil {
		return nil, nil, nil, err
	}
	plan := func(prefix string) (Event, error) {
		run, err := openRun(root, runID, now, false)
		if err != nil {
			return nil, err
		}
		recorded := run.step(stepID)
		if recorded == nil {
			return nil, badField("step %s is not in run %s", pytext.Repr(stepID), runID)
		}
		if recorded.Phase != "start" && recorded.Phase != "wait" {
			return nil, badField("step %s is %s; a question needs a step in progress", stepID, recorded.Phase)
		}
		payload := QuestionPayload(NextQuestionID(run, prefix), title, parsed, recommend, a.Blocker, key, reasoning)
		if !a.Blocker {
			// A heartbeat that keeps whatever wait the step is in and starts none.
			keep := ""
			if recorded.Waiting() {
				keep = recorded.WaitingOn
			}
			return StepEvent(StepSpec{Run: runID, At: now, Step: stepID, Phase: "start", WaitingOn: keep, Question: payload}), nil
		}
		if recorded.Waiting() && recorded.WaitingOn != DefaultWaitingOn {
			return nil, badField("step %s waits on %s, which a question would replace; end that wait with `relay-run step --phase start` first",
				stepID, recorded.WaitingOn)
		}
		if held := openBlockers(recorded, ""); recorded.Waiting() && len(held) > 0 {
			return nil, stateErr("question_open", "step %s already waits on the owner and its question %s is not answered; "+
				"`relay-run answer` answers it, or `relay-run step --phase start` ends the wait", stepID, held[0].ID)
		}
		return StepEvent(StepSpec{Run: runID, At: now, Step: stepID, Phase: "start", WaitingOn: DefaultWaitingOn, Question: payload}), nil
	}
	var run *Run
	var step *Step
	var question *Question
	err = withLedger(root, report, func(l *ledger) error {
		written, err := l.appendPlanned(plan)
		if err != nil {
			return err
		}
		if run, err = openRun(root, runID, now, false); err != nil {
			return err
		}
		q, _ := get(written, "question")
		id := str(q.(jsonio.Object), "id")
		step, question, err = located(run, id)
		return err
	})
	return run, step, question, err
}

// Answer records the owner's answer to a question: one of its options (option),
// or free text (text). Exactly one of them (usage otherwise). why and by are
// optional notes. The first answer stands: a question already answered is
// question_answered, an id the run never asked is unknown_question, and an ended
// run is run_ended. The event is a step event without waiting_on, so it ends the
// owner wait on the step, and the run's 30 minutes count from it again (an
// orchestrator that is never resumed shows as stale, not as waiting forever). A
// step that waits on something else, an approval, keeps that wait, and so does
// one that still has another blocker unanswered. An answer to a question that is
// not a blocker leaves the step's phase and wait alone, and a step that is done
// or failed keeps its phase.
func Answer(root, runID, questionID string, option, text *string, why, by string, now time.Time, report *Report) (*Run, *Step, *Question, error) {
	now = orNow(now)
	if (option == nil) == (text == nil) {
		return nil, nil, nil, stateErr("usage", "an answer takes --option LABEL or --text TEXT, not both and not neither")
	}
	freeText := ""
	if text != nil {
		freeText = pytext.Strip(*text)
		if freeText == "" {
			return nil, nil, nil, badField("--text may not be blank")
		}
	}
	why = pytext.Strip(why)
	by, err := OneLine("by", by, false)
	if err != nil {
		return nil, nil, nil, err
	}
	plan := func(prefix string) (Event, error) {
		run, err := openRun(root, runID, now, false)
		if err != nil {
			return nil, err
		}
		asked, question, err := located(run, questionID)
		if err != nil {
			return nil, err
		}
		if question.Answered {
			return nil, stateErr("question_answered", "question %s was answered at %s; the first answer stands", questionID, question.AnsweredAt)
		}
		if option != nil && !slices.ContainsFunc(question.Options, func(o Option) bool { return o.Label == *option }) {
			labels := make([]string, len(question.Options))
			for i, o := range question.Options {
				labels[i] = o.Label
			}
			return nil, badField("--option %s is not an option of question %s: %s", pytext.Repr(*option), questionID, strings.Join(labels, ", "))
		}
		// Another wait stays: an approval, or the owner wait of another blocker
		// still open. A question that is not a blocker never ended a wait, so its
		// answer leaves the step as it is.
		keep := ""
		if asked.Waiting() && (!question.Blocker || asked.WaitingOn != DefaultWaitingOn || len(openBlockers(asked, question.ID)) > 0) {
			keep = asked.WaitingOn
		}
		wire := asked.Phase
		if wire == "start" || wire == "wait" {
			wire = "start"
		}
		chosen := ""
		if option != nil {
			chosen = *option
		}
		verdict := ""
		if wire == "done" { // an answer that lands after a gate round was closed must not erase its verdict
			verdict = asked.Verdict
		}
		return StepEvent(StepSpec{Run: runID, At: now, Step: asked.ID, Phase: wire, WaitingOn: keep,
			Answer: AnswerPayload(questionID, chosen, freeText, why, by), Verdict: verdict}), nil
	}
	var run *Run
	var step *Step
	var question *Question
	err = withLedger(root, report, func(l *ledger) error {
		if _, err := l.appendPlanned(plan); err != nil {
			return err
		}
		if run, err = openRun(root, runID, now, false); err != nil {
			return err
		}
		step, question, err = located(run, questionID)
		return err
	})
	return run, step, question, err
}

// ReadQuestion reads a question and its answer, if any. No lock and no write;
// the run may have ended.
func ReadQuestion(root, runID, questionID string, now time.Time) (*Run, *Step, *Question, error) {
	run, err := openRun(root, runID, orNow(now), true)
	if err != nil {
		return nil, nil, nil, err
	}
	step, question, err := located(run, questionID)
	if err != nil {
		return nil, nil, nil, err
	}
	return run, step, question, nil
}

// End closes the run, and returns it with the ids of the steps this call
// closed.
//
// When the shared ledger can be written, the run's events from the local ledgers
// are copied into it first, so removing a worktree afterwards loses none of
// them. With closeSteps (done or fail), each step still running or waiting then
// gets one step event with that phase (and reason, when given) and no other
// field, before the end event. They are all written under the one ledger lock; a
// refused write stops the call before the end event, so the run is not ended.
// reason says why the closed steps failed, so it goes with closeSteps fail only;
// it is checked before the lock, so a refusal writes nothing.
func End(root, runID, outcome string, closeSteps *string, reason string, now time.Time, report *Report) (*Run, []string, error) {
	now = orNow(now)
	if _, err := Choice("outcome", outcome, Outcomes); err != nil {
		return nil, nil, err
	}
	closing := ""
	if closeSteps != nil {
		var err error
		if closing, err = Choice("close_steps", *closeSteps, []string{"done", "fail"}); err != nil {
			return nil, nil, err
		}
	}
	reason, err := OneLine("reason", reason, false)
	if err != nil {
		return nil, nil, err
	}
	if reason != "" && closing != "fail" {
		return nil, nil, badField("--reason needs --close-steps fail; for one step, use relay-run step --phase fail --reason")
	}
	var out *Run
	closed := []string{}
	err = withLedger(root, report, func(l *ledger) error {
		if _, err := openRun(root, runID, now, false); err != nil {
			return err
		}
		if l.canFallBack && !l.fallback {
			if err := absorb(root, l, runID); err != nil {
				return err
			}
		}
		if closeSteps != nil {
			// The fold reads the local files too, and appendShared copies a
			// local-only step before it updates it, so a step recorded in a
			// sandbox's file is closed in the shared ledger.
			run, err := openRun(root, runID, now, false)
			if err != nil {
				return err
			}
			for _, s := range run.UnfinishedSteps() {
				if err := l.append(StepEvent(StepSpec{Run: runID, At: now, Step: s.ID, Phase: closing, Reason: reason})); err != nil {
					return err
				}
				closed = append(closed, s.ID)
			}
		}
		if err := l.append(EndEvent(runID, now, outcome)); err != nil {
			return err
		}
		runs, err := LoadAll(root, now, true, false)
		if err != nil {
			return err
		}
		out = findRun(runs, runID)
		return nil
	})
	return out, closed, err
}
