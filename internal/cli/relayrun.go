package cli

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/relayrun"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

// The relay-run commands (Python cli_relay.py). The ledger is not roadmap
// state, so none of them takes the project lock, heals the render or refuses
// during a merge: internal/relayrun takes the ledger's own lock around each
// append, and list, answer --get and stats read without one.
func init() {
	for name, run := range map[string]func(*Context) (int, error){
		"relay-run/begin": runRunBegin, "relay-run/step": runRunStep, "relay-run/ask": runRunAsk,
		"relay-run/answer": runRunAnswer, "relay-run/end": runRunEnd, "relay-run/list": runRunList,
		"relay-run/stats": runRunStats,
	} {
		handlers[name] = Handler{Run: run}
	}
}

func runRoot(a *Args) (string, error) { return store.Discover(a.String("root")) }

// optionalString is the flag's value, or nil when the flag was not given.
func optionalString(a *Args, dest string) *string {
	if !a.Has(dest) {
		return nil
	}
	s := a.String(dest)
	return &s
}

// emitRun prints a relay-run result. The shape is the contract, so --lean only
// compacts it.
func emitRun(ctx *Context, payload jsonio.Value, text string) (int, error) {
	if ctx.Args.Bool("json") {
		encode := jsonio.Encode
		if ctx.Args.Bool("lean") {
			encode = jsonio.EncodeCompact
		}
		b, err := encode(payload)
		if err != nil {
			return 0, err
		}
		_, err = ctx.Stdout.Write(b)
		return 0, err
	}
	if text != "" {
		_, err := fmt.Fprintln(ctx.Stdout, text)
		return 0, err
	}
	return 0, nil
}

