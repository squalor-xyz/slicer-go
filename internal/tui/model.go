// Package tui is the terminal interface of `slicer tui`. It reads through
// internal/queries and writes through internal/ops, and is the only package
// that imports the Bubble Tea, Bubbles and Lip Gloss libraries.
package tui

import (
	"maps"
	"math"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/queries"
	"github.com/squalor-xyz/slicer-go/internal/relayrun"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

type mode int

const (
	normalMode mode = iota
	searchMode
	jumpMode
	moveMode
	noteMode
	filterMode
	sortMode
	helpMode
	offerView  // the offer to start the wizard on an empty roadmap
	wizardView // the wizard
	rolesView  // the relay role matrix and its recommendation
	requestView
	catalogView
	boardView // the relay board
)

// The detail pane shows one of these for an item; `i` cycles them in order.
const (
	detailsPane = iota
	depsPane
	historyPane
)

var paneTitles = []string{"Details", "Dependencies", "History"}

// Model is the Bubble Tea model of the roadmap view. Its state is the session
// only: no preference is saved.
type Model struct {
	root     string
	exec     func(*exec.Cmd, tea.ExecCallback) tea.Cmd
	siblings func(*store.State) (map[string][]queries.Sibling, []queries.SiblingOnly)
	now      func() time.Time
	after    func(time.Duration, tea.Msg) tea.Cmd // sends the message later

	st            *store.State
	width, height int
	palette       palette

	filters       filters
	preset        string // "" is the unfinished queue, else "in-work" or "review"
	sortField     string
	sortDesc      bool
	sortDraftDesc bool

	listing   []row
	elsewhere map[string][]queries.Sibling
	only      []queries.SiblingOnly
	selected  rowID
	scroll    int

	available  []entry
	lines      []panelLine // what the right pane shows
	entryAt    int
	detail     int
	historyAt  int
	focusRight bool

	mode       mode
	text       string // the open prompt's input
	noteAction string // "handoff", "reject" or "retract"
	retracting entry

	message, severity string

	savedQuery    string
	savedSelected rowID
	draft         filters
	choiceAt      int
	helpAt        int
	wizard        *wizard // the unfinished draft, nil when the wizard is closed

	marks     map[string]bool // the queue items a relay request takes
	overlay   []string        // the text of the open relay view
	overlayAt int
	asking    *rolesPrompt // the open yes/no question, nil when none is
	targets   []string     // the slices of the open relay request
	catalogAt int

	// The relay board: the runs as of the last load, the frames since it
	// opened, the frame of that load, the first line shown, which opening this
	// is, and why the last load failed ("" when it did not).
	runs                    []*relayrun.Run
	boardFrame, boardLoaded int
	boardAt, boardOpening   int
	boardError              string

	// Whether the render is stale, as of the last check. The check is a full
	// plan and compare, so it runs on open and after each action that can
	// write, never on navigation.
	renderStale, driftDue bool
}

// New returns the model for the project discovered from root.
func New(root string) (*Model, error) {
	st, err := store.Load(root)
	if err != nil {
		return nil, err
	}
	m := &Model{
		root:     st.Root,
		exec:     tea.ExecProcess,
		siblings: queries.SiblingWork,
		now:      relayrun.Now,
		after: func(d time.Duration, msg tea.Msg) tea.Cmd {
			return tea.Tick(d, func(time.Time) tea.Msg { return msg })
		},
		st: st,
		// Bubble Tea itself downsamples to what the terminal can show.
		palette:   newPalette(os.Getenv("NO_COLOR") != ""),
		filters:   initialFilters(st),
		sortField: "ranked",
		sortDesc:  true,
		driftDue:  true,
		marks:     map[string]bool{},
	}
	m.refresh()
	return m, nil
}

// Init starts no command: only the relay board changes without input.
func (m *Model) Init() tea.Cmd { return nil }

func (m *Model) kind() rowKind { return m.selected.kind }

// shown is the detail pane on screen: a prose block always shows its text.
func (m *Model) shown() int {
	if m.kind() == itemRow {
		return m.detail
	}
	return detailsPane
}

// paneWidth is the queue pane's width.
func (m *Model) paneWidth() int {
	if m.width == 0 {
		return narrowPane
	}
	return m.width/2 - 2
}

// refresh rebuilds everything the view draws from the state and the session.
func (m *Model) refresh() {
	vcs.ClearCache()
	if m.driftDue {
		m.renderStale, m.driftDue = renderDrifted(m.st), false
	}
	// One read of the sibling worktrees feeds the claim cells and the
	// sibling-only block.
	m.elsewhere, m.only = m.siblings(m.st)
	var items []*model.Item
	for n := range m.st.Index.Items {
		it := &m.st.Index.Items[n]
		if m.filters.matches(it, queries.DisplayedStatus(m.st.Config, it, m.elsewhere[it.ID])) {
			items = append(items, it)
		}
	}
	maps.DeleteFunc(m.marks, func(id string, _ bool) bool { return m.st.Index.Get(id) == nil })
	listing := itemRows(m.st, sortItems(m.st, items, m.sortField, m.sortDesc, m.elsewhere), m.elsewhere, m.marks, m.paneWidth())
	indent := numberWidth(len(listing)) + 2
	listing = append(listing, proseRows(m.st, indent)...)
	// Like `list`, the sibling-only block ignores the filters and comes last.
	listing = append(listing, siblingRows(m.only, indent)...)

	m.selectRow(reconcileSelection(m.listing, listing, m.selected))
	m.listing = listing
	m.available = nil
	if m.selected != (rowID{}) {
		m.available = entries(m.st, m.selected.target)
	}
	m.entryAt = max(0, min(m.entryAt, len(m.available)-1))
	if len(m.available) == 0 || m.shown() == depsPane {
		m.focusRight = false
	}
	m.fillPane()
}

func (m *Model) fillPane() {
	switch {
	case m.selected == (rowID{}):
		m.lines = nil
	case m.shown() == depsPane:
		m.lines = depsLines(m.st, m.selected.target)
	case m.shown() == historyPane:
		m.lines = historyLines(m.st, m.selected.target)
		_, _, visible := m.layout()
		m.historyAt = max(0, min(m.historyAt, len(m.lines)-visible))
	default:
		m.lines = detailLines(m.st, m.selected.target, m.elsewhere)
	}
}

func (m *Model) selectRow(id rowID) {
	if id != m.selected {
		m.entryAt, m.historyAt = 0, 0
	}
	m.selected = id
}

// notify shows res; an empty message clears the line.
func (m *Model) notify(res result) {
	if res.message == "" {
		res.severity = ""
	}
	m.message, m.severity = res.message, res.severity
}

func (m *Model) say(message string) { m.notify(info(message)) }

// accept shows what an action reported and opens the retract prompt when it
// asks for one.
func (m *Model) accept(res result) {
	// Conservative: results that write nothing also cost one plan and compare.
	m.driftDue = true
	if res.message != "" {
		m.notify(res)
	}
	if res.retract != nil {
		m.mode, m.text, m.noteAction, m.retracting = noteMode, "", "retract", *res.retract
	}
}

func (m *Model) feedback() string {
	prefix := map[string]string{severityInfo: "Info: ", severitySuccess: "OK: ", severityError: "Error: "}
	return prefix[m.severity] + m.message
}

func (m *Model) status() string {
	count := 0
	for _, r := range m.listing {
		if r.kind == itemRow {
			count++
		}
	}
	total, done := len(m.st.Index.Items), 0
	for _, it := range m.st.Index.Items {
		if it.Status == m.st.Config.DoneStatus {
			done++
		}
	}
	percent := 0
	if total > 0 {
		percent = int(math.RoundToEven(float64(done*100) / float64(total)))
	}
	out := strconv.Itoa(count) + "/" + strconv.Itoa(total) + " items  " + strconv.Itoa(percent) + "% done"
	if m.renderStale {
		out += "  render stale"
	}
	direction := "asc"
	if m.sortDesc {
		direction = "desc"
	}
	out += "  sort=" + sortLabel(m.sortField) + " " + direction + "  "
	if m.preset != "" {
		out += "view=" + m.preset + "  "
	}
	return out + m.filters.summary()
}

func sortLabel(name string) string {
	return sortFields[slices.IndexFunc(sortFields, func(f struct{ name, label string }) bool { return f.name == name })].label
}

// Update handles one message.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.refresh()
	case tea.KeyPressMsg:
		m.refresh()
		return m, m.press(msg)
	case tea.PasteMsg:
		m.paste(msg.Content)
	case boardTickMsg:
		return m, m.nextFrame(msg)
	case editedMsg:
		switch {
		case msg.request.kind == wizardEntry:
			m.wizardEdited(msg)
		case msg.err != nil:
			m.accept(failed(msg.err))
		default:
			m.accept(m.apply(msg.request, msg.body))
		}
		m.refresh()
	}
	return m, nil
}

