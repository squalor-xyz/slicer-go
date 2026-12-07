package tui

// Drawing: one bounded surface that every view puts its text on.

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// paint is how a cell is drawn: a role, or the selection of a focused or
// unfocused pane.
type paint struct {
	role              string
	selected, focused bool
}

func role(name string) paint { return paint{role: name} }

// selectable is name's paint, or the selection's when selected.
func selectable(name string, selected, focused bool) paint {
	if selected {
		return paint{selected: true, focused: focused}
	}
	return role(name)
}

type cell struct {
	text    string // "" in the second cell of a wide character
	paint   paint
	written bool
}

type canvas struct {
	width int
	rows  [][]cell
}

func newCanvas(width, height int) *canvas {
	c := &canvas{width: width, rows: make([][]cell, max(0, height))}
	for y := range c.rows {
		c.rows[y] = make([]cell, max(0, width))
	}
	return c
}

// put writes text at (y, x) in at most limit cells, and never in the last
// column.
func (c *canvas) put(y, x int, text string, p paint, limit int) {
	room := min(c.width-x-1, limit)
	if y < 0 || y >= len(c.rows) || x < 0 || room <= 0 {
		return
	}
	line, at := c.rows[y], x
	for _, r := range clipped(text, room) {
		switch size := runeCells(r); size {
		case 0:
			// A combining mark joins the character before it.
			before := at - 1
			for before > x && line[before].text == "" {
				before--
			}
			line[before].text += string(r)
		default:
			line[at] = cell{string(r), p, true}
			for i := 1; i < size; i++ {
				line[at+i] = cell{"", p, true}
			}
			at += size
		}
	}
}

func (c *canvas) render(colors palette) string {
	out := make([]string, len(c.rows))
	for y, line := range c.rows {
		end := len(line)
		for end > 0 && !line[end-1].written {
			end--
		}
		var b, run strings.Builder
		var current paint
		flush := func() {
			switch {
			case current.selected:
				b.WriteString(colors.selection(current.focused, run.String()))
			default:
				b.WriteString(colors.render(current.role, run.String()))
			}
			run.Reset()
		}
		for _, cl := range line[:end] {
			if !cl.written {
				cl = cell{text: " "}
			}
			if cl.paint != current {
				flush()
				current = cl.paint
			}
			run.WriteString(cl.text)
		}
		flush()
		out[y] = b.String()
	}
	return strings.Join(out, "\n")
}

// layout is the rows of the shortcuts, the status line's row, and the rows
// above it that the view's body has. Status and feedback keep their own rows
// above the shortcuts, which only the normal view shows.
func (m *Model) layout() (hints []string, statusY, visible int) {
	if m.mode == normalMode {
		hints = shortcutLines(m.width)
	}
	statusY = m.height - 2 - len(hints)
	return hints, statusY, max(0, statusY-1)
}

// View draws the screen.
func (m *Model) View() tea.View {
	c := newCanvas(m.width, m.height)
	m.draw(c)
	view := tea.NewView(c.render(m.palette))
	view.AltScreen = true
	return view
}

const wholeLine = 1 << 30

func (m *Model) draw(c *canvas) {
	if m.width < minWidth || m.height < minHeight {
		c.put(0, 0, fmt.Sprintf("Resize to at least %dx%d", minWidth, minHeight), role("heading"), wholeLine)
		c.put(1, 0, "Session preserved; q quits from the normal view.", role("normal"), wholeLine)
		return
	}
	// The wizard and its offer take the whole screen, with no status line.
	switch m.mode {
	case offerView:
		m.drawOffer(c)
		return
	case wizardView:
		m.drawWizard(c)
		return
	}
	hints, statusY, visible := m.layout()
	switch m.mode {
	case filterMode, sortMode, helpMode:
		m.drawChoices(c, visible)
	case rolesView, requestView:
		m.drawOverlay(c, visible)
	case catalogView:
		m.drawCatalog(c, visible)
	case boardView:
		m.drawBoard(c, visible)
	default:
		m.drawPanes(c, visible)
	}
	// Under an open question, a message takes the status line's place.
	if m.asking != nil && m.message != "" {
		c.put(statusY, 0, m.feedback(), role(m.severity), wholeLine)
	} else {
		c.put(statusY, 0, m.status(), role("dim"), wholeLine)
	}
	labels := map[mode]string{
		searchMode: "Search", jumpMode: "Jump to ID", moveMode: "Move to position",
		noteMode: map[string]string{"handoff": "Handoff note, optional", "retract": "Retract reason, required",
			"reject": "Reject verdict, required"}[m.noteAction],
	}
	switch label, asking := labels[m.mode]; {
	case m.asking != nil:
		c.put(statusY+1, 0, m.asking.line(), selectable("", true, true), wholeLine)
	case asking:
		// A long input keeps its end, where the cursor is.
		prompt := []rune(label + " (Enter accepts, Esc cancels): " + m.text)
		prompt = prompt[max(0, len(prompt)-max(1, m.width-1)):]
		c.put(statusY+1, 0, string(prompt), selectable("", true, true), wholeLine)
	case m.mode == boardView && m.boardError != "":
		c.put(statusY+1, 0, "Error: relay ledger: "+m.boardError, role("error"), wholeLine)
	default:
		c.put(statusY+1, 0, m.feedback(), role(m.severity), wholeLine)
	}
	for n, hint := range hints {
		c.put(statusY+2+n, 0, hint, role("dim"), wholeLine)
	}
}

