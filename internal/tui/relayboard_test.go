package tui

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/relayrun"
)

// boardNow is the clock of the board tests.
var boardNow = time.Date(2026, 10, 14, 12, 12, 4, 0, time.UTC)

// boardStep is a step that began at 12:10, two minutes and four seconds before
// boardNow.
func boardStep(id, role, phase string, change ...func(*relayrun.Step)) *relayrun.Step {
	s := &relayrun.Step{ID: id, Role: role, Agent: "Claude Code", Vendor: "Anthropic", Model: "sonnet",
		Reasoning: "high", Phase: phase, BegunAt: "2026-10-14T12:10:00Z", UpdatedAt: "2026-10-14T12:10:00Z"}
	for _, f := range change {
		f(s)
	}
	return s
}

func under(parent string) func(*relayrun.Step) {
	return func(s *relayrun.Step) { s.Parent = parent }
}

func doing(task string) func(*relayrun.Step) {
	return func(s *relayrun.Step) { s.Task = task }
}

func since(stamp string) func(*relayrun.Step) {
	return func(s *relayrun.Step) { s.BegunAt, s.UpdatedAt = stamp, stamp }
}

// boardRun is an active run of s283 that began at 12:00 and was last heard at
// 12:10.
func boardRun(steps ...*relayrun.Step) *relayrun.Run {
	return &relayrun.Run{ID: "run-1", Items: []string{"s283"}, Worktree: "s283", State: "active",
		BegunAt: "2026-10-14T12:00:00Z", UpdatedAt: "2026-10-14T12:10:00Z", Steps: steps}
}

func pipelineRun() *relayrun.Run {
	return boardRun(
		boardStep("1", "implementer", "done", since("2026-10-14T12:00:00Z")),
		boardStep("2", "reviewer", "start", doing("review the diff")),
	)
}

func endedRun(outcome string, steps ...*relayrun.Step) *relayrun.Run {
	r := boardRun(steps...)
	r.State, r.Outcome = "ended", outcome
	return r
}

func drawn(width int, runs ...*relayrun.Run) []boardLine {
	return boardLines(runs, 0, boardNow, width, nil, nil, "")
}

func boardTexts(lines []boardLine) []string {
	out := []string{}
	for _, l := range lines {
		out = append(out, l.text)
	}
	return out
}

func wantLines(t *testing.T, got []boardLine, want ...string) {
	t.Helper()
	if texts := boardTexts(got); !slices.Equal(texts, want) {
		t.Errorf("lines:\n%s\nwant:\n%s", strings.Join(texts, "\n"), strings.Join(want, "\n"))
	}
}

func boardRoles(lines []boardLine) []string {
	var out []string
	for _, l := range lines {
		out = append(out, l.role)
	}
	return out
}

// lineWith is the first line containing text, or the zero line.
func lineWith(lines []boardLine, text string) boardLine {
	for _, l := range lines {
		if strings.Contains(l.text, text) {
			return l
		}
	}
	return boardLine{}
}

// spanned is each span of a line as "painted text:role".
func spanned(l boardLine) []string {
	var out []string
	r := []rune(l.text)
	for _, s := range l.spans {
		out = append(out, string(r[min(s.start, len(r)):min(s.end, len(r))])+":"+s.role)
	}
	return out
}

func gapped(left, right string, width int) string {
	return left + strings.Repeat(" ", width-len([]rune(left))-len([]rune(right))) + right
}

func TestBoardLines_ActiveRun_DrawsPipelineAndRoleRows(t *testing.T) {
	got := drawn(100, pipelineRun())
	wantLines(t, got,
		"● s283  active  12m04s",
		"  last heard 2m04s ago",
		gapped("  implementer > [reviewer] > gate", "round 1", 100),
		"  [+] implementer  0s  Claude Code  Anthropic/sonnet high",
		"  [|] reviewer     2m04s  Claude Code  Anthropic/sonnet high",
		"        review the diff",
		"  [ ] gate         waiting",
	)
	if want := []string{"heading", "dim", "normal", "done", "started", "started", "dim"}; !slices.Equal(boardRoles(got), want) {
		t.Errorf("roles = %v, want %v", boardRoles(got), want)
	}
	pipeline := lineWith(got, "implementer > ")
	if want := []string{"implementer:done", "[reviewer]:started", "gate:dim"}; !slices.Equal(spanned(pipeline), want) {
		t.Errorf("spans = %v, want %v", spanned(pipeline), want)
	}
}

