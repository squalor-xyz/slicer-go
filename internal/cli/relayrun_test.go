package cli

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/store"
)

// The seeded ledger the read commands run against: every stamp is years old,
// so a run with nothing waiting is stale, and one waiting on the owner is still
// active.
const seededLedger = `{"v": 1, "event": "begin", "run": "run-old", "at": "2020-01-02T03:04:05Z", "items": ["S01"], "worktree": "wt-old"}
{"v": 1, "event": "step", "run": "run-old", "at": "2020-01-02T03:05:00Z", "step": "1", "phase": "start", "role": "implementer", "agent": "Claude Code", "vendor": "Anthropic", "model": "sonnet", "reasoning": "high", "task": "write", "parent": ""}
{"v": 1, "event": "begin", "run": "run-wait", "at": "2020-01-02T04:00:00Z", "items": ["S02", "S03"], "worktree": "wt-wait"}
{"v": 1, "event": "step", "run": "run-wait", "at": "2020-01-02T04:01:00Z", "step": "1", "phase": "start", "role": "orchestrator", "agent": "Claude Code", "vendor": "", "model": "opus", "reasoning": "", "task": "", "parent": ""}
{"v": 1, "event": "step", "run": "run-wait", "at": "2020-01-02T04:02:00Z", "step": "1", "phase": "start", "role": "", "agent": "", "vendor": "", "model": "", "reasoning": "", "task": "", "parent": "", "waiting_on": "owner", "question": {"id": "q1", "title": "Which?", "options": [{"label": "a", "summary": "first"}, {"label": "b", "summary": "second"}], "recommend": "a", "blocker": true, "key": "", "reasoning": ""}}
{"v": 1, "event": "begin", "run": "run-done", "at": "2020-01-02T05:00:00Z", "items": ["S04"], "worktree": "wt-done"}
{"v": 1, "event": "step", "run": "run-done", "at": "2020-01-02T05:01:00Z", "step": "1", "phase": "start", "role": "implementer", "agent": "Codex CLI", "vendor": "OpenAI", "model": "gpt", "reasoning": "", "task": "", "parent": ""}
{"v": 1, "event": "step", "run": "run-done", "at": "2020-01-02T05:09:00Z", "step": "1", "phase": "done", "role": "", "agent": "", "vendor": "", "model": "", "reasoning": "", "task": "", "parent": ""}
{"v": 1, "event": "end", "run": "run-done", "at": "2020-01-02T05:10:00Z", "outcome": "pass"}
`

func ledgerProject(t *testing.T, seed string) string {
	t.Helper()
	root := lifecycleProject(t, started("S01"))
	if seed != "" {
		writeFile(t, filepath.Join(root, store.DirName, "relay-runs.jsonl"), seed)
	}
	return root
}

