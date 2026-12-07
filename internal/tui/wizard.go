package tui

// The guided wizard. Its unfinished answers are kept apart from the project:
// only the final save writes, through the outline apply path.

import (
	"strconv"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/outline"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// wizardFields are asked of every item, in this order, before its sections.
var wizardFields = []struct{ label, hint, initial string }{
	{"Title", "Required; use this title when referring to a dependency", ""},
	{"Size", "Optional free text, for example S, M or L", ""},
	{"Trees", "Optional comma-separated tree names", ""},
	{"Findings", "Optional findings or references", ""},
	{"Importance", "1, 2 or 3; default 2", "2"},
	{"Urgency", "1, 2 or 3; default 2", "2"},
	{"Group", "Optional group label", ""},
	{"Depends", "Exact title, or comma-separated titles; later draft items are allowed", ""},
	{"Effort", "1, 2 or 3; blank leaves it unset", ""},
}

// Positions in wizardFields that have their own rules.
const (
	titleStep      = 0
	importanceStep = 4
	urgencyStep    = 5
	effortStep     = 8
	headingStep    = -1 // the roadmap heading, asked before any item
)

type wizardStage int

const (
	wizardAsking  wizardStage = iota // a field or a section
	wizardAnother                    // add another item?
	wizardReview
	wizardDiscard
)

// wizardIntent is what a key asks of the model.
type wizardIntent int

const (
	wizardStay wizardIntent = iota
	wizardEdit
	wizardSave
	wizardCancel
)

type draftItem struct{ values, bodies []string }

type wizard struct {
	headings         []string
	title            string
	items            []draftItem
	stage, previous  wizardStage
	itemAt, reviewAt int
	// step is headingStep, then an index into wizardFields followed by headings.
	step      int
	reviewing bool // the open step was chosen from the review and returns to it
	err       string
}

func newWizard(headings []string) *wizard {
	return &wizard{headings: headings, step: headingStep}
}

func validLevel(value string) bool { return value == "1" || value == "2" || value == "3" }

// dirty reports whether cancelling would lose an answer.
func (w *wizard) dirty() bool {
	if w.title != "" {
		return true
	}
	for _, item := range w.items {
		for n, value := range item.values {
			if value != wizardFields[n].initial {
				return true
			}
		}
		for _, body := range item.bodies {
			if body != "" {
				return true
			}
		}
	}
	return false
}

// section is the index of the section the step asks, or -1.
func (w *wizard) section() int {
	if w.step < len(wizardFields) || len(w.items) == 0 {
		return -1
	}
	return w.step - len(wizardFields)
}

// value is the text the open step edits.
func (w *wizard) value() *string {
	if w.step == headingStep {
		return &w.title
	}
	return &w.items[w.itemAt].values[w.step]
}

// asking reports whether the open step takes typed text.
func (w *wizard) asking() bool { return w.stage == wizardAsking && w.section() < 0 }

// input appends the printable characters of text to the open field.
func (w *wizard) input(text string) {
	if !w.asking() {
		return
	}
	for _, r := range text {
		if unicode.IsPrint(r) {
			*w.value() += string(r)
		}
	}
}

func (w *wizard) lastStep() int { return len(wizardFields) + len(w.headings) - 1 }

func (w *wizard) addItem() {
	item := draftItem{bodies: make([]string, len(w.headings))}
	for _, f := range wizardFields {
		item.values = append(item.values, f.initial)
	}
	w.items = append(w.items, item)
	w.itemAt, w.step = len(w.items)-1, titleStep
	w.stage, w.reviewing = wizardAsking, false
}

type reviewLine struct {
	text       string
	item, step int
}

// The review's last two rows are actions, named by these item values.
const (
	addAction  = -2
	saveAction = -3
)

func (w *wizard) reviewRows() []reviewLine {
	shown := func(value, blank string) string {
		if value == "" {
			return blank
		}
		return value
	}
	rows := []reviewLine{{"Roadmap heading: " + shown(w.title, "(unchanged)"), -1, headingStep}}
	for at, item := range w.items {
		prefix := "Item " + strconv.Itoa(at+1) + " · "
		for step, value := range item.values {
			rows = append(rows, reviewLine{prefix + wizardFields[step].label + ": " + shown(value, "(empty)"), at, step})
		}
		for n, body := range item.bodies {
			first, _, more := strings.Cut(body, "\n")
			if more {
				first += " …"
			}
			rows = append(rows, reviewLine{prefix + w.headings[n] + ": " + shown(first, "(empty)"), at, len(wizardFields) + n})
		}
	}
	return append(rows, reviewLine{"Add another item", addAction, 0}, reviewLine{"Save roadmap", saveAction, 0})
}

// lines is what the wizard shows, and the selected line or -1.
func (w *wizard) lines() ([]string, int) {
	switch {
	case w.stage == wizardDiscard:
		return []string{"Discard all wizard answers?", "y: discard   n / Esc: keep editing"}, -1
	case w.stage == wizardAnother:
		return []string{"Add another item?", "y: add item   n / Enter: review before saving",
			"Shift-Tab: back   Esc: cancel wizard"}, -1
	case w.stage == wizardReview:
		var out []string
		for _, row := range w.reviewRows() {
			out = append(out, row.text)
		}
		return out, w.reviewAt
	case w.step == headingStep:
		return []string{"Roadmap heading (optional)",
			"Prepends # Title to existing preamble prose. Blank leaves it unchanged."}, -1
	}
	heading := "Item " + strconv.Itoa(w.itemAt+1) + " of " + strconv.Itoa(len(w.items))
	if n := w.section(); n >= 0 {
		out := []string{heading, w.headings[n], "e: open $EDITOR   Enter: keep body and continue"}
		if body := w.items[w.itemAt].bodies[n]; body != "" {
			out = append(out, strings.Split(body, "\n")...)
		}
		return out, -1
	}
	f := wizardFields[w.step]
	return []string{heading, f.label, f.hint}, -1
}

func (w *wizard) toReview() { w.stage, w.reviewing = wizardReview, false }

func (w *wizard) advance() {
	switch {
	case w.reviewing:
		w.toReview()
	case w.step == headingStep && len(w.items) > 0:
		w.itemAt, w.step = 0, titleStep
	case w.step == headingStep:
		w.addItem()
	case w.step < w.lastStep():
		w.step++
	case w.itemAt+1 < len(w.items):
		w.itemAt, w.step = w.itemAt+1, titleStep
	default:
		w.stage = wizardAnother
	}
}

func (w *wizard) back() {
	switch {
	case w.reviewing:
		w.toReview()
	case w.step > titleStep:
		w.step--
	case w.itemAt > 0 && w.step == titleStep:
		w.itemAt, w.step = w.itemAt-1, w.lastStep()
	default:
		w.step = headingStep
	}
}

// handle applies one key. It never reads or writes the project.
func (w *wizard) handle(msg tea.KeyPressMsg) wizardIntent {
	k := keyName(msg)
	answer := strings.ToLower(msg.Text)
	if w.stage == wizardDiscard {
		switch {
		case answer == "y":
			return wizardCancel
		case answer == "n" || k == "esc":
			w.stage = w.previous
		}
		return wizardStay
	}
	if k == "esc" {
		if !w.dirty() {
			return wizardCancel
		}
		w.previous, w.stage = w.stage, wizardDiscard
		return wizardStay
	}
	w.err = ""
	switch {
	case w.stage == wizardReview:
		return w.review(k)
	case w.stage == wizardAnother:
		switch {
		case answer == "y":
			w.addItem()
		case answer == "n" || k == "enter":
			w.stage, w.reviewAt = wizardReview, 0
		case k == "shift+tab":
			w.stage = wizardAsking
		}
	case k == "shift+tab":
		w.back()
	case w.section() >= 0:
		switch k {
		case "e":
			return wizardEdit
		case "enter":
			w.advance()
		}
	case k == "backspace":
		if r := []rune(*w.value()); len(r) > 0 {
			*w.value() = string(r[:len(r)-1])
		}
	case k == "enter":
		w.accept()
	default:
		w.input(msg.Text)
	}
	return wizardStay
}

func (w *wizard) review(k string) wizardIntent {
	rows := w.reviewRows()
	switch k {
	case "j", "down":
		w.reviewAt = min(w.reviewAt+1, len(rows)-1)
	case "k", "up":
		w.reviewAt = max(w.reviewAt-1, 0)
	case "enter", "e":
		switch row := rows[w.reviewAt]; row.item {
		case saveAction:
			return wizardSave
		case addAction:
			w.addItem()
		default:
			w.itemAt, w.step = max(0, row.item), row.step
			w.stage, w.reviewing = wizardAsking, true
		}
	case "shift+tab":
		w.itemAt, w.step, w.stage = len(w.items)-1, w.lastStep(), wizardAnother
	}
	return wizardStay
}

// accept checks the open field and moves on; a refused answer stays for
// correction.
func (w *wizard) accept() {
	value := pytext.Strip(*w.value())
	switch {
	case w.step == titleStep && value == "":
		w.err = "An item title is required."
	case (w.step == importanceStep || w.step == urgencyStep) && !validLevel(value):
		w.err = wizardFields[w.step].label + " must be 1, 2 or 3."
	case w.step == effortStep && value != "" && !validLevel(value):
		w.err = "Effort must be 1, 2 or 3, or blank."
	default:
		w.advance()
	}
}

func (w *wizard) editorResult(body *string) {
	n := w.section()
	switch {
	case body == nil:
		w.err = "Editor failed; section body unchanged. Press e to retry."
	case n >= 0:
		w.items[w.itemAt].bodies[n] = *body
	}
}

// specs are the draft as outline entries, checked again: a field edited from
// the review can be left with Shift-Tab.
func (w *wizard) specs() ([]*outline.ItemSpec, error) {
	refuse := func(message string) ([]*outline.ItemSpec, error) {
		return nil, &serr.SlicerError{Code: "state", Message: message}
	}
	if len(w.items) == 0 {
		return refuse("Add at least one item before saving.")
	}
	var out []*outline.ItemSpec
	for _, item := range w.items {
		values := make([]string, len(item.values))
		for n, value := range item.values {
			values[n] = pytext.Strip(value)
		}
		if values[titleStep] == "" {
			return refuse("An item title is required; edit its Title before saving.")
		}
		for _, n := range []int{importanceStep, urgencyStep} {
			if !validLevel(values[n]) {
				return refuse(wizardFields[n].label + " must be 1, 2 or 3.")
			}
		}
		var effort *int
		if text := values[effortStep]; text != "" {
			if !validLevel(text) {
				return refuse("Effort must be 1, 2 or 3, or blank.")
			}
			n, _ := strconv.Atoi(text)
			effort = &n
		}
		importance, _ := strconv.Atoi(values[importanceStep])
		urgency, _ := strconv.Atoi(values[urgencyStep])
		spec := &outline.ItemSpec{Title: values[titleStep], Size: values[1], Trees: outline.SplitList(values[2]),
			Findings: values[3], Importance: importance, Urgency: urgency, Group: values[6], Effort: effort}
		// The whole answer goes in: the apply path reads a title holding commas
		// as one dependency.
		if len(outline.SplitList(values[7])) > 0 {
			spec.Depends = []string{values[7]}
		}
		for n, body := range item.bodies {
			spec.Sections = append(spec.Sections, outline.Section{Heading: w.headings[n], Body: body})
		}
		out = append(out, spec)
	}
	return out, nil
}

// preamble prepends the heading to the stored prose, or is nil for no change.
func (w *wizard) preamble(existing string) *string {
	title := pytext.Strip(w.title)
	if title == "" {
		return nil
	}
	out := "# " + title
	if existing != "" {
		out += "\n\n" + existing
	}
	return &out
}

// openWizard starts an empty draft over the configured sections.
func (m *Model) openWizard() {
	m.mode, m.wizard = wizardView, newWizard(m.st.Config.Sections)
}

// offerWizard asks, at launch only, whether an empty roadmap starts with the
// wizard.
func (m *Model) offerWizard() {
	if len(m.st.Index.Items) == 0 {
		m.mode = offerView
	}
}

func (m *Model) offerKey(k string) {
	switch k {
	case "w", "y", "enter":
		m.openWizard()
	case "n", "b", "esc":
		m.mode = normalMode
		m.refresh()
	}
}

func (m *Model) wizardKey(msg tea.KeyPressMsg) tea.Cmd {
	// Nothing of the draft is on a screen that is too small, so no key may
	// change it.
	if m.width < minWidth || m.height < minHeight {
		return nil
	}
	switch m.wizard.handle(msg) {
	case wizardCancel:
		m.mode, m.wizard = normalMode, nil
		m.say("wizard cancelled; nothing saved")
		m.refresh()
	case wizardEdit:
		n := m.wizard.section()
		return m.openEditor(entry{kind: wizardEntry, name: m.wizard.headings[n], body: m.wizard.items[m.wizard.itemAt].bodies[n]})
	case wizardSave:
		m.saveWizard()
	}
	return nil
}

// wizardEdited takes the editor's outcome for the open section.
func (m *Model) wizardEdited(msg editedMsg) {
	if m.wizard == nil {
		return
	}
	if msg.err != nil {
		m.wizard.err = "Editor failed; body unchanged: " + msg.err.Error()
		return
	}
	m.wizard.editorResult(msg.body)
}

// saveWizard appends the draft's items, each with a slice, and renders. A
// refusal keeps the draft. Once the index is saved the draft is closed, so a
// later failure cannot invite adding the same items twice.
func (m *Model) saveWizard() {
	specs, err := m.wizard.specs()
	if err != nil {
		m.wizard.err = err.Error()
		return
	}
	var saved []string
	failure := ""
	res := m.write(func(st *store.State, begin func() error) (result, error) {
		if err := begin(); err != nil {
			return result{}, err
		}
		report, err := ops.ApplyOutline(st, specs, ops.OutlineOptions{
			Preamble: m.wizard.preamble(st.Index.Preamble), IDFloor: ops.IDFloor(st),
			PromoteAll: true, ReplacePreamble: true,
		})
		// A report with an error means the items are saved and only their
		// history is missing.
		if report == nil {
			return result{}, err
		}
		if len(report.Problems) > 0 {
			return info(strings.Join(report.Problems, "; ")), nil
		}
		saved = report.IDs
		if err != nil {
			failure = err.Error()
		}
		if outcome := writeRender(st); outcome.severity == severityError {
			if failure != "" {
				failure += "; "
			}
			failure += "render failed: " + outcome.message + "; press r to retry"
		}
		message := "saved " + strconv.Itoa(len(saved)) + " item(s) and slices"
		if failure != "" {
			return result{message: message + "; " + failure, severity: severityError}, nil
		}
		return success(message + "; rendered roadmap"), nil
	})
	if saved == nil {
		// The refused write may still have regenerated a stale render.
		m.wizard.err, m.driftDue = res.message, true
		return
	}
	m.mode, m.wizard = normalMode, nil
	m.filters, m.preset, m.focusRight = noFilters(), "", false
	m.refresh()
	m.selectRow(rowID{itemRow, saved[0]})
	m.accept(res)
	m.refresh()
}

func (m *Model) drawOffer(c *canvas) {
	c.put(0, 0, "Create a roadmap", role("heading"), wholeLine)
	c.put(2, 0, "This roadmap has no items. Start the guided wizard?", role("normal"), wholeLine)
	c.put(4, 0, "Enter / w / y: start wizard   b / n / Esc: browse", role(severityInfo), wholeLine)
}

func (m *Model) drawWizard(c *canvas) {
	w := m.wizard
	title := "Roadmap wizard"
	if w.stage == wizardReview {
		title += " · Review"
	}
	c.put(0, 0, title, role("heading"), wholeLine)
	lines, selected := w.lines()
	capacity := m.height - 4
	top := max(0, selected-capacity+1)
	for n := 0; n < capacity && top+n < len(lines); n++ {
		on := top+n == selected
		marker := "  "
		if on {
			marker = "> "
		}
		c.put(n+1, 0, marker+lines[top+n], selectable("normal", on, true), wholeLine)
	}
	if w.asking() {
		// A long answer keeps its end, where the cursor is.
		value := []rune(*w.value())
		for len(value) > 0 && cellWidth(string(value)) > m.width-4 {
			value = value[1:]
		}
		c.put(m.height-3, 0, "> "+string(value)+"_", selectable("", true, true), wholeLine)
	}
	c.put(m.height-2, 0, w.err, role(severityError), wholeLine)
	hint := "Enter: continue   Shift-Tab: back   Esc: cancel"
	if w.stage == wizardReview {
		hint = "Up/Down: choose   Enter: edit or apply selection   Esc: cancel"
	}
	c.put(m.height-1, 0, hint, role(severityInfo), wholeLine)
}