func TestBoardLines_Orchestrator_IsTheTreeRootWithGateFailures(t *testing.T) {
	run := boardRun(
		boardStep("1", "orchestrator", "start", since("2026-10-14T12:00:00Z")),
		boardStep("2", "implementer", "done", under("1")),
		boardStep("3", "gate", "fail", under("1"), doing("missing test")),
		boardStep("4", "implementer", "done", under("1")),
		boardStep("5", "gate", "start", under("1"), doing("gate again")),
		boardStep("6", "implementer", "done", under("4")),
	)
	got := drawn(100, run, boardRun(boardStep("1", "gate", "fail", doing("why"))))
	wantLines(t, got,
		"● s283  active  12m04s",
		"  last heard 2m04s ago  orchestrator sonnet/high",
		gapped("  implementer > reviewer > [gate]", "round 2", 100),
		"  └ orchestrator sonnet/high  [|]  12m04s",
		"    ├ [+] implementer  ×2  0s  1 subagent  Claude Code  Anthropic/sonnet high",
		"    ├ [ ] reviewer     waiting",
		"    └ [|] gate         ×2  2m04s  Claude Code  Anthropic/sonnet high",
		"          gate again",
		"          ✗ gate FAIL → implementer round 2: missing test",
		"",
		"● s283  active  12m04s",
		"  last heard 2m04s ago",
		"  implementer > reviewer > gate",
		"  [ ] implementer  waiting",
		"  [ ] reviewer     waiting",
		"  [!] gate         0s  Claude Code  Anthropic/sonnet high",
		"        ✗ gate FAIL → implementer round 1: why",
	)
	if got := lineWith(got, "gate FAIL").role; got != "error" {
		t.Errorf("fail line role = %q", got)
	}
	if len(got) != 17 {
		t.FailNow()
	}
	second := got[10:]
	if want := []string{"implementer:dim", "reviewer:dim", "gate:error"}; !slices.Equal(spanned(second[2]), want) {
		t.Errorf("spans = %v, want %v", spanned(second[2]), want)
	}
	if got := second[5].role; got != "error" {
		t.Errorf("failed row role = %q", got)
	}
}

func TestBoardLines_Markers_FollowTheTickAndTheWait(t *testing.T) {
	var frames []string
	for tick := range 5 {
		l := lineWith(boardLines([]*relayrun.Run{pipelineRun()}, tick, boardNow, 100, nil, nil, ""), "] reviewer ")
		frames = append(frames, l.text[:min(len(l.text), 5)])
	}
	if want := []string{"  [|]", "  [/]", "  [-]", `  [\]`, "  [|]"}; !slices.Equal(frames, want) {
		t.Errorf("frames = %q, want %q", frames, want)
	}

	waiting := func(on, from string) func(*relayrun.Step) {
		return func(s *relayrun.Step) { s.WaitingOn, s.WaitingSince = on, from }
	}
	run := boardRun(
		boardStep("1", "orchestrator", "wait", since("2026-10-14T12:00:00Z"), waiting("approval", "2026-10-14T10:42:04Z")),
		boardStep("2", "reviewer", "wait", under("1"), waiting("owner", "")),
	)
	for tick := range 3 {
		got := boardLines([]*relayrun.Run{run}, tick, boardNow, 100, nil, nil, "")
		for text, want := range map[string]string{
			"└ orchestrator": "  └ orchestrator sonnet/high  [?]  wait:approval  waited 1h30m  0s",
			"] reviewer ":    "    ├ [?] reviewer     wait:owner  0s  Claude Code  Anthropic/sonnet high",
		} {
			if l := lineWith(got, text); l.text != want || l.role != "parked" {
				t.Errorf("line = %q %q, want %q parked", l.text, l.role, want)
			}
		}
	}
}

func TestBoardLines_StaleRun_IsDimmedAndStopsCounting(t *testing.T) {
	run := pipelineRun()
	run.State = "stale"
	got := boardLines([]*relayrun.Run{run}, 3, boardNow, 100, nil, nil, "")
	wantLines(t, got,
		"~ s283  stale  10m00s",
		"  last heard 2m04s ago",
		gapped("  implementer > reviewer > gate", "round 1", 100),
		"  [+] implementer  0s  Claude Code  Anthropic/sonnet high",
		"  [~] reviewer     0s  Claude Code  Anthropic/sonnet high",
		"        review the diff",
		"  [ ] gate         waiting",
	)
	if want := []string{"dim", "error", "dim", "dim", "dim", "dim", "dim"}; !slices.Equal(boardRoles(got), want) {
		t.Errorf("roles = %v, want %v", boardRoles(got), want)
	}
	if spans := lineWith(got, "implementer > ").spans; len(spans) != 0 {
		t.Errorf("stale pipeline spans = %v", spans)
	}
}