// typed appends the printable characters of text to the open prompt; the move
// prompt takes digits only.
func (m *Model) typed(text string) {
	for _, r := range text {
		if unicode.IsPrint(r) && (m.mode != moveMode || r >= '0' && r <= '9') {
			m.text += string(r)
		}
	}
}

// paste fills the open prompt. Outside a prompt the text is never read: every
// prompt starts its own.
func (m *Model) paste(text string) {
	if m.mode == wizardView {
		// As for a key, a draft that is off screen takes no input.
		if m.width < minWidth || m.height < minHeight {
			return
		}
		m.wizard.input(text)
		return
	}
	if m.asking != nil {
		m.asking.input(text)
		return
	}
	m.typed(text)
	if m.mode == searchMode {
		m.filters.query = m.text
	}
	m.refresh()
}

func (m *Model) backspace() {
	if r := []rune(m.text); len(r) > 0 {
		m.text = string(r[:len(r)-1])
	}
}

// keyName names the pressed key. Some terminals send ^H for Backspace and LF
// for Enter; like Python, the prompts and pickers take both.
func keyName(msg tea.KeyPressMsg) string {
	switch k := msg.String(); k {
	case "ctrl+h":
		return "backspace"
	case "ctrl+j":
		return "enter"
	default:
		return k
	}
}

