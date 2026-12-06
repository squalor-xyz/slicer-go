package relayrun

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// plainRoot is a directory outside any git repository, so the ledger is
// .slicer/relay-runs.jsonl.
func plainRoot(t *testing.T) string {
	t.Helper()
	return tempDir(t)
}

func implementer(task string) StepArgs {
	return StepArgs{Phase: "start", Role: "implementer", Agent: "Claude Code", Vendor: "Anthropic", Model: "sonnet", Reasoning: "high", Task: task}
}

func TestRun_BeginStepEnd_FoldsIntoOneRun(t *testing.T) {
	root := plainRoot(t)
	wt := filepath.Join(root, "somewhere", "wt-one")
	run, err := Begin(root, []string{"s1", "s2"}, &wt, minutes(0), nil)
	if err != nil {
		t.Fatal(err)
	}
	first := mustStep(t, root, run.ID, implementer("write the tests"), minutes(1))
	if first.ID != "1" {
		t.Errorf("first step id = %q, want 1", first.ID)
	}
	mustStep(t, root, run.ID, StepArgs{Phase: "done", Step: ptr(first.ID)}, minutes(2))
	mustStep(t, root, run.ID, StepArgs{Phase: "start", Role: "reviewer", Agent: "Codex CLI"}, minutes(3))
	got, closed, err := End(root, run.ID, "pass", nil, "", minutes(4), nil)
	if err != nil || len(closed) != 0 {
		t.Fatalf("End = %v, %v", closed, err)
	}
	if got.Worktree != "wt-one" || got.State != "ended" || got.Outcome != "pass" || strings.Join(got.Items, ",") != "s1,s2" {
		t.Errorf("run = %+v", got)
	}
	if len(got.Steps) != 2 || got.Steps[0].Phase != "done" || got.Steps[0].Task != "write the tests" || got.Steps[0].Vendor != "Anthropic" ||
		got.Steps[1].Role != "reviewer" || got.Steps[1].Phase != "start" {
		t.Errorf("steps = %+v", got.Steps)
	}
	if c := got.Counts(); c.Steps != 2 || c.Running != 0 || c.Waiting != 0 || c.Subagents != 0 || len(c.Roles) != 2 {
		t.Errorf("an ended run runs nothing: %+v", c)
	}
	// The ledger is the one a Python slicer reads: one line per event.
	if events := eventsOf(t, LegacyLedgerPath(root)); len(events) != 5 {
		t.Errorf("%d events in the ledger, want begin, 3 steps and end", len(events))
	}
}

func TestRun_Begin_NoWorktree_NamesTheCheckout(t *testing.T) {
	root := plainRoot(t)
	run := mustBegin(t, root, minutes(0), "s1")
	if run.Worktree != filepath.Base(root) {
		t.Errorf("worktree = %q, want %q", run.Worktree, filepath.Base(root))
	}
}

func TestRun_Begin_Refusals(t *testing.T) {
	root := plainRoot(t)
	blank := "  "
	for name, tc := range map[string]struct {
		items    []string
		worktree *string
	}{
		"no items": {items: nil}, "blank item": {items: []string{" "}},
		"item with whitespace": {items: []string{"s 1"}}, "empty worktree": {items: []string{"s1"}, worktree: &blank},
		// Python's \s also matches the separators U+001C to U+001F.
		"item with a file separator": {items: []string{"s\x1c1"}},
	} {
		if _, err := Begin(root, tc.items, tc.worktree, minutes(0), nil); code(err) != "bad_run_field" {
			t.Errorf("%s: err = %v, want bad_run_field", name, err)
		}
	}
	if _, err := os.Stat(LegacyLedgerPath(root)); err == nil {
		t.Error("a refused begin wrote the ledger")
	}
}