// drawChoices draws the filter, sort and help views.
func (m *Model) drawChoices(c *canvas, visible int) {
	var title string
	var lines []string
	selected, top := -1, 0
	switch m.mode {
	case sortMode:
		title = "Sort: j/k choose field, Space flips direction, Enter applies, Esc cancels"
		direction := "ascending"
		if m.sortDraftDesc {
			direction = "descending"
		}
		for n, f := range sortFields {
			chosen := ""
			if n == m.choiceAt {
				chosen = direction
			}
			lines = append(lines, padRight(f.label, 16)+" "+chosen)
		}
		selected = m.choiceAt
		top = max(0, selected-visible+1)
	case filterMode:
		title = "Filters: j/k move, Space toggle, Enter apply, Esc cancel"
		for _, choice := range filterChoices(m.st) {
			values := m.draft.values[choice.group]
			checked, label := values[choice.value], choice.value
			switch {
			case choice.any:
				checked, label = len(values) == 0, "Any"
			case label == "":
				label = "(none)"
			}
			box := "[ ] "
			if checked {
				box = "[x] "
			}
			lines = append(lines, box+padRight(choice.group, 11)+" "+label)
		}
		selected = m.choiceAt
		top = max(0, selected-visible+1)
	default:
		title = "Help: j/k scroll, ? or Esc close"
		lines, top = helpLines(), m.helpAt
	}
	c.put(0, 0, title, role("heading"), wholeLine)
	for n := 0; n < visible && top+n < len(lines); n++ {
		marker := "  "
		if top+n == selected {
			marker = "> "
		}
		c.put(n+1, 0, marker+lines[top+n], selectable("normal", top+n == selected, true), wholeLine)
	}
}

// drawPanes draws the queue on the left and the detail pane on the right.
func (m *Model) drawPanes(c *canvas, visible int) {
	left := m.paneWidth()
	right := left + 2
	marker := func(on bool) string {
		if on {
			return "> "
		}
		return "  "
	}
	c.put(0, 0, marker(!m.focusRight)+"Queue", role("heading"), left)
	c.put(0, right, marker(m.focusRight)+paneTitles[m.shown()], role("heading"), wholeLine)

	offset := 1
	if !slices.ContainsFunc(m.listing, func(r row) bool { return r.kind == itemRow }) {
		offset = 2
		c.put(1, 0, "No matching items", role("info"), left)
	}
	capacity := visible - (offset - 1)
	m.keepSelectionVisible(capacity)
	for n := 0; n < capacity && m.scroll+n < len(m.listing); n++ {
		r := m.listing[m.scroll+n]
		selected := r.rowID == m.selected
		name := "dim"
		if r.kind != separatorRow && r.kind != siblingRow {
			name = statusRole(r.status, r.blocked, m.st.Config)
		}
		c.put(offset+n, 0, marker(selected)+r.text, selectable(name, selected, !m.focusRight), left)
		if r.kind == itemRow && r.highPriority {
			x := 2 + cellWidth(clipped(r.text[:r.priorityAt], left))
			c.put(offset+n, x, r.text[r.priorityAt:r.priorityAt+4],
				selectable("priority", selected, !m.focusRight), left-x)
		}
	}

	top := 0
	switch {
	case m.shown() == historyPane:
		top = m.historyAt
	case m.focusRight:
		first := slices.IndexFunc(m.lines, func(l panelLine) bool { return l.entry == m.entryAt })
		top = max(0, first-2)
	}
	for n := 0; n < visible && top+n < len(m.lines); n++ {
		line := m.lines[top+n]
		selected := line.entry >= 0 && line.entry == m.entryAt
		c.put(n+1, right, marker(selected)+line.text, selectable(line.role, selected, m.focusRight), wholeLine)
	}
}

// keepSelectionVisible scrolls the queue as little as shows the selected row.
func (m *Model) keepSelectionVisible(capacity int) {
	at, last := 0, -1
	for i, r := range m.listing {
		if r.rowID == m.selected {
			at = i
		}
		if r.selectable() {
			last = i
		}
	}
	if at < m.scroll {
		m.scroll = at
	} else if at >= m.scroll+capacity {
		m.scroll = max(0, at-capacity+1)
	}
	// Scrolling follows selectable rows, so the sibling rows after the last
	// one need this too.
	if at == last {
		m.scroll = max(m.scroll, len(m.listing)-capacity)
	}
	m.scroll = max(0, min(m.scroll, len(m.listing)-capacity))
}