func (m *Model) press(msg tea.KeyPressMsg) tea.Cmd {
	k := keyName(msg)
	if k == "ctrl+c" {
		return tea.Quit
	}
	switch m.mode {
	case searchMode, jumpMode:
		m.prompt(msg)
	case moveMode:
		m.movePrompt(msg)
	case noteMode:
		m.notePrompt(msg)
	case filterMode:
		m.filterKey(k)
	case sortMode:
		m.sortKey(k)
	case helpMode:
		m.helpKey(k)
	case offerView:
		m.offerKey(k)
	case wizardView:
		return m.wizardKey(msg)
	case rolesView:
		m.rolesKey(msg)
	case requestView:
		m.requestKey(msg)
	case catalogView:
		m.catalogKey(k)
	case boardView:
		m.boardKey(k)
	default:
		return m.normalKey(msg)
	}
	return nil
}

func (m *Model) prompt(msg tea.KeyPressMsg) {
	switch keyName(msg) {
	case "esc":
		if m.mode == searchMode {
			m.filters.query = m.savedQuery
			m.selectRow(m.savedSelected)
		}
		m.mode = normalMode
		m.say("cancelled")
	case "enter":
		switch wanted := pytext.Strip(m.text); {
		case m.mode == jumpMode && wanted != "":
			m.jump(wanted)
		case m.mode == searchMode:
			m.say("search applied")
		default:
			m.say("cancelled")
		}
		m.mode = normalMode
	case "backspace":
		m.backspace()
	default:
		m.typed(msg.Text)
	}
	if m.mode == searchMode {
		m.filters.query = m.text
	}
	m.refresh()
}

// jump selects the item with that id, clearing the restrictions that hide it.
func (m *Model) jump(wanted string) {
	for n := range m.st.Index.Items {
		it := &m.st.Index.Items[n]
		if queries.Casefold(it.ID) != queries.Casefold(wanted) {
			continue
		}
		suffix := ""
		if !m.filters.matches(it, "") {
			m.filters, m.preset = noFilters(), ""
			suffix = "; search and filters cleared to reveal item"
		}
		m.selectRow(rowID{itemRow, it.ID})
		m.focusRight = false
		m.say("selected " + it.ID + suffix)
		return
	}
	m.notify(result{message: "unknown item ID: " + wanted, severity: severityError})
}