func TestBoardLines_LastHeard_EscalatesNearStale(t *testing.T) {
	for _, c := range []struct {
		ago  time.Duration
		want string
	}{
		{relayrun.StaleAfter / 2, "dim"},
		{relayrun.StaleAfter/2 + time.Second, "started"},
	} {
		run := pipelineRun()
		run.UpdatedAt = relayrun.Stamp(boardNow.Add(-c.ago))
		if got := lineWith(drawn(100, run), "last heard").role; got != c.want {
			t.Errorf("%v ago: role = %q, want %q", c.ago, got, c.want)
		}
	}
}

func TestBoardLines_OtherRoles_ShareOneLineAndAnArchitectLeads(t *testing.T) {
	run := boardRun(
		boardStep("1", "architect", "done"),
		boardStep("2", "longpart", "start", since("2026-10-14T12:12:00Z")),
		boardStep("3", "p", "done", since("2026-10-14T12:12:00Z")),
	)
	got := drawn(100, run)
	wantLines(t, got,
		"● s283  active  12m04s",
		"  last heard 2m04s ago",
		"  architect > implementer > reviewer > gate",
		"  [+] architect    0s  Claude Code  Anthropic/sonnet high",
		"  [ ] implementer  waiting",
		"  [ ] reviewer     waiting",
		"  [ ] gate         waiting",
		"  other:  longpart [|] 4s  p [+] 0s",
	)
	if got := lineWith(drawn(20, run), "other:").text; got != "  other:" {
		t.Errorf("narrow other line = %q", got)
	}
}

func TestBoardLines_Header_ShowsTitleAndWorktree(t *testing.T) {
	run := boardRun(boardStep("1", "orchestrator", "start"))
	run.Worktree = "/work/s283-board/"
	titles := map[string]string{"s283": "Relay board nested lanes"}
	got := boardLines([]*relayrun.Run{run}, 0, boardNow, 100, titles, nil, "")
	if len(got) < 2 {
		t.Fatalf("lines = %v", boardTexts(got))
	}
	if want := "● s283  Relay board nested lanes  active  12m04s"; got[0].text != want {
		t.Errorf("header = %q, want %q", got[0].text, want)
	}
	if want := "  last heard 2m04s ago  orchestrator sonnet/high  wt s283-board"; got[1].text != want {
		t.Errorf("freshness = %q, want %q", got[1].text, want)
	}
	titles["s283"] = strings.Repeat("t", 80)
	cut := boardLines([]*relayrun.Run{run}, 0, boardNow, 40, titles, nil, "")
	if want := "● s283  " + strings.Repeat("t", 13) + "...  active  12m04s"; cut[0].text != want {
		t.Errorf("cut header = %q, want %q", cut[0].text, want)
	}
	run.Worktree = "S283"
	if got := drawn(100, run)[1].text; strings.Contains(got, "wt ") {
		t.Errorf("a worktree named for its item shows: %q", got)
	}
}

func TestBoardLines_Narrow_DropsWholeCellsFromTheRight(t *testing.T) {
	run := boardRun(boardStep("1", "reviewer", "start", func(s *relayrun.Step) {
		s.Agent, s.Vendor = "a-long-agent-name", ""
	}))
	if got, want := lineWith(drawn(100, run), "] reviewer ").text, "  [|] reviewer     2m04s  a-long-agent-name  sonnet high"; got != want {
		t.Errorf("row = %q, want %q", got, want)
	}
	// The model cell would fit, but must not show beside the dropped agent.
	if got, want := lineWith(drawn(40, run), "] reviewer ").text, "  [|] reviewer     2m04s"; got != want {
		t.Errorf("narrow row = %q, want %q", got, want)
	}
	cut := lineWith(drawn(20, pipelineRun()), "implementer > ")
	if cut.text != "  implementer > [rev" {
		t.Errorf("cut pipeline = %q", cut.text)
	}
	if want := []string{"implementer:done", "[rev:started", ":dim"}; !slices.Equal(spanned(cut), want) {
		t.Errorf("cut spans = %v, want %v", spanned(cut), want)
	}
	long := boardRun(
		boardStep("1", "orchestrator", "start"),
		boardStep("2", "implementer", "start", under("1"), doing(strings.Repeat("宽", 200))),
		boardStep("3", "gate", "fail", under("1"), doing(strings.Repeat("g", 200))),
	)
	long.Worktree = strings.Repeat("w", 120)
	ended := endedRun("pass")
	titles := map[string]string{"s283": strings.Repeat("U", 150)}
	for _, width := range []int{40, 79} {
		got := boardLines([]*relayrun.Run{long, ended}, 0, boardNow, width, titles, nil, "")
		for _, l := range got {
			if cellWidth(l.text) > width {
				t.Errorf("width %d: %q is %d cells", width, l.text, cellWidth(l.text))
			}
		}
		for _, needle := range []string{"gate FAIL", "last heard", "└ orchestrator", "宽...", "UUUU...  pass"} {
			if lineWith(got, needle).text == "" {
				t.Errorf("width %d: no line with %q:\n%s", width, needle, strings.Join(boardTexts(got), "\n"))
			}
		}
	}
}

