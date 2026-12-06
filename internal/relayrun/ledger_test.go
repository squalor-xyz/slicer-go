package relayrun

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
)

// The shared ledger cannot be written (a sandbox that allows writes only in
// the slice worktree): the step goes to the checkout's own file under a
// prefixed id, the shared file is untouched, and the report says so.
func TestLedger_ReadOnlyCommonDir_FallsBackLocal(t *testing.T) {
	repo := newRepo(t)
	wt := linked(t, repo, "wt")
	run := mustBegin(t, wt, minutes(0), "s1")
	common, ok := CommonLedgerPath(wt)
	if !ok {
		t.Fatal("a linked worktree has no shared ledger")
	}
	shared := fileBytes(t, common)
	sandbox(t, filepath.Dir(common))

	var report Report
	_, step, err := RecordStep(wt, run.ID, StepArgs{Phase: "start", Role: "reviewer", Agent: "Codex CLI"}, minutes(1), &report)
	if err != nil {
		t.Fatalf("RecordStep: %v", err)
	}
	if !regexp.MustCompile(`^c[0-9a-f]{8}-1$`).MatchString(step.ID) {
		t.Errorf("step id = %q, want a checkout prefix and 1", step.ID)
	}
	if report.FellBackFrom != common || report.WroteTo != LegacyLedgerPath(wt) {
		t.Errorf("report = %+v, want fallback from %s to %s", report, common, LegacyLedgerPath(wt))
	}
	local := eventsOf(t, LegacyLedgerPath(wt))
	if len(local) != 1 || field(local[0], "event") != "step" || field(local[0], "run") != run.ID || field(local[0], "role") != "reviewer" {
		t.Errorf("local ledger = %v, want one reviewer step of %s", local, run.ID)
	}
	if got := fileBytes(t, common); !bytes.Equal(got, shared) {
		t.Errorf("the shared ledger changed:\n%s\nwas:\n%s", got, shared)
	}
}

// The lock can be taken but the ledger file itself refuses the append: the
// step still falls back to the checkout's own file.
func TestLedger_ReadOnlyLedgerFile_LockTaken_FallsBackLocal(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file modes do not simulate a refused append here")
	}
	repo := newRepo(t)
	wt := linked(t, repo, "wt")
	run := mustBegin(t, wt, minutes(0), "s1")
	common, _ := CommonLedgerPath(wt)
	if err := os.Chmod(common, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(common, 0o644) })
	shared := fileBytes(t, common)

	var report Report
	_, step, err := RecordStep(wt, run.ID, StepArgs{Phase: "start", Role: "reviewer", Agent: "Codex CLI"}, minutes(1), &report)
	if err != nil {
		t.Fatalf("RecordStep: %v", err)
	}
	if !regexp.MustCompile(`^c[0-9a-f]{8}-1$`).MatchString(step.ID) || report.FellBackFrom != common || report.WroteTo != LegacyLedgerPath(wt) {
		t.Errorf("step %q, report %+v: want a fallback from %s", step.ID, report, common)
	}
	if got := fileBytes(t, common); !bytes.Equal(got, shared) {
		t.Errorf("the shared ledger changed:\n%s", got)
	}
	if local := eventsOf(t, LegacyLedgerPath(wt)); len(local) != 1 || field(local[0], "role") != "reviewer" {
		t.Errorf("local ledger = %v", local)
	}
}