func (m *Model) movePrompt(msg tea.KeyPressMsg) {
	switch keyName(msg) {
	case "esc":
		m.mode = normalMode
		m.say("cancelled")
	case "enter":
		m.mode = normalMode
		switch {
		case m.text == "":
			m.say("cancelled")
		case m.selected == (rowID{}):
			m.notify(result{message: "no item selected", severity: severityError})
		default:
			m.accept(m.moveTo(m.selected.target, m.text))
		}
		m.refresh()
	case "backspace":
		m.backspace()
	default:
		m.typed(msg.Text)
	}
}

// notePrompt collects a note, then hands off, rejects or retracts. A handoff
// note is optional; the others cancel when it is empty.
func (m *Model) notePrompt(msg tea.KeyPressMsg) {
	switch keyName(msg) {
	case "esc":
		m.mode = normalMode
		m.say("cancelled")
	case "enter":
		m.mode = normalMode
		note := pytext.Strip(m.text)
		switch {
		case m.noteAction != "handoff" && note == "":
			m.say("cancelled")
		case m.noteAction == "retract":
			m.accept(m.noteWrite("retract", m.retracting.target, m.retracting.noteID, note))
		case m.selected == (rowID{}):
			m.notify(result{message: "no item selected", severity: severityError})
		default:
			m.accept(m.noteWrite(m.noteAction, m.selected.target, "", note))
		}
		m.refresh()
	case "backspace":
		m.backspace()
	default:
		m.typed(msg.Text)
	}
}

// sortKey picks a view order. Nothing is written to the queue.
func (m *Model) sortKey(k string) {
	switch k {
	case "esc":
		m.mode = normalMode
		m.say("sort unchanged")
	case "enter":
		m.sortField, m.sortDesc = sortFields[m.choiceAt].name, m.sortDraftDesc
		m.mode = normalMode
		direction := "ascending"
		if m.sortDesc {
			direction = "descending"
		}
		m.say("sorted by " + sortLabel(m.sortField) + ", " + direction)
	case "j", "down":
		m.choiceAt = min(m.choiceAt+1, len(sortFields)-1)
	case "k", "up":
		m.choiceAt = max(0, m.choiceAt-1)
	case "space":
		m.sortDraftDesc = !m.sortDraftDesc
	}
	m.refresh()
}

func (m *Model) filterKey(k string) {
	choices := filterChoices(m.st)
	switch k {
	case "esc":
		m.mode = normalMode
		m.say("filters unchanged")
	case "enter":
		m.filters, m.preset, m.mode = m.draft, "", normalMode
		m.say("filters applied")
	case "j", "down":
		m.choiceAt = min(m.choiceAt+1, len(choices)-1)
	case "k", "up":
		m.choiceAt = max(0, m.choiceAt-1)
	case "space":
		choice := choices[m.choiceAt]
		selected := m.draft.values[choice.group]
		switch {
		case choice.any:
			clear(selected)
		case selected[choice.value]:
			delete(selected, choice.value)
		default:
			selected[choice.value] = true
		}
	}
	m.refresh()
}

func (m *Model) helpKey(k string) {
	switch k {
	case "?", "esc":
		m.mode = normalMode
	case "j", "down":
		m.helpAt = min(m.helpAt+1, len(helpLines())-1)
	case "k", "up":
		m.helpAt = max(0, m.helpAt-1)
	}
}

// cycleView replaces only the status filter, so search and the other groups
// stay. A status role the project leaves empty is skipped.
func (m *Model) cycleView() {
	cfg := m.st.Config
	stops := []string{""}
	if len(cfg.InWork()) > 0 {
		stops = append(stops, "in-work")
	}
	if cfg.ReviewStatus != "" {
		stops = append(stops, "review")
	}
	if len(stops) == 1 {
		m.say("no in-work or review status is configured")
		return
	}
	m.preset = stops[(max(0, slices.Index(stops, m.preset))+1)%len(stops)]
	switch m.preset {
	case "":
		m.filters.values["status"] = unfinished(m.st)
		m.say("showing unfinished items")
		return
	case "in-work":
		m.filters.values["status"] = cfg.InWork()
	default:
		m.filters.values["status"] = map[string]bool{cfg.ReviewStatus: true}
	}
	m.say("view=" + m.preset)
}