func TestBoardLines_Ended_IsOneSummaryLine(t *testing.T) {
	steps := []*relayrun.Step{boardStep("1", "implementer", "done"), boardStep("2", "reviewer", "done")}
	draw := func(width int, run *relayrun.Run, statuses map[string]string) []boardLine {
		return boardLines([]*relayrun.Run{run}, 0, boardNow, width, nil, statuses, "Shipped")
	}
	const tail = "  10m00s  ended 2m04s ago  impl 1 · review 1 · gate 0"
	for _, c := range []struct{ outcome, label, text, span string }{
		{"pass", "Shipped", "✓ s283  pass · Shipped" + tail, "pass · Shipped:done"},
		{"pass", "Open", "○ s283  pass · Open" + tail, "pass · Open:done"},
		{"fail", "Shipped", "✗ s283  fail · Shipped" + tail, "fail · Shipped:error"},
		{"stopped", "Open", "~ s283  stopped · Open" + tail, ""},
	} {
		got := draw(100, endedRun(c.outcome, steps...), map[string]string{"s283": c.label})
		wantLines(t, got, c.text)
		if len(got) == 1 && (got[0].role != "dim" || strings.Join(spanned(got[0]), ",") != c.span) {
			t.Errorf("%s: role %q spans %q, want dim %q", c.outcome, got[0].role, spanned(got[0]), c.span)
		}
	}

	two := endedRun("pass")
	two.Items = []string{"s1", "s2"}
	wantLines(t, draw(100, two, map[string]string{"s1": "Shipped", "s2": "review"}),
		"○ s1, s2  pass · s1 Shipped, s2 review  10m00s  ended 2m04s ago  impl 0 · review 0 · gate 0")
	wantLines(t, draw(40, two, map[string]string{"s2": "Shipped"}), "○ s1, s2  pass · s2 Shipped  10m00s")
	// The elapsed cell would fit, but must not show without the outcome.
	narrow := draw(30, two, map[string]string{"s1": "review", "s2": "done"})
	wantLines(t, narrow, "○ s1, s2")
	if len(narrow) == 1 && len(narrow[0].spans) != 0 {
		t.Errorf("spans of a dropped outcome = %v", narrow[0].spans)
	}
}

func TestBoardLines_NoRuns_NamesRelayRun(t *testing.T) {
	wantLines(t, drawn(100),
		"Nothing running.",
		"An orchestrator records a relay with `slicer relay-run begin`",
		"and `relay-run step`; see docs/commands.md#relay-run-ledger.",
	)
	wantLines(t, drawn(10), "Nothing running.", "An orchest", "and `relay")
}

// boardModel is a model whose clock is the test's and whose timers are only
// recorded.
type boardModel struct {
	*Model
	clock  time.Time
	timers []tea.Msg
	waits  []time.Duration
}

func openBoardModel(t *testing.T, root string, width, height int) *boardModel {
	t.Helper()
	b := &boardModel{Model: openSized(t, root, width, height), clock: boardNow}
	b.now = func() time.Time { return b.clock }
	b.after = func(d time.Duration, msg tea.Msg) tea.Cmd {
		b.timers, b.waits = append(b.timers, msg), append(b.waits, d)
		return nil
	}
	return b
}

// tick delivers the latest timer.
func (b *boardModel) tick() { b.Update(b.timers[len(b.timers)-1]) }

