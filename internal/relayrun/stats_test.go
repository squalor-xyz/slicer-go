package relayrun

import (
	"strings"
	"testing"
	"time"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
)

func step(run string, at int, id, phase string, f Fields) Event {
	return StepEvent(StepSpec{Run: run, At: minutes(at), Step: id, Phase: phase, Fields: f})
}

func fold(t *testing.T, now time.Time, events ...Event) []*Run {
	t.Helper()
	runs, err := Fold([]Source{{Path: "ledger", Events: linesOf(events...)}}, now, 1)
	if err != nil {
		t.Fatal(err)
	}
	return runs
}

// An implementer, a gate that was followed by a fix round, the fix, and a gate
// with a recorded verdict: one fix round, one gate FAIL (by proxy), one PASS.
func TestStats_FixRoundAndGateFail_MeasuredFromEvents(t *testing.T) {
	imp := Fields{Role: "implementer", Agent: "Claude Code", Vendor: "Anthropic", Model: "sonnet"}
	gate := Fields{Role: "gate", Agent: "Codex CLI", Vendor: "OpenAI", Model: "gpt"}
	verdict := StepEvent(StepSpec{Run: "r1", At: minutes(11), Step: "4", Phase: "done", Verdict: "pass"})
	runs := fold(t, minutes(20),
		BeginEvent("r1", minutes(0), []string{"s1"}, "wt"),
		step("r1", 1, "1", "start", imp), step("r1", 5, "1", "done", Fields{}),
		step("r1", 5, "2", "start", gate), step("r1", 6, "2", "done", Fields{}),
		step("r1", 7, "3", "start", imp), step("r1", 10, "3", "done", Fields{}),
		step("r1", 10, "4", "start", gate), verdict,
		EndEvent("r1", minutes(12), "pass"),
		BeginEvent("r2", minutes(0), []string{"s2"}, "wt"), // never ended: counted unended, not measured
	)
	s := ComputeStats(runs, nil)
	if s.Total != 2 || s.Pass != 1 || s.Unended != 1 || s.Measured != 1 {
		t.Errorf("runs = %+v", s)
	}
	if s.FixTotal != 1 || s.FixRunsWithAny != 1 || s.FixRunsWithTwo != 0 {
		t.Errorf("fix rounds = %d/%d/%d, want 1/1/0", s.FixTotal, s.FixRunsWithAny, s.FixRunsWithTwo)
	}
	if s.GateRounds != 2 || s.GateFails != 1 || s.GateWithVerdict != 1 || s.GateByProxy != 1 {
		t.Errorf("gates = %d rounds, %d FAIL, %d with a verdict, %d by proxy", s.GateRounds, s.GateFails, s.GateWithVerdict, s.GateByProxy)
	}
	if s.WallMedian == nil || *s.WallMedian != 720 {
		t.Errorf("wall median = %v, want 720", s.WallMedian)
	}
	roleLine := func(r RoleStat) [4]any { return [4]any{r.Role, r.Steps, r.TotalSeconds, *r.MedianSeconds} }
	if len(s.Roles) != 2 || roleLine(s.Roles[0]) != [4]any{"implementer", 2, 420, 180} || roleLine(s.Roles[1]) != [4]any{"gate", 2, 120, 60} {
		t.Errorf("roles = %+v, want implementer then gate with the lower median", s.Roles)
	}
	want := []ModelStat{
		{Role: "implementer", Vendor: "Anthropic", Model: "sonnet", Steps: 2, Done: 2, Runs: 1, FixRounds: 1},
		{Role: "gate", Vendor: "OpenAI", Model: "gpt", Steps: 2, Done: 2, GatePass: 1, GateFail: 1, Runs: 1},
	}
	if len(s.ByModel) != 2 || s.ByModel[0] != want[0] || s.ByModel[1] != want[1] {
		t.Errorf("by model = %+v, want %+v", s.ByModel, want)
	}
	// `since` keeps the runs that began at or after it, and prints as a stamp.
	since := minutes(1)
	if got := ComputeStats(runs, &since); got.Total != 0 || got.Since != "2026-10-14T12:01:00Z" {
		t.Errorf("since: %+v", got)
	}
	// The JSON shape is the contract: null for a median with nothing behind it.
	empty := ComputeStats(nil, nil).ToDict()
	b, _ := jsonio.EncodeCompact(empty)
	if !strings.Contains(string(b), `"wall_seconds":{"median":null,"max":null}`) || !strings.Contains(string(b), `"since":null`) {
		t.Errorf("empty stats = %s", b)
	}
}

// Time spent waiting on the owner is counted once however many steps overlap,
// and a wait left open by `end` stops growing at the run's end.
func TestStats_OwnerWait_UnionOfOverlappingWaits(t *testing.T) {
	imp := Fields{Role: "implementer", Agent: "A"}
	orch := Fields{Role: "orchestrator", Agent: "A"}
	wait := func(at int, id string) Event {
		return StepEvent(StepSpec{Run: "r1", At: minutes(at), Step: id, Phase: "start", WaitingOn: "owner"})
	}
	runs := fold(t, minutes(30),
		BeginEvent("r1", minutes(0), []string{"s1"}, "wt"),
		step("r1", 0, "1", "start", imp), step("r1", 0, "2", "start", orch),
		wait(1, "1"), wait(3, "2"), step("r1", 5, "1", "start", Fields{}),
		EndEvent("r1", minutes(10), "stopped"),
	)
	s := ComputeStats(runs, nil)
	// step 1 waits 1..5, step 2 waits 3..10 (the end of the run): 1..10 together.
	if s.WaitRuns != 1 || s.WaitTotal != 540 || len(s.WaitBy) != 2 || s.WaitBy[0] != (WaitKind{"approval", 0}) || s.WaitBy[1] != (WaitKind{"owner", 540}) {
		t.Errorf("owner wait = %d runs, %d seconds, %+v", s.WaitRuns, s.WaitTotal, s.WaitBy)
	}
}