// move steps the focused pane.
func (m *Model) move(delta int) {
	switch {
	case m.focusRight && m.shown() == historyPane:
		m.historyAt = max(0, m.historyAt+delta)
	case m.focusRight:
		m.entryAt = max(0, min(m.entryAt+delta, len(m.available)-1))
	default:
		var targets []rowID
		for _, r := range m.listing {
			if r.selectable() {
				targets = append(targets, r.rowID)
			}
		}
		if at := slices.Index(targets, m.selected); at >= 0 {
			m.selectRow(targets[max(0, min(at+delta, len(targets)-1))])
		}
	}
}

func (m *Model) normalKey(msg tea.KeyPressMsg) tea.Cmd {
	action := keyAction(msg)
	selected := m.selected != (rowID{})
	switch action {
	case "":
		return nil
	case "quit":
		return tea.Quit
	case "help":
		m.mode, m.helpAt = helpMode, 0
	case "wizard":
		m.openWizard()
	case "mark":
		m.toggleMark()
	case "request":
		m.openRequest()
	case "roles":
		m.openRoles()
	case "board":
		return m.openBoard()
	case "catalog":
		m.mode, m.catalogAt = catalogView, 0
		m.say("")
	case "search", "jump":
		m.mode, m.text = jumpMode, ""
		if action == "search" {
			m.mode, m.text = searchMode, m.filters.query
		}
		m.savedQuery, m.savedSelected = m.filters.query, m.selected
	case "filter":
		m.mode, m.draft, m.choiceAt = filterMode, m.filters.clone(), 0
	case "sort":
		m.mode, m.sortDraftDesc = sortMode, m.sortDesc
		m.choiceAt = slices.IndexFunc(sortFields, func(f struct{ name, label string }) bool { return f.name == m.sortField })
	case "view":
		m.cycleView()
	case "clear":
		m.filters, m.preset = noFilters(), ""
		m.say("search and filters cleared; showing all items")
	case "pane":
		focusable := m.shown() == historyPane || m.shown() == detailsPane && len(m.available) > 0
		m.focusRight = !m.focusRight && focusable
	case "detail":
		if m.kind() != itemRow {
			m.say(proseRefusal)
			break
		}
		m.detail = (m.detail + 1) % len(paneTitles)
		m.focusRight, m.historyAt = false, 0
		m.say(strings.ToLower(paneTitles[m.detail]) + " pane")
	case "up", "down":
		delta := 1
		if action == "up" {
			delta = -1
		}
		m.move(delta)
	case "reorder_up", "reorder_down", "reorder_top", "move_to":
		switch {
		case m.filters.active() || m.preset != "":
			m.say("reordering disabled while filtered; press c to clear search and filters")
		case !selected:
			m.say("no item selected")
		case m.kind() != itemRow:
			m.say(proseRefusal)
		case action == "move_to":
			m.mode, m.text = moveMode, ""
		default:
			m.accept(m.act(action, m.selected.target))
		}
	case "handoff", "reject":
		switch {
		case !selected:
			m.say("no item selected")
		case m.kind() != itemRow:
			m.say(proseRefusal)
		default:
			m.mode, m.text, m.noteAction = noteMode, "", action
		}
	default:
		if action == "edit" && m.shown() != detailsPane {
			m.say("the " + strings.ToLower(paneTitles[m.shown()]) + " pane is read-only; press i for details")
			break
		}
		if !selected && action != "add" && action != "render" {
			m.say("no item selected")
			break
		}
		res := m.act(action, m.selected.target)
		m.accept(res)
		m.refresh()
		if res.edit != nil {
			return m.openEditor(*res.edit)
		}
		return nil
	}
	m.refresh()
	return nil
}

// isDir reports whether path is a directory.
func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