// beginRun records a run on items with one running implementer.
func beginRun(t *testing.T, root string, at time.Time, items ...string) string {
	t.Helper()
	run, err := relayrun.Begin(root, items, nil, at, &relayrun.Report{})
	if err != nil {
		t.Fatal(err)
	}
	step := relayrun.StepArgs{Phase: "start", Role: "implementer", Agent: "Claude Code"}
	if _, _, err := relayrun.RecordStep(root, run.ID, step, at, &relayrun.Report{}); err != nil {
		t.Fatal(err)
	}
	return run.ID
}

func endRun(t *testing.T, root, id string, at time.Time, outcome string) {
	t.Helper()
	done := "done"
	if _, _, err := relayrun.End(root, id, outcome, &done, "", at, &relayrun.Report{}); err != nil {
		t.Fatal(err)
	}
}

const boardHeading = "Relay board: j/k or arrows scroll, b, q or Esc close"

func TestBoard_Open_ShowsTheLedgerRunsWithRoadmapTitles(t *testing.T) {
	root := newProject(t, "Search full title", "Done title")
	beginRun(t, root, boardNow.Add(-5*time.Minute), "S01")
	ended := beginRun(t, root, boardNow.Add(-4*time.Minute), "S02")
	endRun(t, root, ended, boardNow.Add(-3*time.Minute), "pass")
	b := openBoardModel(t, root, 110, 30)
	press(b.Model, "b")
	if got := heading(b.Model); got != boardHeading {
		t.Errorf("heading = %q", got)
	}
	wantScreen(t, b.Model,
		"● S01  Search full title  active  5m00s",
		"  last heard 5m00s ago",
		"  [|] implementer  5m00s  Claude Code",
		"○ S02  Done title  pass · ",
		"ended 3m00s ago",
		"2/2 items",
	)
	wantNoScreen(t, b.Model, "Tab panes", "> Queue")
}

func TestBoard_Keys_ScrollCloseAndStayReadOnly(t *testing.T) {
	root := newProject(t, "First", "Second")
	for range 3 {
		beginRun(t, root, boardNow.Add(-time.Minute), "S01")
	}
	b := openBoardModel(t, root, 100, 10)
	for _, closer := range []string{"b", "q", "esc"} {
		press(b.Model, "b")
		wantScreen(t, b.Model, boardHeading)
		if msg := press(b.Model, closer); msg != nil {
			t.Errorf("%s returned %v", closer, msg)
		}
		wantScreen(t, b.Model, "> Queue")
	}

	press(b.Model, "b")
	before := files(t, root)
	press(b.Model, "s", "d", "h", "x", "l", "p", "u", "n", "r", "a", "e", "w", "J", "K", "T", "M", "f", "v", "o", "/", "m", "Q", "C", "R", "?")
	wantScreen(t, b.Model, boardHeading)
	wantUnchanged(t, root, before)

	first := func() string { return lines(b.Model)[1] }
	all := boardTexts(boardLines(b.runs, 0, boardNow, 99, map[string]string{"S01": "First"}, nil, ""))
	if first() != all[0] {
		t.Errorf("first line = %q, want %q", first(), all[0])
	}
	press(b.Model, "j", "down", "k")
	if first() != all[1] {
		t.Errorf("after j down k: %q, want %q", first(), all[1])
	}
	press(b.Model, "up", "up", "up")
	if first() != all[0] {
		t.Errorf("after k at the top: %q", first())
	}
	for range 40 {
		press(b.Model, "j")
		b.View()
	}
	visible := 10 - 3
	if got := lines(b.Model)[visible]; got != all[len(all)-1] {
		t.Errorf("last line = %q, want %q", got, all[len(all)-1])
	}
	press(b.Model, "k")
	if got := lines(b.Model)[visible]; got != all[len(all)-2] {
		t.Errorf("one k from the end: %q, want %q", got, all[len(all)-2])
	}
}

