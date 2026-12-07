package tui

// The relay board: the live slice-relay runs of the relay run ledger.
// boardLines is pure; the spinner frame comes from tick and the elapsed times
// from now.

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/squalor-xyz/slicer-go/internal/relayrun"
	"github.com/squalor-xyz/slicer-go/internal/roles"
)

const (
	boardInterval = 250 * time.Millisecond
	// Runs are re-read every this many ticks (2 s): reading them runs git, and
	// the spinner needs a frame four times a second, not fresh data.
	boardRefreshTicks = 8
	// A run that ended no longer than this ago stays as one summary line.
	boardRecentEnded = time.Hour
	boardRoleWidth   = 11
	spinner          = `|/-\`
)

// boardPipeline is the relay's stages. An architect leads them when a run has
// one; the orchestrator is their parent, drawn above them.
var boardPipeline = slices.DeleteFunc(slices.Clone(roles.Names), func(name string) bool {
	return name == "architect" || name == "orchestrator"
})

// boardTickMsg is one frame of the board opened as number opening.
type boardTickMsg struct{ opening int }

// boardSpan paints the cells [start, end) of a line in its own role.
type boardSpan struct {
	start, end int
	role       string
}

type boardLine struct {
	text, role string
	spans      []boardSpan
}

// openBoard shows the board and starts its timer.
func (m *Model) openBoard() tea.Cmd {
	m.mode, m.boardFrame, m.boardAt = boardView, 0, 0
	m.boardOpening++
	m.runs = nil // never a frame of an earlier opening
	m.loadBoard()
	return m.after(boardInterval, boardTickMsg{m.boardOpening})
}

// nextFrame animates the open board. A timer of a closed board starts no other.
func (m *Model) nextFrame(msg boardTickMsg) tea.Cmd {
	if m.mode != boardView || msg.opening != m.boardOpening {
		return nil
	}
	m.boardFrame++
	if m.boardFrame-m.boardLoaded >= boardRefreshTicks {
		m.loadBoard()
	}
	return m.after(boardInterval, msg)
}

// loadBoard reads the runs. A ledger that cannot be read keeps the last ones.
func (m *Model) loadBoard() {
	m.boardLoaded = m.boardFrame
	now := m.now()
	runs, err := relayrun.ListRuns(m.st.Root, now, true, false)
	if err != nil {
		m.boardError, _, _ = strings.Cut(err.Error(), "\n")
		return
	}
	m.boardError = ""
	var live, recent []*relayrun.Run
	for _, run := range runs {
		updated, _ := relayrun.ParseStamp(run.UpdatedAt)
		switch {
		case run.State != "ended":
			live = append(live, run)
		case now.Sub(updated) <= boardRecentEnded:
			recent = append(recent, run)
		}
	}
	slices.SortStableFunc(recent, func(a, b *relayrun.Run) int {
		return cmp.Or(cmp.Compare(b.UpdatedAt, a.UpdatedAt), cmp.Compare(b.ID, a.ID))
	})
	m.runs = append(live, recent...)
}

func (m *Model) boardKey(k string) {
	switch k {
	case "b", "q", "esc":
		m.mode = normalMode
	case "j", "down":
		m.boardAt++
	case "k", "up":
		m.boardAt = max(0, m.boardAt-1)
	}
}

func (m *Model) drawBoard(c *canvas, visible int) {
	c.put(0, 0, "Relay board: j/k or arrows scroll, b, q or Esc close", role("heading"), wholeLine)
	cfg := m.st.Config
	titles, statuses := map[string]string{}, map[string]string{}
	for _, it := range m.st.Index.Items {
		titles[it.ID], statuses[it.ID] = it.Title, cfg.StatusLabel(it.Status)
	}
	lines := boardLines(m.runs, m.boardFrame, m.now(), m.width-1, titles, statuses, cfg.StatusLabel(cfg.DoneStatus))
	m.boardAt = max(0, min(m.boardAt, len(lines)-visible))
	for n := 0; n < visible && m.boardAt+n < len(lines); n++ {
		line := lines[m.boardAt+n]
		c.put(n+1, 0, line.text, role(line.role), wholeLine)
		for _, s := range line.spans {
			c.repaint(n+1, s.start, s.end, role(s.role))
		}
	}
}

// repaint gives the written cells [start, end) of row y another paint.
func (c *canvas) repaint(y, start, end int, p paint) {
	for x := start; x < min(end, len(c.rows[y])); x++ {
		if c.rows[y][x].written {
			c.rows[y][x].paint = p
		}
	}
}

// place joins cells with two spaces in at most width cells. The first is
// clipped; the first later one that does not fit drops every one after it, so a
// lower-priority cell never shows beside a dropped higher-priority one. starts
// has the start cell of each cell that stayed, by its index.
func place(cells []string, width int) (text string, starts map[int]int) {
	text, starts = clipped(cells[0], width), map[int]int{0: 0}
	for at, cell := range cells[1:] {
		if cell == "" {
			continue
		}
		if cellWidth(text+"  "+cell) > width {
			break
		}
		starts[at+1] = cellWidth(text) + 2
		text += "  " + cell
	}
	return strings.TrimRight(text, " "), starts
}

func fit(width int, cells ...string) string {
	text, _ := place(cells, width)
	return text
}

func ellipsis(text string, width int) string {
	if cellWidth(text) <= width {
		return text
	}
	return clipped(text, max(0, width-3)) + "..."
}

// marker is a step's one-character cue and its role as of this frame.
func marker(step *relayrun.Step, run *relayrun.Run, tick int) (string, string) {
	switch {
	case step.Phase == "done":
		return "+", "done"
	case step.Phase == "fail":
		return "!", "error"
	case run.State != "active":
		return "~", "dim" // started, but nothing is running it
	case step.Waiting(): // a spinner would say it works
		return "?", "parked"
	}
	return spinner[tick%len(spinner) : tick%len(spinner)+1], "started"
}

// lane is each role's steps in the run's lane, oldest first, with the roles in
// order of their latest step. A step another role spawned is that role's
// subagent, counted on its row.
func lane(run *relayrun.Run) (order []string, steps map[string][]*relayrun.Step) {
	steps = map[string][]*relayrun.Step{}
	for _, s := range run.Steps {
		if !run.InLane(s) {
			continue
		}
		order = append(slices.DeleteFunc(order, func(name string) bool { return name == s.Role }), s.Role)
		steps[s.Role] = append(steps[s.Role], s)
	}
	return order, steps
}

func latest(steps []*relayrun.Step) *relayrun.Step { return steps[len(steps)-1] }

func elapsedBetween(start, end string) string {
	at, _ := relayrun.ParseStamp(end)
	return relayrun.ElapsedText(start, at)
}

func stepElapsed(step *relayrun.Step, run *relayrun.Run, now time.Time) string {
	if step.Phase == "start" && run.State == "active" {
		return relayrun.ElapsedText(step.BegunAt, now)
	}
	return elapsedBetween(step.BegunAt, step.UpdatedAt)
}

func waitingCells(step *relayrun.Step, now time.Time) []string {
	if !step.Waiting() {
		return nil
	}
	cells := []string{"wait:" + step.WaitingOn}
	if step.WaitingSince != "" {
		cells = append(cells, "waited "+relayrun.ElapsedText(step.WaitingSince, now))
	}
	return cells
}

func joinSet(separator string, parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), separator)
}

func orchestratorName(step *relayrun.Step) string {
	return strings.TrimRight("orchestrator "+joinSet("/", step.Model, step.Reasoning), " ")
}

// titleCell is the first item's title, cut to the room beside head and as many
// tail cells as leave it a few cells. The first two tail cells always keep
// their room.
func titleCell(head string, run *relayrun.Run, titles map[string]string, tail []string, width int) string {
	if len(run.Items) == 0 || titles[run.Items[0]] == "" {
		return ""
	}
	for kept := len(tail); kept >= min(2, len(tail)); kept-- {
		room := width - cellWidth(head) - 2
		for _, cell := range tail[:kept] {
			room -= cellWidth(cell) + 2
		}
		if room >= 8 {
			return ellipsis(titles[run.Items[0]], room)
		}
	}
	return ""
}

func laneHeader(run *relayrun.Run, steps map[string][]*relayrun.Step, titles map[string]string, now time.Time, width int) []boardLine {
	live := run.State == "active"
	items := strings.Join(run.Items, ", ")
	head, headRole, elapsed := "~ "+items, "dim", elapsedBetween(run.BegunAt, run.UpdatedAt)
	if live {
		head, headRole, elapsed = "● "+items, "heading", relayrun.ElapsedText(run.BegunAt, now)
	}
	tail := []string{run.State, elapsed}
	title := titleCell(head, run, titles, tail, width)

	// The freshness comes first: on a narrow screen it is the cell to keep.
	cells := []string{"  last heard " + relayrun.ElapsedText(run.UpdatedAt, now) + " ago"}
	if orchestrator := steps["orchestrator"]; orchestrator != nil {
		cells = append(cells, orchestratorName(latest(orchestrator)))
	}
	worktree := strings.TrimRight(run.Worktree, "/")
	worktree = worktree[strings.LastIndex(worktree, "/")+1:]
	if worktree != "" && !strings.EqualFold(worktree, items) {
		cells = append(cells, "wt "+worktree)
	}
	updated, _ := relayrun.ParseStamp(run.UpdatedAt)
	heardRole := "dim"
	switch {
	case run.State == "stale":
		heardRole = "error"
	case live && now.Sub(updated) > relayrun.StaleAfter/2:
		heardRole = "started"
	}
	return []boardLine{
		{text: fit(width, append([]string{head, title}, tail...)...), role: headRole},
		{text: fit(width, cells...), role: heardRole},
	}
}

func endedSummary(run *relayrun.Run, steps map[string][]*relayrun.Step, titles map[string]string, now time.Time, width int, statuses map[string]string, doneLabel string) boardLine {
	complete := len(run.Items) > 0
	var labels []string
	for _, id := range run.Items {
		label, known := statuses[id]
		complete = complete && known && label == doneLabel
		switch {
		case !known:
		case len(run.Items) > 1:
			// Each label carries its item's id, to say which is whose.
			labels = append(labels, id+" "+label)
		default:
			labels = append(labels, label)
		}
	}
	glyph, outcomeRole := "~", ""
	switch run.Outcome {
	case "pass":
		glyph, outcomeRole = "○", "done"
		if complete {
			glyph = "✓"
		}
	case "fail":
		glyph, outcomeRole = "✗", "error"
	}
	head := glyph + " " + strings.Join(run.Items, ", ")
	outcome := joinSet(" · ", run.Outcome, strings.Join(labels, ", "))
	tail := []string{
		outcome,
		elapsedBetween(run.BegunAt, run.UpdatedAt),
		"ended " + relayrun.ElapsedText(run.UpdatedAt, now) + " ago",
		"impl " + strconv.Itoa(len(steps["implementer"])) +
			" · review " + strconv.Itoa(len(steps["reviewer"])) +
			" · gate " + strconv.Itoa(len(steps["gate"])),
	}
	text, starts := place(append([]string{head, titleCell(head, run, titles, tail, width)}, tail...), width)
	line := boardLine{text: text, role: "dim"}
	// The outcome follows the head and the title.
	if start, kept := starts[2]; kept && outcomeRole != "" {
		line.spans = []boardSpan{{start, start + cellWidth(outcome), outcomeRole}}
	}
	return line
}

// gateFailLines is a line per failed gate: the round it sent the work back to,
// and why.
func gateFailLines(run *relayrun.Run, indent string, width int) []boardLine {
	rounds := 0
	var out []boardLine
	for _, s := range run.Steps {
		switch {
		case !run.InLane(s):
		case s.Role == "implementer":
			rounds++
		case s.Role == "gate" && s.Phase == "fail":
			text := indent + "✗ gate FAIL → implementer round " + strconv.Itoa(rounds+1)
			if s.Task != "" {
				text += ": " + s.Task
			}
			out = append(out, boardLine{text: ellipsis(text, width), role: "error"})
		}
	}
	return out
}

// activeLane is a run that has not ended: its header, the pipeline with its
// round, and a row per role, under the orchestrator when there is one.
func activeLane(run *relayrun.Run, order []string, steps map[string][]*relayrun.Step, tick int, now time.Time, width int, titles map[string]string) []boardLine {
	live := run.State == "active"
	plain := "dim"
	if live {
		plain = "normal"
	}
	// A live run colors a step by its state; a stale one stays dim throughout.
	stateRole := func(name string) string {
		if live {
			return name
		}
		return "dim"
	}
	out := laneHeader(run, steps, titles, now, width)

	names := boardPipeline
	if steps["architect"] != nil {
		names = append([]string{"architect"}, names...)
	}
	var parts []string
	var spans []boardSpan
	start := 2 // the indent before the first role
	for _, name := range names {
		part, painted := name, "dim"
		if s := steps[name]; s != nil {
			if live && latest(s).Phase == "start" {
				part = "[" + name + "]"
			}
			_, painted = marker(latest(s), run, tick)
		}
		if live {
			spans = append(spans, boardSpan{start, start + cellWidth(part), painted})
		}
		parts = append(parts, part)
		start += cellWidth(part) + 3 // " > "
	}
	pipeline := "  " + strings.Join(parts, " > ")
	text := fit(width, pipeline)
	if n := len(steps["implementer"]); n > 0 {
		rounds := "round " + strconv.Itoa(n)
		if gap := width - cellWidth(pipeline) - cellWidth(rounds); gap >= 2 {
			text = pipeline + strings.Repeat(" ", gap) + rounds
		}
	}
	out = append(out, boardLine{text, plain, spans})

	orchestrator := steps["orchestrator"]
	if orchestrator != nil {
		s := latest(orchestrator)
		cue, painted := marker(s, run, tick)
		cells := append([]string{"  └ " + orchestratorName(s), "[" + cue + "]"}, waitingCells(s, now)...)
		out = append(out, boardLine{text: fit(width, append(cells, stepElapsed(s, run, now))...), role: stateRole(painted)})
	}
	for at, name := range names {
		// A row under the orchestrator hangs on a tree; a flat run is indented.
		prefix, below := "  ", "        "
		switch {
		case orchestrator == nil:
		case at == len(names)-1:
			prefix, below = "    └ ", "          "
		default:
			prefix, below = "    ├ ", "    │     "
		}
		if steps[name] == nil {
			out = append(out, boardLine{text: fit(width, prefix+"[ ] "+padRight(name, boardRoleWidth)+"  waiting"), role: "dim"})
			continue
		}
		s := latest(steps[name])
		cue, painted := marker(s, run, tick)
		painted = stateRole(painted)
		subagents := 0
		for _, other := range run.Steps {
			if other.Parent == s.ID {
				subagents++
			}
		}
		cells := append([]string{prefix + "[" + cue + "] " + padRight(name, boardRoleWidth)}, waitingCells(s, now)...)
		if n := len(steps[name]); n > 1 {
			cells = append(cells, "×"+strconv.Itoa(n))
		}
		cells = append(cells, stepElapsed(s, run, now))
		switch {
		case subagents == 1:
			cells = append(cells, "1 subagent")
		case subagents > 1:
			cells = append(cells, strconv.Itoa(subagents)+" subagents")
		}
		cells = append(cells, s.Agent, strings.TrimSpace(joinSet("/", s.Vendor, s.Model)+" "+s.Reasoning))
		out = append(out, boardLine{text: fit(width, cells...), role: painted})
		// A failed gate's task is on its FAIL line.
		if s.Task != "" && !(name == "gate" && s.Phase == "fail") {
			out = append(out, boardLine{text: ellipsis(below+s.Task, width), role: painted})
		}
		if name == "gate" {
			out = append(out, gateFailLines(run, below, width)...)
		}
	}

	others := []string{"  other:"}
	for _, name := range order {
		if name != "orchestrator" && !slices.Contains(names, name) {
			s := latest(steps[name])
			cue, _ := marker(s, run, tick)
			others = append(others, s.Role+" ["+cue+"] "+stepElapsed(s, run, now))
		}
	}
	if len(others) > 1 {
		out = append(out, boardLine{text: fit(width, others...), role: plain})
	}
	return out
}

// boardLines is a lane per live run and a summary line per ended one, in width
// cells. titles and statuses are by item id; doneLabel is the done status's
// label.
func boardLines(runs []*relayrun.Run, tick int, now time.Time, width int, titles, statuses map[string]string, doneLabel string) []boardLine {
	if len(runs) == 0 {
		return []boardLine{
			{text: "Nothing running.", role: "info"},
			{text: clipped("An orchestrator records a relay with `slicer relay-run begin`", width), role: "dim"},
			{text: clipped("and `relay-run step`; see docs/commands.md#relay-run-ledger.", width), role: "dim"},
		}
	}
	var out []boardLine
	for _, run := range runs {
		if len(out) > 0 {
			out = append(out, boardLine{})
		}
		order, steps := lane(run)
		if run.State == "ended" {
			out = append(out, endedSummary(run, steps, titles, now, width, statuses, doneLabel))
			continue
		}
		out = append(out, activeLane(run, order, steps, tick, now, width, titles)...)
	}
	return out
}