func TestRelayRun_Commands_FlowInTextAndJSON(t *testing.T) {
	root := ledgerProject(t, "")
	code, out, errOut := run(t, "relay-run", "begin", "S01", "S02", "--worktree", "somewhere/wt-one", "--root", root)
	id := strings.TrimSpace(out)
	if code != 0 || errOut != "" || !regexp.MustCompile(`^run-\d{8}-\d{6}-[0-9a-f]{4}$`).MatchString(id) {
		t.Fatalf("begin = %d, %q, %q", code, out, errOut)
	}
	step := func(args ...string) string {
		t.Helper()
		code, out, errOut := run(t, append([]string{"relay-run", "step", id, "--root", root}, args...)...)
		if code != 0 || errOut != "" {
			t.Fatalf("step %v = %d, %q, %q", args, code, out, errOut)
		}
		return strings.TrimSpace(out)
	}
	if got := step("--role", "implementer", "--agent", "Claude Code", "--model", "sonnet", "--phase", "start", "--task", "write"); got != "1" {
		t.Errorf("first step id = %q", got)
	}
	if got := step("--role", "reviewer", "--agent", "Codex CLI", "--phase", "start", "--parent", "1"); got != "2" {
		t.Errorf("second step id = %q", got)
	}
	code, out, errOut = run(t, "relay-run", "ask", id, "--step", "1", "--title", "Which?", "--option", "a:first", "--option", "b:second",
		"--recommend", "a", "--blocker", "--root", root)
	if code != 0 || out != "q1\n" || errOut != "" {
		t.Fatalf("ask = %d, %q, %q", code, out, errOut)
	}
	code, out, _ = run(t, "relay-run", "list", "--root", root)
	wantHead := "  items S01,S02  wt wt-one  2 steps, 1 running, 1 waiting, 1 subagent\n"
	if code != 0 || !strings.Contains(out, id+"  active  waiting owner"+wantHead) ||
		!strings.Contains(out, "\n    2  reviewer  Codex CLI  -  -  start  -\n") ||
		!strings.Contains(out, "\n      question q1 open  Which?\n") ||
		!regexp.MustCompile(`\n  1  implementer  Claude Code  sonnet  -  wait:owner [0-9]+s  write\n`).MatchString(out) {
		t.Errorf("list = %d\n%s", code, out)
	}
	if code, out, errOut := run(t, "relay-run", "answer", id, "q1", "--get", "--root", root); code != 0 || out != "unanswered\n" || errOut != "" {
		t.Errorf("answer --get before an answer = %d, %q, %q", code, out, errOut)
	}
	if code, out, errOut := run(t, "relay-run", "answer", id, "q1", "--option", "a", "--why", "cheapest", "--by", "ann", "--root", root); code != 0 || out != "q1\n" || errOut != "" {
		t.Errorf("answer = %d, %q, %q", code, out, errOut)
	}
	if code, out, errOut := run(t, "relay-run", "answer", id, "q1", "--get", "--root", root); code != 0 || out != "a\nwhy: cheapest\n" || errOut != "" {
		t.Errorf("answer --get = %d, %q, %q", code, out, errOut)
	}
	code, out, errOut = run(t, "relay-run", "end", id, "--outcome", "pass", "--root", root)
	if code != 0 || out != "ended "+id+" pass\n" || errOut != "slicer: ended "+id+" with running steps: 1, 2\n" {
		t.Errorf("end = %d, %q, %q", code, out, errOut)
	}
	code, out, errOut = run(t, "relay-run", "list", id, "--json", "--root", root)
	var got struct {
		Runs []struct {
			ID, State, Outcome, Worktree string
			Items                        []string
			Counts                       struct{ Steps, Running, Waiting, Subagents int }
			Steps                        []struct {
				ID, Phase string
				Question  struct {
					ID     string
					Answer struct{ Option, Why, By string }
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || code != 0 || errOut != "" || len(got.Runs) != 1 {
		t.Fatalf("list --json = %d, %q, %q, %v", code, out, errOut, err)
	}
	r := got.Runs[0]
	if r.ID != id || r.State != "ended" || r.Outcome != "pass" || r.Worktree != "wt-one" || strings.Join(r.Items, ",") != "S01,S02" ||
		r.Counts.Steps != 2 || r.Counts.Running != 0 || r.Counts.Waiting != 0 || r.Counts.Subagents != 1 ||
		r.Steps[0].Question.ID != "q1" || r.Steps[0].Question.Answer.Option != "a" || r.Steps[0].Question.Answer.By != "ann" {
		t.Errorf("run = %+v", r)
	}
	// --lean only compacts: nothing is dropped.
	if _, lean, _ := run(t, "relay-run", "list", id, "--json", "--lean", "--root", root); !strings.Contains(lean, `"closed_steps"`) && !strings.Contains(lean, `"waiting_on":""`) {
		t.Errorf("lean list dropped fields: %s", lean)
	}
}

func TestRelayRun_Refusals(t *testing.T) {
	root := ledgerProject(t, seededLedger)
	for _, tc := range []struct {
		args    []string
		exit    int
		message string
	}{
		{[]string{"answer", "run-wait", "q1", "--get", "--option", "a", "--by", "x"}, 2, "--get reads an answer and takes no --option, --by"},
		{[]string{"answer", "run-wait", "q1"}, 2, "an answer takes --option LABEL or --text TEXT, not both and not neither"},
		{[]string{"answer", "run-wait", "q9", "--get"}, 2, "relay run run-wait has no question 'q9'; its questions are q1. `relay-run ask` asks one and `relay-run list` shows them"},
		{[]string{"answer", "run-done", "q1", "--get"}, 2, "relay run run-done has no question 'q1'; it has asked none. `relay-run ask` asks one and `relay-run list` shows them"},
		{[]string{"step", "run-done", "--step", "1", "--phase", "start"}, 2, "relay run run-done ended with outcome pass; begin a new run instead"},
		{[]string{"step", "run-none", "--role", "gate", "--agent", "A", "--phase", "start"}, 2, "no relay run 'run-none' in "},
		{[]string{"list", "run-none"}, 2, "unknown run 'run-none'; searched ledgers: "},
		{[]string{"stats", "--since", "yesterday"}, 2, "--since: invalid timestamp 'yesterday'; use an ISO8601 timestamp with a timezone, for example 2026-10-05T12:00:00Z."},
		{[]string{"begin"}, 2, ""},
	} {
		code, _, errOut := run(t, append(append([]string{"relay-run"}, tc.args...), "--root", root)...)
		if code != tc.exit || !strings.Contains(errOut, tc.message) {
			t.Errorf("relay-run %v = %d, %q; want %d and %q", tc.args, code, errOut, tc.exit, tc.message)
		}
	}
	// Refused writes leave the ledger as it was.
	if got := readFile(t, filepath.Join(root, store.DirName, "relay-runs.jsonl")); got != seededLedger {
		t.Errorf("a refused call changed the ledger:\n%s", got)
	}
}

// The read commands against a ledger of old stamps: the clock is the only input
// that is not in the ledger, and these runs are far past it.
func TestRelayRun_List_SeededLedger_StaleActiveAndEnded(t *testing.T) {
	root := ledgerProject(t, seededLedger)
	code, out, errOut := run(t, "relay-run", "list", "run-old", "--root", root)
	want := "run-old  stale  items S01  wt wt-old  1 step, 1 running, 0 subagents\n" +
		"  1  implementer  Claude Code  sonnet  high  start  write\n"
	if code != 0 || out != want || errOut != "" {
		t.Errorf("list run-old = %d, %q, %q; want %q", code, out, errOut, want)
	}
	code, out, errOut = run(t, "relay-run", "list", "run-done", "--root", root)
	want = "run-done  ended  pass  items S04  wt wt-done  1 step, 0 running, 0 subagents\n" +
		"  1  implementer  Codex CLI  gpt  -  done  -\n"
	if code != 0 || out != want || errOut != "" {
		t.Errorf("list run-done = %d, %q, %q; want %q", code, out, errOut, want)
	}
	code, out, errOut = run(t, "relay-run", "list", "--active", "--root", root)
	if code != 0 || errOut != "" || !strings.HasPrefix(out, "run-wait  active  waiting owner  items S02,S03  wt wt-wait  1 step, 0 running, 1 waiting, 0 subagents\n") ||
		strings.Contains(out, "run-old") || strings.Contains(out, "run-done") || !strings.Contains(out, "\n      question q1 open  Which?\n") {
		t.Errorf("list --active = %d, %q, %q: only the run waiting on the owner stays active", code, out, errOut)
	}
	if code, out, _ := run(t, "relay-run", "list", "--root", ledgerProject(t, "")); code != 0 || out != "no relay runs\n" {
		t.Errorf("empty list = %d, %q", code, out)
	}
	code, out, errOut = run(t, "relay-run", "stats", "--root", root)
	if code != 0 || errOut != "" || !strings.HasPrefix(out, "relay runs: 3 (1 pass, 0 fail, 0 stopped, 2 unended); 1 measured\nwall time: median 10m00s, longest 10m00s\n") ||
		!strings.HasSuffix(out, "per run: --json\n") {
		t.Errorf("stats = %d, %q, %q", code, out, errOut)
	}
	if code, out, _ := run(t, "relay-run", "stats", "--since", "2020-01-02", "--json", "--root", root); code != 0 || !strings.Contains(out, `"since": "2020-01-02T00:00:00Z"`) {
		t.Errorf("stats --since = %d, %q", code, out)
	}
	if code, out, _ := run(t, "relay-run", "stats", "--since", "2021-01-01", "--root", root); code != 0 || !strings.HasPrefix(out, "relay runs: 0 (0 pass") {
		t.Errorf("stats --since 2021 = %d, %q", code, out)
	}
}

// land refuses (run_active) while a relay run that has not ended names the
// item, before anything is written, as Python's refuse_active_run does.
func TestLand_ActiveRelayRun_Refused(t *testing.T) {
	main, _ := landProject(t, started("S01"))
	index := readFile(t, filepath.Join(main, store.DirName, store.IndexName))
	code, out, errOut := run(t, "relay-run", "begin", "S01", "S09", "--root", main)
	id := strings.TrimSpace(out)
	if code != 0 || errOut != "" {
		t.Fatalf("begin = %d, %q, %q", code, out, errOut)
	}
	code, out, errOut = run(t, "land", "S01", "--branch", "feat", "--note", "landed", "--owner", "kim", "--json", "--root", main)
	want := "slicer: relay run " + id + " is still active on S01; end it with `slicer relay-run end " + id + " --outcome ...`, then run land again\n"
	if code != 2 || errOut != want || !strings.Contains(out, `"code": "run_active"`) {
		t.Errorf("land with an active run = %d, %q, %q", code, out, errOut)
	}
	if readFile(t, filepath.Join(main, store.DirName, store.IndexName)) != index {
		t.Error("a refused land changed the index")
	}
	if exists(filepath.Join(main, store.DirName, store.SlicesDirName, "done", "S01.json")) {
		t.Error("a refused land moved the slice")
	}
	if code, _, errOut := run(t, "relay-run", "end", id, "--outcome", "pass", "--root", main); code != 0 {
		t.Fatalf("end: %d, %q", code, errOut)
	}
	if code, out, errOut := run(t, "land", "S01", "--branch", "feat", "--note", "landed", "--owner", "kim", "--root", main); code != 0 || !strings.HasPrefix(out, "S01 -> done\n") {
		t.Errorf("land after the run ended = %d, %q, %q", code, out, errOut)
	}
}

// A run on other items, and a run that has gone stale (the orchestrator
// probably died), do not stop a land.
func TestLand_RunOnOtherItemOrStale_NotRefused(t *testing.T) {
	for name, seed := range map[string]string{
		"other item": `{"v": 1, "event": "begin", "run": "run-x", "at": "2020-01-02T03:04:05Z", "items": ["S02"], "worktree": "w"}` + "\n" +
			`{"v": 1, "event": "step", "run": "run-x", "at": "2020-01-02T03:05:00Z", "step": "1", "phase": "start", "role": "gate", "agent": "A", "vendor": "", "model": "", "reasoning": "", "task": "", "parent": "", "waiting_on": "owner"}` + "\n",
		"stale": `{"v": 1, "event": "begin", "run": "run-x", "at": "2020-01-02T03:04:05Z", "items": ["S01"], "worktree": "w"}` + "\n",
	} {
		main, _ := landProject(t, started("S01"))
		writeFile(t, filepath.Join(main, ".git", "slicer", "relay-runs.jsonl"), seed)
		if code, out, errOut := run(t, "land", "S01", "--branch", "feat", "--note", "landed", "--owner", "kim", "--root", main); code != 0 || !strings.HasPrefix(out, "S01 -> done\n") {
			t.Errorf("%s: land = %d, %q, %q", name, code, out, errOut)
		}
	}
}