// countOf is "1 step", "2 steps", "0 steps": the text list says what each
// number counts.
func countOf(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// sayFallback is the one stderr line when a write went to the checkout's own
// file: the caller's sandbox refused the shared ledger, and the line says where
// the events are and how they get there.
func sayFallback(ctx *Context, r *relayrun.Report) {
	if r.FellBackFrom != "" {
		fmt.Fprintf(ctx.Stderr, "slicer: cannot write the shared relay-run ledger %s (permission denied); recorded in %s instead. "+
			"`relay-run end`, run where the shared ledger is writable, copies it there\n", r.FellBackFrom, r.WroteTo)
	}
}

// saySkipped is what a copy into the shared ledger left out, so a quiet `end`
// does not hide it.
func saySkipped(ctx *Context, r *relayrun.Report) {
	var parts []string
	for _, p := range r.Unreadable {
		parts = append(parts, "unreadable local ledger "+p)
	}
	if r.Invalid > 0 {
		parts = append(parts, countOf(r.Invalid, "invalid event")+" in the local ledgers")
	}
	if len(parts) > 0 {
		fmt.Fprintf(ctx.Stderr, "slicer: not copied to the shared relay-run ledger: %s\n", strings.Join(parts, "; "))
	}
}

// sayOrphaned is one stderr line per step copied without its parent, so a step
// that `list` shows as a root is not a surprise: the parent is in no ledger the
// copy held.
func sayOrphaned(ctx *Context, r *relayrun.Report) {
	for _, o := range r.Orphaned {
		fmt.Fprintf(ctx.Stderr, "slicer: step %s copied to the shared relay-run ledger without its parent %s, "+
			"which no copied ledger holds; `relay-run list` shows it as a root step\n", o[0], o[1])
	}
}

func runRunBegin(ctx *Context) (int, error) {
	a := ctx.Args
	root, err := runRoot(a)
	if err != nil {
		return 0, err
	}
	var report relayrun.Report
	run, err := relayrun.Begin(root, a.Strings("items"), optionalString(a, "worktree"), time.Time{}, &report)
	if err != nil {
		return 0, err
	}
	sayFallback(ctx, &report)
	saySkipped(ctx, &report)
	return emitRun(ctx, jsonio.Object{{Key: "run", Value: run.ToDict()}}, run.ID)
}

func runRunStep(ctx *Context) (int, error) {
	a := ctx.Args
	root, err := runRoot(a)
	if err != nil {
		return 0, err
	}
	var report relayrun.Report
	run, step, err := relayrun.RecordStep(root, a.String("run"), relayrun.StepArgs{
		Phase: a.String("phase"), Step: optionalString(a, "step"), Verdict: optionalString(a, "verdict"),
		Role: a.String("role"), Agent: a.String("agent"), Vendor: a.String("vendor"), Model: a.String("model"),
		Reasoning: a.String("reasoning"), Task: a.String("task"), Parent: a.String("parent"),
		WaitingOn: a.String("waiting_on"), Reason: a.String("reason"),
	}, time.Time{}, &report)
	if err != nil {
		return 0, err
	}
	sayFallback(ctx, &report)
	saySkipped(ctx, &report)
	sayOrphaned(ctx, &report)
	return emitRun(ctx, jsonio.Object{{Key: "run", Value: run.ToDict()}, {Key: "step", Value: step.ToDict()}}, step.ID)
}

func runRunAsk(ctx *Context) (int, error) {
	a := ctx.Args
	root, err := runRoot(a)
	if err != nil {
		return 0, err
	}
	var report relayrun.Report
	run, step, question, err := relayrun.Ask(root, a.String("run"), relayrun.AskArgs{
		Step: a.String("step"), Title: a.String("title"), Options: a.Strings("option"),
		Recommend: a.String("recommend"), Blocker: a.Bool("blocker"), Key: a.String("key"), Reasoning: a.String("reasoning"),
	}, time.Time{}, &report)
	if err != nil {
		return 0, err
	}
	sayFallback(ctx, &report)
	saySkipped(ctx, &report)
	sayOrphaned(ctx, &report)
	return emitRun(ctx, jsonio.Object{{Key: "run", Value: run.ToDict()}, {Key: "step", Value: step.ToDict()},
		{Key: "question", Value: question.ToDict()}}, question.ID)
}

func runRunAnswer(ctx *Context) (int, error) {
	a := ctx.Args
	root, err := runRoot(a)
	if err != nil {
		return 0, err
	}
	var (
		run      *relayrun.Run
		step     *relayrun.Step
		question *relayrun.Question
		text     string
	)
	if a.Bool("get") {
		var given []string
		for _, f := range []struct{ flag, dest string }{{"--option", "option"}, {"--text", "text"}, {"--why", "why"}, {"--by", "by"}} {
			if a.Has(f.dest) {
				given = append(given, f.flag)
			}
		}
		if len(given) > 0 {
			return 0, &serr.SlicerError{Code: "usage", Message: fmt.Sprintf("--get reads an answer and takes no %s", strings.Join(given, ", "))}
		}
		if run, step, question, err = relayrun.ReadQuestion(root, a.String("run"), a.String("question"), time.Time{}); err != nil {
			return 0, err
		}
		if !question.Answered {
			text = "unanswered"
		} else {
			text = question.Answer.Option
			if text == "" {
				text = question.Answer.Text
			}
			if question.Answer.Why != "" {
				text += "\nwhy: " + question.Answer.Why
			}
		}
	} else {
		var report relayrun.Report
		if run, step, question, err = relayrun.Answer(root, a.String("run"), a.String("question"),
			optionalString(a, "option"), optionalString(a, "text"), a.String("why"), a.String("by"), time.Time{}, &report); err != nil {
			return 0, err
		}
		sayFallback(ctx, &report)
		saySkipped(ctx, &report)
		sayOrphaned(ctx, &report)
		text = question.ID
	}
	return emitRun(ctx, jsonio.Object{{Key: "run", Value: run.ToDict()}, {Key: "step", Value: step.ToDict()},
		{Key: "question", Value: question.ToDict()}}, text)
}

func runRunEnd(ctx *Context) (int, error) {
	a := ctx.Args
	root, err := runRoot(a)
	if err != nil {
		return 0, err
	}
	var report relayrun.Report
	run, closed, err := relayrun.End(root, a.String("run"), a.String("outcome"), optionalString(a, "close_steps"),
		a.String("reason"), time.Time{}, &report)
	if err != nil {
		return 0, err
	}
	sayFallback(ctx, &report)
	saySkipped(ctx, &report)
	sayOrphaned(ctx, &report)
	var running []string
	for _, s := range run.UnfinishedSteps() { // --close-steps leaves none, so this names the steps a plain `end` left behind
		running = append(running, s.ID)
	}
	if len(running) > 0 {
		fmt.Fprintf(ctx.Stderr, "slicer: ended %s with running steps: %s\n", run.ID, strings.Join(running, ", "))
	}
	text := fmt.Sprintf("ended %s %s", run.ID, run.Outcome)
	if report.Absorbed > 0 {
		text += "; absorbed " + countOf(report.Absorbed, "event") + " from local ledgers"
	}
	if len(closed) > 0 {
		text += "; closed steps: " + strings.Join(closed, ", ")
	}
	return emitRun(ctx, jsonio.Object{{Key: "run", Value: run.ToDict()}, {Key: "closed_steps", Value: stringArray(closed)}}, text)
}

// stepLine is the step's line in the text list.
func stepLine(s *relayrun.Step, run *relayrun.Run) string {
	phase := s.Phase
	if s.WaitingOn != "" {
		phase = s.Phase + ":" + s.WaitingOn
	}
	if s.Waiting() && s.WaitingSince != "" { // how long the wait has run, as of now or the run's end
		phase += " " + relayrun.ElapsedText(s.WaitingSince, run.Clock(relayrun.Now()))
	}
	cells := []string{s.Role, s.Agent, s.Model, s.Reasoning, phase, s.Task}
	for i, c := range cells {
		if c == "" {
			cells[i] = "-"
		}
	}
	indent := "  "
	if s.Parent != "" {
		indent = "    "
	}
	line := indent + s.ID + "  " + strings.Join(cells, "  ")
	if s.Reason != "" {
		return line + "  reason: " + s.Reason
	}
	return line
}

// questionLine is the step's latest question under its line in the text list:
// its id, whether it is still open, its title, and the open count when several
// questions remain open.
func questionLine(s *relayrun.Step) string {
	q := s.Question()
	if q == nil {
		return ""
	}
	state, open := "answered", 0
	if !q.Answered {
		state = "open"
	}
	for _, other := range s.Questions {
		if !other.Answered {
			open++
		}
	}
	count := ""
	if open > 1 {
		count = fmt.Sprintf(" (%d open questions)", open)
	}
	return fmt.Sprintf("      question %s %s  %s%s", q.ID, state, q.Title, count)
}

func runRunList(ctx *Context) (int, error) {
	a := ctx.Args
	root, err := runRoot(a)
	if err != nil {
		return 0, err
	}
	runs, err := relayrun.ListRuns(root, time.Time{}, true, false)
	if err != nil {
		return 0, err
	}
	if a.Has("run") {
		want := a.String("run")
		var kept []*relayrun.Run
		for _, r := range runs {
			if r.ID == want {
				kept = append(kept, r)
			}
		}
		if runs = kept; len(runs) == 0 {
			paths := []string{relayrun.LedgerPath(root)}
			if _, shared := relayrun.CommonLedgerPath(root); shared {
				for _, checkout := range append([]string{root}, vcs.SiblingWorktrees(root)...) {
					paths = append(paths, relayrun.LegacyLedgerPath(checkout))
				}
			}
			return 0, &serr.SlicerError{Code: "unknown_run", Message: fmt.Sprintf(
				"unknown run %s; searched ledgers: %s. Use relay-run list to see the known runs.", pytext.Repr(want), strings.Join(paths, ", "))}
		}
	}
	if a.Bool("active") {
		var kept []*relayrun.Run
		for _, r := range runs {
			if r.State == "active" {
				kept = append(kept, r)
			}
		}
		runs = kept
	}
	var lines []string
	payload := jsonio.Array{}
	for _, run := range runs {
		payload = append(payload, run.ToDict())
		counts := run.Counts()
		var waiting []string
		if run.Waiting() {
			for _, s := range run.Steps {
				if s.Waiting() && !contains(waiting, s.WaitingOn) {
					waiting = append(waiting, s.WaitingOn)
				}
			}
			slices.Sort(waiting)
		}
		running := fmt.Sprintf("%d running", counts.Running)
		if counts.Waiting > 0 {
			running += fmt.Sprintf(", %d waiting", counts.Waiting)
		}
		head := run.ID + "  " + run.State
		if run.Outcome != "" {
			head += "  " + run.Outcome
		}
		if len(waiting) > 0 {
			head += "  waiting " + strings.Join(waiting, ",")
		}
		lines = append(lines, fmt.Sprintf("%s  items %s  wt %s  %s, %s, %s", head, strings.Join(run.Items, ","), run.Worktree,
			countOf(counts.Steps, "step"), running, countOf(counts.Subagents, "subagent")))
		for _, s := range run.Steps {
			lines = append(lines, stepLine(s, run))
			if q := questionLine(s); q != "" {
				lines = append(lines, q)
			}
		}
	}
	text := strings.Join(lines, "\n")
	if text == "" {
		text = "no relay runs"
	}
	return emitRun(ctx, jsonio.Object{{Key: "runs", Value: payload}}, text)
}

// secondsText is a length of time, or "-" when there is none to show.
func secondsText(seconds *int) string {
	if seconds == nil {
		return "-"
	}
	return relayrun.DurationText(*seconds)
}

var bareDate = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

// statsText is the short form of `relay-run stats`: a summary, a role table and
// where the rest is.
func statsText(s *relayrun.Stats) string {
	lines := []string{
		fmt.Sprintf("relay runs: %d (%d pass, %d fail, %d stopped, %d unended); %d measured",
			s.Total, s.Pass, s.Fail, s.Stopped, s.Unended, s.Measured),
		fmt.Sprintf("wall time: median %s, longest %s", secondsText(s.WallMedian), secondsText(s.WallMax)),
		fmt.Sprintf("fix rounds: %d (%d runs with any, %d with two or more)", s.FixTotal, s.FixRunsWithAny, s.FixRunsWithTwo),
		fmt.Sprintf("gates: %d rounds, %d FAIL; %d had a recorded verdict, %d counted by proxy",
			s.GateRounds, s.GateFails, s.GateWithVerdict, s.GateByProxy),
		fmt.Sprintf("owner wait: %d runs with a recorded wait, %s in all, median %s, longest %s",
			s.WaitRuns, relayrun.DurationText(s.WaitTotal), secondsText(s.WaitMedian), secondsText(s.WaitMax)),
	}
	if len(s.Roles) > 0 {
		table := [][4]string{{"role", "steps", "total", "median"}}
		for _, r := range s.Roles {
			table = append(table, [4]string{r.Role, fmt.Sprint(r.Steps), relayrun.DurationText(r.TotalSeconds), secondsText(r.MedianSeconds)})
		}
		var widths [4]int
		for _, row := range table {
			for i, cell := range row {
				widths[i] = max(widths[i], utf8.RuneCountInString(cell))
			}
		}
		for _, row := range table {
			var cells []string
			for i, cell := range row {
				pad := strings.Repeat(" ", widths[i]-utf8.RuneCountInString(cell))
				if i == 0 {
					cells = append(cells, cell+pad)
				} else {
					cells = append(cells, pad+cell)
				}
			}
			lines = append(lines, strings.TrimRight(strings.Join(cells, "  "), " "))
		}
	}
	return strings.Join(append(lines, "per run: --json"), "\n")
}

// runRunStats measures the ended runs. It reads the ledgers like list: no lock,
// no write.
func runRunStats(ctx *Context) (int, error) {
	a := ctx.Args
	var since *time.Time
	if a.Has("since") {
		text := a.String("since")
		if bareDate.MatchString(text) {
			text += "T00:00:00Z"
		}
		t, err := logTimestamp(text, "--since", "usage")
		if err != nil {
			return 0, err
		}
		t = t.Truncate(time.Second) // whole seconds, as the ledger's stamps are: the filter and the printed stamp then agree
		since = &t
	}
	root, err := runRoot(a)
	if err != nil {
		return 0, err
	}
	runs, err := relayrun.ListRuns(root, time.Time{}, true, false)
	if err != nil {
		return 0, err
	}
	stats := relayrun.ComputeStats(runs, since)
	return emitRun(ctx, stats.ToDict(), statsText(stats))
}
