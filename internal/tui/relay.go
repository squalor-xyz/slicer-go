package tui

// Relay roles and relay requests: read-only views of the role matrix. Neither
// takes the project lock or writes anything.

import (
	"slices"
	"strconv"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/queries"
	"github.com/squalor-xyz/slicer-go/internal/roles"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// leftOutNamed is how many left-out items a relay request names.
const leftOutNamed = 3

// rolesPrompt asks the two yes/no questions about one slice.
type rolesPrompt struct {
	target  string
	answers []bool
	text    string
}

func (p *rolesPrompt) question() string {
	if len(p.answers) > 0 {
		return "split"
	}
	return "well-specified"
}

func (p *rolesPrompt) line() string {
	return p.target + " " + p.question() + " (yes/no, Enter accepts, Esc cancels): " + p.text
}

func (p *rolesPrompt) input(text string) {
	for _, r := range text {
		if unicode.IsPrint(r) {
			p.text += string(r)
		}
	}
}

// handle takes one key. Once both questions are answered it returns the two
// answers and starts over, so a recommendation that fails can be retried.
func (p *rolesPrompt) handle(msg tea.KeyPressMsg) ([]bool, error) {
	switch keyName(msg) {
	case "enter":
		answer, err := ops.ParseYesNo(p.question(), queries.Casefold(pytext.Strip(p.text)))
		if err != nil {
			return nil, err
		}
		p.answers, p.text = append(p.answers, answer), ""
		if len(p.answers) == 2 {
			answers := p.answers
			p.answers = nil
			return answers, nil
		}
	case "backspace":
		if r := []rune(p.text); len(r) > 0 {
			p.text = string(r[:len(r)-1])
		}
	default:
		p.input(msg.Text)
	}
	return nil, nil
}

func relayMatrix(st *store.State) (*roles.Matrix, error) {
	matrix, err := store.ReadRoles(st.Root)
	if err != nil {
		return nil, err
	}
	return roles.RequireMatrix(matrix, st.RolesPath())
}

// recommendation is what `slicer relay-roles recommend` prints for one item.
func recommendation(st *store.State, target string, answers []bool) ([]string, error) {
	matrix, err := relayMatrix(st)
	if err != nil {
		return nil, err
	}
	picks, err := roles.Resolve(matrix, st.Index.Get(target), answers[0], answers[1], nil, nil)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, pick := range picks {
		out = append(out, roles.RecommendLines(pick)...)
	}
	return out, nil
}

func (m *Model) toggleMark() {
	switch target := m.selected.target; {
	case m.selected == (rowID{}):
		m.say("no item selected")
	case m.kind() != itemRow:
		m.say(proseRefusal)
	case m.marks[target]:
		delete(m.marks, target)
	default:
		m.marks[target] = true
	}
}

func (m *Model) openRoles() {
	switch {
	case m.selected == (rowID{}):
		m.say("no item selected")
	case m.kind() != itemRow:
		m.say(proseRefusal)
	default:
		matrix, err := relayMatrix(m.st)
		if err != nil {
			m.notify(failed(err))
			return
		}
		m.overlay = strings.Split(strings.TrimSuffix(roles.RenderMarkdown(matrix, 1), "\n"), "\n")
		m.mode, m.overlayAt, m.asking = rolesView, 0, nil
		m.say("")
	}
}

// openRequest composes the request for the marked items, or for the selected
// one when no mark can be requested. A finished item is left out and named;
// its mark stays, so reopening it brings it back.
func (m *Model) openRequest() {
	cfg := m.st.Config
	finished := cfg.FinishedStatuses()
	all := make([]*model.Item, len(m.st.Index.Items))
	for n := range m.st.Index.Items {
		all[n] = &m.st.Index.Items[n]
	}
	// The canonical queue of `slicer list`, whatever the view shows.
	queue := queries.RankedOrder(m.st.Index, cfg, all, true, true)
	wanted, leftOut := map[string]bool{}, map[string]bool{}
	for _, it := range queue {
		switch {
		case !m.marks[it.ID]:
		case finished[it.Status]:
			leftOut[it.ID] = true
		default:
			wanted[it.ID] = true
		}
	}
	onItem := m.selected != (rowID{}) && m.kind() == itemRow
	if len(wanted) == 0 && onItem {
		if it := m.st.Index.Get(m.selected.target); finished[it.Status] {
			leftOut[it.ID] = true
		} else {
			wanted[it.ID] = true
		}
	}

	var named, targets []string
	for _, it := range queue {
		if leftOut[it.ID] {
			named = append(named, it.ID+" ("+cfg.StatusLabel(it.Status)+")")
		}
		if wanted[it.ID] {
			targets = append(targets, it.ID)
		}
	}
	notice := ""
	if more := len(named) - leftOutNamed; more > 0 {
		named = append(named[:leftOutNamed], "and "+strconv.Itoa(more)+" more")
	}
	if len(named) > 0 {
		notice = "left out: " + strings.Join(named, ", ")
	}
	// say reports why with the notice of what was left out.
	say := func(res result) {
		if res.message == "" {
			res.message = notice
		} else if notice != "" {
			res.message += "; " + notice
		}
		m.notify(res)
	}

	if len(targets) == 0 {
		switch {
		case m.selected == (rowID{}):
			say(info("no item selected"))
		case !onItem:
			say(info(proseRefusal))
		default:
			say(info("nothing to request"))
		}
		return
	}
	var missing []string
	for _, id := range targets {
		_, promoted, err := m.st.Slices.Get(id)
		if err != nil {
			say(failed(err))
			return
		}
		if !promoted {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		say(info(strings.Join(missing, ", ") + ": promote first (press n)"))
		return
	}
	if _, err := relayMatrix(m.st); err != nil {
		say(failed(err))
		return
	}

	// A range must be unbroken in the ranked queue and in the stored order, so
	// a hidden or finished item in between always prevents one.
	adjacent := func(order []*model.Item) bool {
		var at []int
		for n, it := range order {
			if wanted[it.ID] {
				at = append(at, n)
			}
		}
		return at[len(at)-1]-at[0]+1 == len(targets)
	}
	selection := strings.Join(targets, ", ")
	if len(targets) > 1 && adjacent(queue) && adjacent(all) {
		selection = targets[0] + ".." + targets[len(targets)-1]
	}
	m.overlay = []string{"run " + selection + " as slice relays"}
	m.targets, m.asking = targets, &rolesPrompt{target: targets[0]}
	m.mode, m.overlayAt = requestView, 0
	say(info(""))
}

// closeOverlay leaves a relay view.
func (m *Model) closeOverlay(message string) {
	m.mode, m.asking, m.overlay, m.targets = normalMode, nil, nil, nil
	m.say(message)
}

func (m *Model) scrollOverlay(k string) {
	switch k {
	case "j", "down":
		m.overlayAt++
	case "k", "up":
		m.overlayAt = max(0, m.overlayAt-1)
	}
}

func (m *Model) rolesKey(msg tea.KeyPressMsg) {
	k := keyName(msg)
	switch {
	case k == "esc" || m.asking == nil && (k == "R" || k == "q"):
		message := ""
		if m.asking != nil {
			message = "cancelled"
		}
		m.closeOverlay(message)
	case m.asking != nil:
		lines, err := m.reply(msg)
		if err != nil {
			m.notify(failed(err))
			return
		}
		if lines != nil {
			m.overlay, m.overlayAt, m.asking = lines, 0, nil
		}
		m.say("")
	case k == "enter":
		m.asking = &rolesPrompt{target: m.selected.target}
	default:
		m.scrollOverlay(k)
	}
}

// reply passes one key to the open prompt, and returns the recommendation once
// it completes the answers.
func (m *Model) reply(msg tea.KeyPressMsg) ([]string, error) {
	answers, err := m.asking.handle(msg)
	if err != nil || answers == nil {
		return nil, err
	}
	return recommendation(m.st, m.asking.target, answers)
}

func (m *Model) requestKey(msg tea.KeyPressMsg) {
	k := keyName(msg)
	switch {
	case k == "esc" || m.asking == nil && (k == "Q" || k == "q"):
		m.closeOverlay("")
	case m.asking != nil:
		lines, err := m.reply(msg)
		if err != nil {
			m.notify(failed(err))
			return
		}
		if lines != nil {
			id := m.asking.target
			m.overlay = append(append(m.overlay, id), lines...)
			m.asking = nil
			if next := slices.Index(m.targets, id) + 1; next < len(m.targets) {
				m.asking = &rolesPrompt{target: m.targets[next]}
			}
		}
		m.say("")
	default:
		m.scrollOverlay(k)
	}
}

// drawOverlay draws the text of a relay view.
func (m *Model) drawOverlay(c *canvas, visible int) {
	title := "Relay roles: Enter recommends, j/k scroll, R, q or Esc close"
	switch {
	case m.mode == requestView && m.asking != nil:
		title = "Relay request: Esc cancels"
	case m.mode == requestView:
		title = "Relay request: j/k scroll, Q, q or Esc close"
	}
	c.put(0, 0, title, role("heading"), wholeLine)
	m.overlayAt = max(0, min(m.overlayAt, len(m.overlay)-visible))
	for n := 0; n < visible && m.overlayAt+n < len(m.overlay); n++ {
		c.put(n+1, 0, m.overlay[m.overlayAt+n], role("normal"), wholeLine)
	}
}