// An answer, or a child step, written to the shared ledger for a step only a
// local file holds copies that file's events first: removing the worktree
// afterwards must not leave the answer pointing at nothing.
func TestLedger_AnswerOrChildOfLocalStep_CopiesLocalEventsFirst(t *testing.T) {
	repo := newRepo(t)
	wt := linked(t, repo, "wt")
	run := mustBegin(t, wt, minutes(0), "s1")
	common, _ := CommonLedgerPath(wt)
	lift := sandbox(t, filepath.Dir(common))
	step := mustStep(t, wt, run.ID, StepArgs{Phase: "start", Role: "implementer", Agent: "Codex CLI"}, minutes(1))
	_, _, q, err := Ask(wt, run.ID, AskArgs{Step: step.ID, Title: "Which?", Options: []string{"a:first", "b:second"}, Blocker: true}, minutes(2), nil)
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	lift()

	if _, _, _, err := Answer(repo, run.ID, q.ID, ptr("a"), nil, "", "ann", minutes(3), nil); err != nil {
		t.Fatalf("Answer from the main checkout: %v", err)
	}
	child := StepArgs{Phase: "start", Role: "reviewer", Agent: "Codex CLI", Parent: step.ID}
	if _, _, err := RecordStep(repo, run.ID, child, minutes(4), nil); err != nil {
		t.Fatalf("child step from the main checkout: %v", err)
	}
	if err := os.Remove(LegacyLedgerPath(wt)); err != nil {
		t.Fatal(err)
	}
	runs, err := ListRuns(repo, minutes(5), true, false)
	if err != nil || len(runs) != 1 || len(runs[0].Steps) != 2 {
		t.Fatalf("after the local file is gone: %+v, %v", runs, err)
	}
	first, second := runs[0].Steps[0], runs[0].Steps[1]
	if first.ID != step.ID || first.Role != "implementer" || len(first.Questions) != 1 ||
		!first.Questions[0].Answered || first.Questions[0].Answer.Option != "a" || second.Parent != step.ID {
		t.Errorf("steps = %+v %+v, want the local step with its answered question and its child", first, second)
	}
}

// Each reason to copy a run's local events before a shared append, alone: the
// shared ledger lacks the run's begin, the new step's parent, or the question
// an answer is for. Without the copy the write would leave the shared ledger
// unreadable once the worktree's own file is gone.
func TestLedger_SharedAppend_CopiesLocalEventsForEachMissingReference(t *testing.T) {
	for _, name := range []string{"begin", "parent", "step", "question"} {
		t.Run(name, func(t *testing.T) {
			repo := newRepo(t)
			wt := linked(t, repo, "wt")
			first := mustBegin(t, wt, minutes(0), "s1") // creates the shared ledger directory
			common, _ := CommonLedgerPath(wt)
			var (
				runID string
				write func() error
				check func(r *Run)
			)
			switch name {
			case "begin":
				lift := sandbox(t, filepath.Dir(common))
				run := mustBegin(t, wt, minutes(1), "s2") // begun while the shared ledger refuses writes
				lift()
				runID = run.ID
				write = func() error {
					_, _, err := RecordStep(repo, run.ID, StepArgs{Phase: "start", Role: "gate", Agent: "A"}, minutes(2), nil)
					return err
				}
				check = func(r *Run) {
					if len(r.Steps) != 1 || r.Steps[0].Role != "gate" || len(r.Items) != 1 || r.Items[0] != "s2" {
						t.Errorf("run = %+v, want the begun run with its one step", r)
					}
				}
			case "parent":
				lift := sandbox(t, filepath.Dir(common))
				parent := mustStep(t, wt, first.ID, StepArgs{Phase: "start", Role: "implementer", Agent: "A"}, minutes(1))
				lift()
				runID = first.ID
				write = func() error {
					_, _, err := RecordStep(repo, first.ID, StepArgs{Phase: "start", Role: "reviewer", Agent: "A", Parent: parent.ID}, minutes(2), nil)
					return err
				}
				check = func(r *Run) {
					if len(r.Steps) != 2 || r.Steps[0].ID != parent.ID || r.Steps[0].Role != "implementer" || r.Steps[1].Parent != parent.ID {
						t.Errorf("steps = %+v, want the local parent and its child", r.Steps)
					}
				}
			case "step":
				lift := sandbox(t, filepath.Dir(common))
				step := mustStep(t, wt, first.ID, StepArgs{Phase: "start", Role: "implementer", Agent: "A"}, minutes(1))
				lift()
				runID = first.ID
				write = func() error {
					_, _, err := RecordStep(repo, first.ID, StepArgs{Phase: "done", Step: ptr(step.ID)}, minutes(2), nil)
					return err
				}
				check = func(r *Run) {
					if len(r.Steps) != 1 || r.Steps[0].ID != step.ID || r.Steps[0].Role != "implementer" || r.Steps[0].Phase != "done" {
						t.Errorf("steps = %+v, want the local step, finished", r.Steps)
					}
				}
			case "question":
				step := mustStep(t, repo, first.ID, StepArgs{Phase: "start", Role: "implementer", Agent: "A"}, minutes(1)) // shared
				lift := sandbox(t, filepath.Dir(common))
				_, _, q, err := Ask(wt, first.ID, AskArgs{Step: step.ID, Title: "Which?", Options: []string{"a:first", "b:second"}}, minutes(2), nil)
				if err != nil {
					t.Fatalf("Ask: %v", err)
				}
				lift()
				runID = first.ID
				write = func() error {
					_, _, _, err := Answer(repo, first.ID, q.ID, ptr("b"), nil, "", "ann", minutes(3), nil)
					return err
				}
				check = func(r *Run) {
					if len(r.Steps) != 1 || len(r.Steps[0].Questions) != 1 || !r.Steps[0].Questions[0].Answered || r.Steps[0].Questions[0].Answer.Option != "b" {
						t.Errorf("steps = %+v, want the step with its answered question", r.Steps)
					}
				}
			}
			if err := write(); err != nil {
				t.Fatalf("write from the main checkout: %v", err)
			}
			if err := os.Remove(LegacyLedgerPath(wt)); err != nil {
				t.Fatal(err)
			}
			runs, err := ListRuns(repo, minutes(9), true, false)
			if err != nil {
				t.Fatalf("after the local file is gone: %v", err)
			}
			i := slices.IndexFunc(runs, func(r *Run) bool { return r.ID == runID })
			if i < 0 {
				t.Fatalf("run %s is gone: %+v", runID, runs)
			}
			check(runs[i])
		})
	}
}