func TestRun_Begin_IdCollision_DrawsAnotherId(t *testing.T) {
	root := plainRoot(t)
	suffixes := []string{"aaaa", "aaaa", "bbbb"}
	old := randomSuffix
	randomSuffix = func() string { s := suffixes[0]; suffixes = suffixes[1:]; return s }
	t.Cleanup(func() { randomSuffix = old })
	a, b := mustBegin(t, root, minutes(0), "s1"), mustBegin(t, root, minutes(0), "s1")
	if a.ID != "run-20261014-120000-aaaa" || b.ID != "run-20261014-120000-bbbb" {
		t.Errorf("ids = %s, %s", a.ID, b.ID)
	}
}

func TestRun_Step_Refusals(t *testing.T) {
	root := plainRoot(t)
	run := mustBegin(t, root, minutes(0), "s1")
	parent := mustStep(t, root, run.ID, implementer("t"), minutes(1))
	for name, tc := range map[string]struct {
		args StepArgs
		want string
	}{
		"bad phase":                  {StepArgs{Phase: "pause", Role: "gate", Agent: "A"}, "bad_run_field"},
		"unknown role":               {StepArgs{Phase: "start", Role: "wizard", Agent: "A"}, "bad_run_field"},
		"new step without agent":     {StepArgs{Phase: "start", Role: "gate"}, "bad_run_field"},
		"new step without role":      {StepArgs{Phase: "start", Agent: "A"}, "bad_run_field"},
		"task with newline":          {StepArgs{Phase: "start", Role: "gate", Agent: "A", Task: "a\nb"}, "bad_run_field"},
		"parent not in run":          {StepArgs{Phase: "start", Role: "gate", Agent: "A", Parent: "9"}, "bad_run_field"},
		"unknown step":               {StepArgs{Phase: "done", Step: ptr("9")}, "bad_run_field"},
		"update with parent":         {StepArgs{Phase: "done", Step: ptr(parent.ID), Parent: "1"}, "bad_run_field"},
		"update with a new task":     {StepArgs{Phase: "start", Step: ptr(parent.ID), Task: "other"}, "bad_run_field"},
		"waiting-on without wait":    {StepArgs{Phase: "start", Step: ptr(parent.ID), WaitingOn: "owner"}, "usage"},
		"wait on nobody":             {StepArgs{Phase: "wait", Step: ptr(parent.ID), WaitingOn: "nobody"}, "bad_run_field"},
		"reason without fail":        {StepArgs{Phase: "done", Step: ptr(parent.ID), Reason: "x"}, "usage"},
		"verdict without done":       {StepArgs{Phase: "start", Step: ptr(parent.ID), Verdict: ptr("pass")}, "bad_run_field"},
		"verdict on a non-gate":      {StepArgs{Phase: "done", Step: ptr(parent.ID), Verdict: ptr("pass")}, "bad_run_field"},
		"verdict that is no verdict": {StepArgs{Phase: "done", Step: ptr(parent.ID), Verdict: ptr("maybe")}, "bad_run_field"},
	} {
		before := fileBytes(t, LegacyLedgerPath(root))
		if _, _, err := RecordStep(root, run.ID, tc.args, minutes(2), nil); code(err) != tc.want {
			t.Errorf("%s: err = %v, want %s", name, err, tc.want)
		}
		if after := fileBytes(t, LegacyLedgerPath(root)); string(after) != string(before) {
			t.Errorf("%s: a refused step changed the ledger", name)
		}
	}
	if _, _, err := RecordStep(root, "run-nope", implementer("t"), minutes(2), nil); code(err) != "unknown_run" {
		t.Errorf("unknown run: err = %v", err)
	}
	// The same task again is a heartbeat, not a new task; an update names only what changes.
	if _, _, err := RecordStep(root, run.ID, StepArgs{Phase: "start", Step: ptr(parent.ID), Task: "t"}, minutes(3), nil); err != nil {
		t.Errorf("same task: %v", err)
	}
	got, _, err := RecordStep(root, run.ID, StepArgs{Phase: "done", Step: ptr(parent.ID)}, minutes(4), nil)
	if err != nil || got.Steps[0].Task != "t" || got.Steps[0].Model != "sonnet" {
		t.Errorf("update changed more than it named: %+v, %v", got, err)
	}
	if _, _, err := End(root, run.ID, "pass", nil, "", minutes(5), nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := RecordStep(root, run.ID, StepArgs{Phase: "done", Step: ptr(parent.ID)}, minutes(6), nil); code(err) != "run_ended" {
		t.Errorf("step after end: err = %v, want run_ended", err)
	}
	if _, _, err := End(root, run.ID, "banana", nil, "", minutes(6), nil); code(err) != "bad_run_field" {
		t.Errorf("bad outcome: err = %v", err)
	}
}

func TestRun_Step_Subagents_CountUnderTheirParent(t *testing.T) {
	root := plainRoot(t)
	run := mustBegin(t, root, minutes(0), "s1")
	orch := mustStep(t, root, run.ID, StepArgs{Phase: "start", Role: "orchestrator", Agent: "A"}, minutes(1))
	lead := mustStep(t, root, run.ID, StepArgs{Phase: "start", Role: "implementer", Agent: "A", Parent: orch.ID}, minutes(1))
	mustStep(t, root, run.ID, StepArgs{Phase: "start", Role: "reviewer", Agent: "A", Parent: lead.ID}, minutes(1))
	got, err := ListRuns(root, minutes(2), true, false)
	if err != nil {
		t.Fatal(err)
	}
	c := got[0].Counts()
	if c.Steps != 3 || c.Subagents != 2 || len(c.Roles) != 2 || c.Roles[0] != (RoleCount{"orchestrator", 1}) || c.Roles[1] != (RoleCount{"implementer", 1}) {
		t.Errorf("counts = %+v: a step spawned by the orchestrator is a lane step, one spawned by another role is not", c)
	}
}

func TestRun_State_ActiveStaleEndedAndWaiting(t *testing.T) {
	root := plainRoot(t)
	quiet := mustBegin(t, root, minutes(0), "s1")
	waiting := mustBegin(t, root, minutes(0), "s2")
	step := mustStep(t, root, waiting.ID, StepArgs{Phase: "start", Role: "orchestrator", Agent: "A"}, minutes(0))
	mustStep(t, root, waiting.ID, StepArgs{Phase: "wait", Step: ptr(step.ID)}, minutes(1))
	for _, tc := range []struct {
		at          int
		quiet, wait string
	}{{30, "active", "active"}, {31, "stale", "active"}, {600, "stale", "active"}} {
		runs, err := ListRuns(root, minutes(tc.at), true, false)
		if err != nil {
			t.Fatal(err)
		}
		states := map[string]string{}
		for _, r := range runs {
			states[r.ID] = r.State
		}
		if states[quiet.ID] != tc.quiet || states[waiting.ID] != tc.wait {
			t.Errorf("at +%dm: %v, want quiet %s and waiting %s", tc.at, states, tc.quiet, tc.wait)
		}
	}
	// A wait ends with any later event of the step, and the 30 minutes count from it.
	mustStep(t, root, waiting.ID, StepArgs{Phase: "start", Step: ptr(step.ID)}, minutes(100))
	runs, _ := ListRuns(root, minutes(131), true, true)
	if len(runs) != 0 {
		t.Errorf("--active kept %d runs at +131m, want none: both are stale", len(runs))
	}
	runs, _ = ListRuns(root, minutes(110), true, true)
	if len(runs) != 1 || runs[0].ID != waiting.ID {
		t.Errorf("--active at +110m = %+v, want the run that had an event 10 minutes ago", runs)
	}
}

func TestRun_Ask_Answer_BlockerWaitsUntilAnswered(t *testing.T) {
	root := plainRoot(t)
	run := mustBegin(t, root, minutes(0), "s1")
	step := mustStep(t, root, run.ID, implementer("t"), minutes(1))
	ask := AskArgs{Step: step.ID, Title: "Which?", Options: []string{"a:first", "b:second"}, Recommend: "a", Key: "area.topic", Blocker: true}
	_, s, q, err := Ask(root, run.ID, ask, minutes(2), nil)
	if err != nil {
		t.Fatal(err)
	}
	if q.ID != "q1" || !q.Blocker || s.Phase != "wait" || s.WaitingOn != "owner" || s.WaitingSince != Stamp(minutes(2)) {
		t.Errorf("ask = %+v on %+v", q, s)
	}
	if r2, _ := ListRuns(root, minutes(500), true, false); r2[0].State != "active" {
		t.Error("a run waiting on the owner is not stale")
	}
	if _, _, _, err := Ask(root, run.ID, ask, minutes(3), nil); code(err) != "question_open" {
		t.Errorf("a second blocker on a waiting step: err = %v, want question_open", err)
	}
	if _, _, _, err := Answer(root, run.ID, "q1", ptr("c"), nil, "", "", minutes(4), nil); code(err) != "bad_run_field" {
		t.Errorf("answer with an option that is not one: err = %v", err)
	}
	if _, _, _, err := Answer(root, run.ID, "q1", nil, nil, "", "", minutes(4), nil); code(err) != "usage" {
		t.Errorf("answer with neither: err = %v", err)
	}
	if _, _, _, err := Answer(root, run.ID, "q1", ptr("a"), ptr("x"), "", "", minutes(4), nil); code(err) != "usage" {
		t.Errorf("answer with both: err = %v", err)
	}
	if _, _, _, err := Answer(root, run.ID, "q9", ptr("a"), nil, "", "", minutes(4), nil); code(err) != "unknown_question" {
		t.Errorf("unknown question: err = %v", err)
	}
	_, s, q, err = Answer(root, run.ID, "q1", ptr("a"), nil, "cheapest", "ann", minutes(5), nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.Phase != "start" || s.Waiting() || !q.Answered || q.Answer != (Response{Option: "a", Why: "cheapest", By: "ann"}) || q.AnsweredAt != Stamp(minutes(5)) {
		t.Errorf("answer = %+v on %+v", q, s)
	}
	if _, _, _, err := Answer(root, run.ID, "q1", ptr("b"), nil, "", "", minutes(6), nil); code(err) != "question_answered" {
		t.Errorf("a second answer: err = %v, want question_answered; the first answer stands", err)
	}
	if got, _ := ListRuns(root, minutes(36), true, false); got[0].State != "stale" {
		t.Error("the answer ended the wait, so the 30 minutes count from it")
	}
}

func TestRun_Ask_NotBlocker_KeepsRunningAndLeavesWaitsAlone(t *testing.T) {
	root := plainRoot(t)
	run := mustBegin(t, root, minutes(0), "s1")
	step := mustStep(t, root, run.ID, implementer("t"), minutes(1))
	_, s, q, err := Ask(root, run.ID, AskArgs{Step: step.ID, Title: "FYI?", Options: []string{"a:x", "b:y"}}, minutes(2), nil)
	if err != nil || s.Phase != "start" || q.Blocker {
		t.Fatalf("non-blocker ask: %+v %+v %v", s, q, err)
	}
	mustStep(t, root, run.ID, StepArgs{Phase: "wait", Step: ptr(step.ID), WaitingOn: "approval"}, minutes(3))
	_, s, _, err = Ask(root, run.ID, AskArgs{Step: step.ID, Title: "More?", Options: []string{"a:x", "b:y"}}, minutes(4), nil)
	if err != nil || s.WaitingOn != "approval" || s.WaitingSince != Stamp(minutes(3)) {
		t.Errorf("a question that is not a blocker keeps the wait the step is in: %+v, %v", s, err)
	}
	if _, _, _, err := Ask(root, run.ID, AskArgs{Step: step.ID, Title: "Block?", Options: []string{"a:x", "b:y"}, Blocker: true}, minutes(5), nil); code(err) != "bad_run_field" {
		t.Errorf("a blocker on an approval wait: err = %v, want bad_run_field", err)
	}
	_, s, _, err = Answer(root, run.ID, "q1", nil, ptr("go on"), "", "", minutes(6), nil)
	if err != nil || s.WaitingOn != "approval" {
		t.Errorf("answering a question that is not a blocker leaves the wait alone: %+v, %v", s, err)
	}
	mustStep(t, root, run.ID, StepArgs{Phase: "done", Step: ptr(step.ID)}, minutes(7))
	if _, _, _, err := Ask(root, run.ID, AskArgs{Step: step.ID, Title: "Late?", Options: []string{"a:x", "b:y"}}, minutes(8), nil); code(err) != "bad_run_field" {
		t.Errorf("a question on a finished step: err = %v", err)
	}
}

func TestRun_QuestionFields_Refusals(t *testing.T) {
	for name, tc := range map[string]struct {
		title     string
		options   []string
		recommend string
		key       string
	}{
		"one option":           {"T", []string{"a:x"}, "", ""},
		"five options":         {"T", []string{"a:1", "b:2", "c:3", "d:4", "e:5"}, "", ""},
		"option without colon": {"T", []string{"a:x", "b"}, "", ""},
		"same label twice":     {"T", []string{"a:x", "a:y"}, "", ""},
		"pipe in a summary":    {"T", []string{"a:x|y", "b:z"}, "", ""},
		"semicolon in label":   {"T", []string{"a;b:x", "c:z"}, "", ""},
		"blank title":          {" ", []string{"a:x", "b:z"}, "", ""},
		"recommend not label":  {"T", []string{"a:x", "b:z"}, "c", ""},
		"key with a space":     {"T", []string{"a:x", "b:z"}, "", "a b"},
		"key with a separator": {"T", []string{"a:x", "b:z"}, "", "a\x1fb"},
	} {
		if _, _, _, _, _, err := QuestionFields(tc.title, tc.options, tc.recommend, tc.key, ""); code(err) != "bad_run_field" {
			t.Errorf("%s: err = %v, want bad_run_field", name, err)
		}
	}
	_, opts, _, _, reasoning, err := QuestionFields("T", []string{"a: x:y ", "b:z"}, "b", "area.topic", " why | because ")
	if err != nil || opts[0] != (Option{"a", "x:y"}) || reasoning != "why | because" {
		t.Errorf("the label ends at the first colon and the reasoning may hold a pipe: %+v %q %v", opts, reasoning, err)
	}
}

func TestRun_End_CloseSteps_ClosesUnfinishedStepsOnly(t *testing.T) {
	root := plainRoot(t)
	run := mustBegin(t, root, minutes(0), "s1")
	a := mustStep(t, root, run.ID, implementer("a"), minutes(1))
	b := mustStep(t, root, run.ID, implementer("b"), minutes(1))
	mustStep(t, root, run.ID, StepArgs{Phase: "done", Step: ptr(a.ID)}, minutes(2))
	if _, _, err := End(root, run.ID, "fail", nil, "limit", minutes(3), nil); code(err) != "bad_run_field" {
		t.Errorf("--reason without --close-steps fail: err = %v", err)
	}
	got, closed, err := End(root, run.ID, "fail", ptr("fail"), "rate limit", minutes(3), nil)
	if err != nil || len(closed) != 1 || closed[0] != b.ID {
		t.Fatalf("closed = %v, %v", closed, err)
	}
	if s := got.Steps[1]; s.Phase != "fail" || s.Reason != "rate limit" || got.Steps[0].Phase != "done" {
		t.Errorf("steps = %+v", got.Steps)
	}
}

// The ledger lock is the file beside the shared ledger that a Python slicer
// takes too: a held lock stops a Go writer, with code locked.
func TestLedger_SharedLockFile_IsTheOneAPythonWriterTakes(t *testing.T) {
	skipWithoutFlock(t)
	repo := newRepo(t)
	common, _ := CommonLedgerPath(repo)
	lock := filepath.Join(filepath.Dir(common), CommonLockName)
	if CommonLockName != "relay-runs.lock" || filepath.Base(filepath.Dir(common)) != "slicer" {
		t.Fatalf("lock = %s: Python locks <git common dir>/slicer/relay-runs.lock", lock)
	}
	release, err := store.FileLock(lock, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(store.LockTimeoutEnv, "0.2")
	_, err = Begin(repo, []string{"s1"}, nil, minutes(0), nil)
	release()
	if code(err) != "locked" {
		t.Errorf("Begin while the ledger lock is held: err = %v, want locked", err)
	}
	if _, statErr := os.Stat(common); statErr == nil {
		t.Error("a writer that timed out on the lock wrote the ledger")
	}
	if _, err := Begin(repo, []string{"s1"}, nil, minutes(0), nil); err != nil {
		t.Errorf("Begin after the lock is released: %v", err)
	}
}

// Two worktrees appending at once keep every line, and never write at the same
// time: the appends are serialised by the shared lock.
func TestLedger_ConcurrentAppendsFromTwoWorktrees_KeepEveryLine(t *testing.T) {
	skipWithoutFlock(t)
	repo := newRepo(t)
	trees := []string{linked(t, repo, "one"), linked(t, repo, "two")}
	var inside, overlaps atomic.Int32
	old := appendEvent
	appendEvent = func(root string, e Event, path string) error {
		n := inside.Add(1)
		for {
			o := overlaps.Load()
			if n <= o || overlaps.CompareAndSwap(o, n) {
				break
			}
		}
		time.Sleep(10 * time.Millisecond) // long enough that an unlocked second writer lands inside
		defer inside.Add(-1)
		return old(root, e, path)
	}
	t.Cleanup(func() { appendEvent = old })
	t.Setenv(store.LockTimeoutEnv, "30")
	var wg sync.WaitGroup
	errs := make(chan error, len(trees))
	for _, tree := range trees {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 6 {
				if _, err := Begin(tree, []string{"s1"}, nil, time.Time{}, nil); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	common, _ := CommonLedgerPath(repo)
	events := eventsOf(t, common)
	ids := map[string]bool{}
	for _, e := range events {
		ids[field(e, "run")] = true
	}
	if len(events) != 12 || len(ids) != 12 {
		t.Errorf("%d events of %d runs, want 12 of 12", len(events), len(ids))
	}
	if overlaps.Load() != 1 {
		t.Errorf("%d appends overlapped, want 1: the lock must serialise them", overlaps.Load())
	}
}

// End copies a run's local events into the shared ledger first, so removing the
// worktree afterwards loses none of them.
func TestLedger_End_AbsorbsLocalStepsIntoShared(t *testing.T) {
	repo := newRepo(t)
	wt := linked(t, repo, "wt")
	run := mustBegin(t, wt, minutes(0), "s1")
	common, _ := CommonLedgerPath(wt)
	lift := sandbox(t, filepath.Dir(common))
	var ids []string
	for _, task := range []string{"write tests", "review"} {
		ids = append(ids, mustStep(t, wt, run.ID, StepArgs{Phase: "start", Role: "gate", Agent: "A", Task: task}, minutes(1)).ID)
	}
	lift()
	var report Report
	got, _, err := End(repo, run.ID, "pass", nil, "", minutes(2), &report)
	if err != nil {
		t.Fatal(err)
	}
	if report.Absorbed != 2 {
		t.Errorf("absorbed %d events, want 2", report.Absorbed)
	}
	var kinds []string
	for _, e := range eventsOf(t, common) {
		kinds = append(kinds, field(e, "event"))
	}
	if strings.Join(kinds, " ") != "begin step step end" {
		t.Errorf("shared ledger = %v", kinds)
	}
	// With the worktree's file gone the run is still whole.
	if err := os.Remove(LegacyLedgerPath(wt)); err != nil {
		t.Fatal(err)
	}
	runs, err := ListRuns(repo, minutes(3), true, false)
	if err != nil || len(runs) != 1 || len(runs[0].Steps) != 2 || runs[0].Steps[0].Task != "write tests" || got.Outcome != "pass" {
		t.Errorf("after the local file is gone: %+v, %v", runs, err)
	}
	_ = ids
}

// A shared ledger that stays unwritable ends the run locally and copies nothing.
func TestLedger_End_SharedStillReadOnly_EndsLocally(t *testing.T) {
	repo := newRepo(t)
	wt := linked(t, repo, "wt")
	run := mustBegin(t, wt, minutes(0), "s1")
	common, _ := CommonLedgerPath(wt)
	sandbox(t, filepath.Dir(common))
	mustStep(t, wt, run.ID, StepArgs{Phase: "start", Role: "gate", Agent: "A"}, minutes(1))
	shared := fileBytes(t, common)
	var report Report
	got, _, err := End(wt, run.ID, "fail", nil, "", minutes(2), &report)
	if err != nil || got.Outcome != "fail" {
		t.Fatalf("End = %+v, %v", got, err)
	}
	if report.Absorbed != 0 || report.FellBackFrom != common {
		t.Errorf("report = %+v", report)
	}
	if string(fileBytes(t, common)) != string(shared) {
		t.Error("the shared ledger changed")
	}
	if n := len(eventsOf(t, LegacyLedgerPath(wt))); n != 2 {
		t.Errorf("local ledger has %d events, want the step and the end", n)
	}
}

// A damaged local ledger is refused before anything is added to it.
func TestLedger_Fallback_LocalLedgerDamaged_RefusedAndLeftAsItWas(t *testing.T) {
	repo := newRepo(t)
	wt := linked(t, repo, "wt")
	run := mustBegin(t, wt, minutes(0), "s1")
	common, _ := CommonLedgerPath(wt)
	sandbox(t, filepath.Dir(common))
	damaged := `{"v":1,"event":"ste`
	writeLocal(t, wt, []byte(damaged))
	_, _, err := RecordStep(wt, run.ID, StepArgs{Phase: "start", Role: "gate", Agent: "A"}, minutes(1), nil)
	if code(err) != "corrupt" {
		t.Errorf("err = %v, want corrupt", err)
	}
	if got := string(fileBytes(t, LegacyLedgerPath(wt))); got != damaged {
		t.Errorf("local ledger = %q, want it untouched", got)
	}
}

// Fallback ids carry the checkout's prefix, so the shared ledger and a
// checkout's own file never issue the same id.
func TestLedger_FallbackIds_PrefixedAndDistinctFromSharedNumbers(t *testing.T) {
	repo := newRepo(t)
	wt := linked(t, repo, "wt")
	run := mustBegin(t, wt, minutes(0), "s1")
	common, _ := CommonLedgerPath(wt)
	lift := sandbox(t, filepath.Dir(common))
	local := mustStep(t, wt, run.ID, StepArgs{Phase: "start", Role: "gate", Agent: "A"}, minutes(1))
	lift()
	shared := mustStep(t, repo, run.ID, StepArgs{Phase: "start", Role: "reviewer", Agent: "B"}, minutes(2))
	prefix := FallbackStepPrefix(wt)
	if !regexp.MustCompile(`^c[0-9a-f]{8}-$`).MatchString(prefix) || local.ID != prefix+"1" || shared.ID != "1" {
		t.Errorf("fallback id %q (prefix %q) and shared id %q, want prefix+1 and 1", local.ID, prefix, shared.ID)
	}
	if FallbackStepPrefix(wt) != prefix || FallbackStepPrefix(repo) == prefix {
		t.Error("a checkout keeps its prefix, and two checkouts differ")
	}
	got, _ := ListRuns(repo, minutes(3), true, false)
	if len(got[0].Steps) != 2 {
		t.Errorf("steps = %+v, want both", got[0].Steps)
	}
}

// A local ledger's events of a run no ledger begins are skipped, not fatal; the
// shared ledger itself must be sound.
func TestLedger_List_LocalStepForUnknownRun_IsSkippedAndSharedCorruptionIsFatal(t *testing.T) {
	repo := newRepo(t)
	wt := linked(t, repo, "wt")
	run := mustBegin(t, wt, minutes(0), "s1")
	ghost := StepEvent(StepSpec{Run: "run-ghost", At: minutes(1), Step: "1", Phase: "start", Fields: Fields{Role: "a", Agent: "A"}})
	line, _ := jsonio.EncodeCompact(ghost)
	writeLocal(t, wt, line)
	runs, err := ListRuns(repo, minutes(2), true, false)
	if err != nil || len(runs) != 1 || runs[0].ID != run.ID {
		t.Errorf("runs = %+v, %v, want just %s", runs, err, run.ID)
	}
	common, _ := CommonLedgerPath(repo)
	f, _ := os.OpenFile(common, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("{not json\n")
	f.Close()
	_, err = ListRuns(repo, minutes(2), true, false)
	if code(err) != "corrupt" || !strings.Contains(err.Error(), "relay-runs.jsonl:2") {
		t.Errorf("err = %v, want corrupt naming the file and line 2", err)
	}
}

func TestLedger_ReadEvents_TornTailAndNewerSchema(t *testing.T) {
	dir := tempDir(t)
	path := filepath.Join(dir, "l.jsonl")
	begin, _ := jsonio.EncodeCompact(BeginEvent("r", minutes(0), []string{"s1"}, "w"))
	os.WriteFile(path, append(begin, []byte(`{"v":1,"event":"ste`)...), 0o644)
	if _, err := ReadEvents(path, false); code(err) != "corrupt" {
		t.Errorf("a writer reading a torn tail: err = %v, want corrupt", err)
	}
	if got, err := ReadEvents(path, true); err != nil || len(got) != 1 {
		t.Errorf("a reader without a lock skips the torn tail: %d events, %v", len(got), err)
	}
	os.WriteFile(path, []byte(`{"v":2,"event":"begin"}`+"\n"), 0o644)
	if _, err := ReadEvents(path, false); code(err) != "schema_too_new" {
		t.Errorf("a newer schema: err = %v, want schema_too_new", err)
	}
	os.WriteFile(path, []byte(`{"v":1,"event":"step","run":"r","at":"2026-10-14T12:00:00Z","step":"x1","phase":"start","role":"","agent":"","vendor":"","model":"","reasoning":"","task":"","parent":""}`+"\n"), 0o644)
	if _, err := ReadEvents(path, false); code(err) != "corrupt" {
		t.Errorf("a step id that is neither a number nor a prefixed number: err = %v", err)
	}
}

// A task may hold U+2028, which only "\n" may split lines on.
func TestLedger_Step_TaskWithLineSeparator_RoundTrips(t *testing.T) {
	root := plainRoot(t)
	run := mustBegin(t, root, minutes(0), "s1")
	task := "a b\u0085c"
	step := mustStep(t, root, run.ID, StepArgs{Phase: "start", Role: "gate", Agent: "A", Task: task}, minutes(1))
	if step.Task != task {
		t.Errorf("task = %q, want %q", step.Task, task)
	}
}

// A ledger line that lacks only its newline (a hand edit) stays its own line
// when the next event is appended.
func TestLedger_Append_FinalLineWithoutNewline_StaysItsOwnLine(t *testing.T) {
	root := plainRoot(t)
	run := mustBegin(t, root, minutes(0), "s1")
	path := LegacyLedgerPath(root)
	data := fileBytes(t, path)
	if err := os.WriteFile(path, []byte(strings.TrimSuffix(string(data), "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	mustStep(t, root, run.ID, StepArgs{Phase: "start", Role: "gate", Agent: "A"}, minutes(1))
	if n := len(eventsOf(t, path)); n != 2 {
		t.Errorf("%d events, want 2", n)
	}
}