func TestBoard_Ticks_AnimateAndReloadEveryTwoSeconds(t *testing.T) {
	root := newProject(t, "First", "Second")
	beginRun(t, root, boardNow, "S01")
	b := openBoardModel(t, root, 100, 30)
	press(b.Model, "j", "b")
	if len(b.waits) != 1 || b.waits[0] != 250*time.Millisecond {
		t.Fatalf("timers after opening = %v", b.waits)
	}
	beginRun(t, root, boardNow, "S02")
	for n := 1; n < 8; n++ {
		b.tick()
		wantScreen(t, b.Model, "["+string(`|/-\`[n%4])+"] implementer")
		wantNoScreen(t, b.Model, "S02")
	}
	b.clock = boardNow.Add(time.Minute)
	b.tick()
	wantScreen(t, b.Model, "S02", "last heard 1m00s ago")
	if len(b.timers) != 9 {
		t.Errorf("timers = %d, want one per tick and one to start", len(b.timers))
	}

	// Closing ends the timer, and a late one from the closed board starts none.
	press(b.Model, "esc")
	late := len(b.timers)
	b.tick()
	if len(b.timers) != late {
		t.Errorf("a tick outside the board scheduled another")
	}
	press(b.Model, "b")
	opened := len(b.timers)
	b.Update(b.timers[late-1])
	if len(b.timers) != opened {
		t.Errorf("the earlier opening's timer is still running")
	}
	wantScreen(t, b.Model, "[|] implementer")
}

func TestBoard_CorruptLedger_KeepsTheLastFrame(t *testing.T) {
	root := newProject(t, "First")
	beginRun(t, root, boardNow, "S01")
	ledger := relayrun.LedgerPath(root)
	sound := read(t, ledger)
	b := openBoardModel(t, root, 200, 30)
	press(b.Model, "b")
	write := func(data string) {
		if err := os.WriteFile(ledger, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		for range 8 {
			b.tick()
		}
	}
	write(sound + "garbage\n")
	// The error names the ledger under the resolved root (/private/var on
	// macOS, long names on Windows).
	wantScreen(t, b.Model, "● S01", "Error: relay ledger: "+relayrun.LedgerPath(b.st.Root)+":3: not valid JSON")
	write(sound)
	wantNoScreen(t, b.Model, "relay ledger")
	wantScreen(t, b.Model, "● S01")

	// A reopened board never shows the frame of the one before it.
	if err := os.WriteFile(ledger, []byte("garbage\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	press(b.Model, "b", "b")
	wantScreen(t, b.Model, "Nothing running.", "Error: relay ledger: ")
	wantNoScreen(t, b.Model, "● S01")
	press(b.Model, "q")
	wantNoScreen(t, b.Model, "relay ledger")
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestBoard_EndedRuns_StayForAnHourNewestFirst(t *testing.T) {
	root := newProject(t, "First", "Second", "Third", "Fourth")
	for item, ago := range map[string]time.Duration{"S01": time.Hour, "S02": time.Hour + time.Second, "S03": time.Minute} {
		id := beginRun(t, root, boardNow.Add(-2*time.Hour), item)
		endRun(t, root, id, boardNow.Add(-ago), "pass")
	}
	beginRun(t, root, boardNow, "S04")
	b := openBoardModel(t, root, 110, 30)
	press(b.Model, "b")
	var shown []string
	for _, l := range lines(b.Model)[1:] {
		for _, id := range []string{"S01", "S02", "S03", "S04"} {
			if strings.Contains(l, id+"  ") {
				shown = append(shown, id)
			}
		}
	}
	if want := []string{"S04", "S03", "S01"}; !slices.Equal(shown, want) {
		t.Errorf("runs = %v, want %v:\n%s", shown, want, screen(b.Model))
	}
}

func TestBoard_Draw_PaintsSpansAndTheConfiguredDoneStatus(t *testing.T) {
	root := newProject(t, "First")
	id := beginRun(t, root, boardNow.Add(-time.Minute), "S01")
	b := openBoardModel(t, root, 100, 30)
	press(b.Model, "b")
	painted := func(text string) string {
		c := newCanvas(b.width, b.height)
		b.draw(c)
		for _, row := range c.rows {
			var line []rune
			var roles []string
			for _, cl := range row {
				if cl.text == "" {
					cl.text = " "
				}
				line = append(line, []rune(cl.text)[0])
				roles = append(roles, cl.paint.role)
			}
			if at := strings.Index(string(line), text); at >= 0 {
				return roles[len([]rune(string(line)[:at]))]
			}
		}
		return "absent"
	}
	for text, want := range map[string]string{"[implementer]": "started", "reviewer > ": "dim", " > reviewer": "normal", "round 1": "normal"} {
		if got := painted(text); got != want {
			t.Errorf("%q painted %q, want %q", text, got, want)
		}
	}

	press(b.Model, "q")
	endRun(t, root, id, boardNow, "pass")
	promote(t, root, "S01")
	if _, err := ops.Done(load(t, root), []string{"S01"}, "Ada Lovelace", ""); err != nil {
		t.Fatal(err)
	}
	press(b.Model, "r", "b")
	cfg := load(t, root).Config
	wantScreen(t, b.Model, "✓ S01  First  pass · "+cfg.StatusLabel(cfg.DoneStatus))
}