// A local step whose parent no local event holds is copied without the parent,
// and the report names the pair, so the shared ledger still folds.
func TestLedger_End_StepWithLostParent_CopiedWithoutParentAndReported(t *testing.T) {
	repo := newRepo(t)
	wt := linked(t, repo, "wt")
	run := mustBegin(t, wt, minutes(0), "s1")
	common, _ := CommonLedgerPath(wt)
	lift := sandbox(t, filepath.Dir(common))
	parent := mustStep(t, wt, run.ID, StepArgs{Phase: "start", Role: "implementer", Agent: "Codex CLI"}, minutes(1))
	child := mustStep(t, wt, run.ID, StepArgs{Phase: "start", Role: "reviewer", Agent: "Codex CLI", Parent: parent.ID}, minutes(2))
	lift()
	// The parent's own record is gone: only the child's line stays in the file.
	local := eventsOf(t, LegacyLedgerPath(wt))
	if len(local) != 2 {
		t.Fatalf("local ledger has %d events, want the parent and the child", len(local))
	}
	kept, err := jsonio.EncodeCompact(local[1])
	if err != nil {
		t.Fatal(err)
	}
	writeLocal(t, wt, kept)

	var report Report
	if _, _, err := End(repo, run.ID, "pass", nil, "", minutes(3), &report); err != nil {
		t.Fatalf("End: %v", err)
	}
	if len(report.Orphaned) != 1 || report.Orphaned[0] != [2]string{child.ID, parent.ID} {
		t.Errorf("orphaned = %v, want [[%s %s]]", report.Orphaned, child.ID, parent.ID)
	}
	runs, err := ListRuns(repo, minutes(4), true, false)
	if err != nil || len(runs) != 1 || len(runs[0].Steps) != 1 || runs[0].Steps[0].ID != child.ID || runs[0].Steps[0].Parent != "" {
		t.Errorf("the shared ledger folds to %+v, %v; want the child without its parent", runs, err)
	}
}

// A shared ledger that cannot be written does not stop the run from being
// listed: every reader folds the shared file and the checkout-local ones.
func TestLedger_ReadOnlyCommonDir_ListFoldsLocalSteps(t *testing.T) {
	repo := newRepo(t)
	wt := linked(t, repo, "wt")
	run := mustBegin(t, wt, minutes(0), "s1")
	common, _ := CommonLedgerPath(wt)
	sandbox(t, filepath.Dir(common))
	for _, task := range []string{"write tests", "review"} {
		mustStep(t, wt, run.ID, StepArgs{Phase: "start", Role: "implementer", Agent: "Codex CLI", Task: task}, minutes(1))
	}
	for name, tree := range map[string]string{"worktree": wt, "main checkout": repo} {
		runs, err := ListRuns(tree, minutes(2), true, false)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(runs) != 1 || runs[0].ID != run.ID || len(runs[0].Steps) != 2 ||
			runs[0].Steps[0].Task != "write tests" || runs[0].Steps[1].Task != "review" {
			t.Errorf("%s lists %+v, want one run with both steps", name, runs)
		}
	}
}
