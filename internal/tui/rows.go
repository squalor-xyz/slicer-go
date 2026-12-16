package tui

// The queue: which rows it lists, in what order, and how each one reads.

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/squalor-xyz/slicer-go/internal/graph"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/prose"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/queries"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

type rowKind int

const (
	noRow rowKind = iota
	itemRow
	proseRow
	separatorRow
	// siblingRow is an item only a sibling worktree has: listed for awareness,
	// never selected or edited.
	siblingRow
)

// rowID names a row across reloads. The zero value names none.
type rowID struct {
	kind   rowKind
	target string
}

type row struct {
	rowID
	text, status string
	blocked      bool
	priorityAt   int // byte offset of the score cell in text
	highPriority bool
}

func (r row) selectable() bool { return r.kind == itemRow || r.kind == proseRow }

// claimCellCap is the most cells of a claim the queue shows; the detail pane
// is not capped.
const claimCellCap = 8

// narrowPane is the queue width below which the claim and size columns go, so
// the title keeps room.
const narrowPane = 50

// valueText is the text of a field the index stores unchecked.
func valueText(v jsonio.Value) string {
	switch x := v.(type) {
	case nil, jsonio.Null:
		return ""
	case jsonio.String:
		return string(x)
	}
	b, err := jsonio.EncodeCompact(v)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(string(b), "\n")
}

var sortFields = []struct{ name, label string }{
	{"ranked", "ranked order"},
	{"id", "ID"},
	{"title", "title"},
	{"status", "status"},
	{"size", "size"},
	{"importance", "importance"},
	{"urgency", "urgency"},
	{"score", "effective score"},
	{"effort", "effort"},
}

// sortKey is one item's value under a sort field.
type sortKey struct {
	blank  bool
	number int
	text   string
}

// sortItems orders a visible subset. Blanks stay last; ties keep the stored
// queue order.
func sortItems(st *store.State, items []*model.Item, field string, descending bool, elsewhere map[string][]queries.Sibling) []*model.Item {
	if field == "ranked" {
		return queries.RankedOrder(st.Index, st.Config, items, descending, true)
	}
	effective := graph.EffectiveScores(st.Index)
	keys := map[*model.Item]sortKey{}
	for _, it := range items {
		var k sortKey
		switch field {
		case "id":
			k.text = it.ID
		case "title":
			k.text = it.DisplayTitle()
		case "status":
			k.text = st.Config.StatusLabel(queries.DisplayedStatus(st.Config, it, elsewhere[it.ID]))
		case "size":
			k.text = valueText(it.Size)
		case "importance":
			k.number = it.Importance
		case "urgency":
			k.number = it.Urgency
		case "score":
			k.number = effective[it.ID]
		case "effort":
			if it.Effort == nil {
				k.blank = true
			} else {
				k.number = *it.Effort
			}
		}
		if field == "id" || field == "title" || field == "status" || field == "size" {
			k.blank = k.text == ""
		}
		keys[it] = k
	}
	direction := 1
	if descending {
		direction = -1
	}
	// items is in stored order, so a stable sort keeps ties there.
	out := slices.Clone(items)
	slices.SortStableFunc(out, func(a, b *model.Item) int {
		x, y := keys[a], keys[b]
		if x.blank != y.blank {
			if x.blank {
				return 1
			}
			return -1
		}
		if c := cmp.Compare(x.number, y.number); c != 0 {
			return c * direction
		}
		// Character by character in the chosen direction; a prefix stays
		// ahead of the longer text either way, as in Python.
		p, q := []rune(x.text), []rune(y.text)
		for i := range min(len(p), len(q)) {
			if c := cmp.Compare(p[i], q[i]); c != 0 {
				return c * direction
			}
		}
		return cmp.Compare(len(p), len(q))
	})
	return out
}

var filterGroups = []string{"status", "tree", "release target", "wave", "importance", "urgency", "flag"}

// filters restrict the queue: values of one group are alternatives, and the
// groups and the search must all match.
type filters struct {
	query  string
	values map[string]map[string]bool
}

func noFilters() filters {
	f := filters{values: map[string]map[string]bool{}}
	for _, group := range filterGroups {
		f.values[group] = map[string]bool{}
	}
	return f
}

// unfinished is the status set of the view a session opens on.
func unfinished(st *store.State) map[string]bool {
	out := map[string]bool{}
	for _, s := range st.Config.Statuses {
		if s.Key != st.Config.DoneStatus && s.Key != st.Config.RetiredStatus {
			out[s.Key] = true
		}
	}
	return out
}

func initialFilters(st *store.State) filters {
	f := noFilters()
	f.values["status"] = unfinished(st)
	return f
}

func (f filters) clone() filters {
	out := filters{query: f.query, values: map[string]map[string]bool{}}
	for group, selected := range f.values {
		out.values[group] = map[string]bool{}
		for value := range selected {
			out.values[group][value] = true
		}
	}
	return out
}

func (f filters) active() bool {
	for _, selected := range f.values {
		if len(selected) > 0 {
			return true
		}
	}
	return f.query != ""
}

func (f filters) matches(it *model.Item, displayed string) bool {
	if needle := queries.Casefold(f.query); needle != "" && !slices.ContainsFunc(
		[]string{it.ID, it.Title, valueText(it.ShortTitle)},
		func(text string) bool { return strings.Contains(queries.Casefold(text), needle) },
	) {
		return false
	}
	orBlank := func(values []string) []string {
		if len(values) == 0 {
			return []string{""}
		}
		return values
	}
	wave := ""
	if it.Wave != nil {
		wave = strconv.Itoa(*it.Wave)
	}
	candidates := map[string][]string{
		"status":         {it.Status, cmp.Or(displayed, it.Status)},
		"tree":           orBlank(it.Trees),
		"release target": {it.PassKey},
		"wave":           {wave},
		"importance":     {strconv.Itoa(it.Importance)},
		"urgency":        {strconv.Itoa(it.Urgency)},
		"flag":           orBlank(it.Flags),
	}
	for group, selected := range f.values {
		if len(selected) > 0 && !slices.ContainsFunc(candidates[group], func(v string) bool { return selected[v] }) {
			return false
		}
	}
	return true
}

func (f filters) summary() string {
	var parts []string
	if f.query != "" {
		parts = append(parts, "search="+pytext.Repr(f.query))
	}
	for _, group := range filterGroups {
		if len(f.values[group]) == 0 {
			continue
		}
		var values []string
		for value := range f.values[group] {
			values = append(values, value)
		}
		slices.Sort(values)
		for i, value := range values {
			values[i] = cmp.Or(value, "(none)")
		}
		parts = append(parts, group+"="+strings.Join(values, ","))
	}
	return cmp.Or(strings.Join(parts, "  "), "all items")
}

// filterChoice is one line of the filter view. any clears its group; a blank
// value stands for an item with no tree, release target, wave or flag.
type filterChoice struct {
	group, value string
	any          bool
}

func filterChoices(st *store.State) []filterChoice {
	var statuses, trees, targets, flags []string
	var waves []int
	for _, s := range st.Config.Statuses {
		statuses = append(statuses, s.Key)
	}
	for _, it := range st.Index.Items {
		trees = append(trees, it.Trees...)
		flags = append(flags, it.Flags...)
		if it.PassKey != "" {
			targets = append(targets, it.PassKey)
		}
		if it.Wave != nil {
			waves = append(waves, *it.Wave)
		}
	}
	blankThen := func(values []string) []string {
		slices.Sort(values)
		return append([]string{""}, slices.Compact(values)...)
	}
	slices.Sort(waves)
	waveValues := []string{""}
	for _, w := range slices.Compact(waves) {
		waveValues = append(waveValues, strconv.Itoa(w))
	}
	values := map[string][]string{
		"status": statuses, "tree": blankThen(trees), "release target": blankThen(targets),
		"wave": waveValues, "importance": {"1", "2", "3"}, "urgency": {"1", "2", "3"},
		"flag": blankThen(flags),
	}
	var out []filterChoice
	for _, group := range filterGroups {
		out = append(out, filterChoice{group: group, any: true})
		for _, value := range values[group] {
			out = append(out, filterChoice{group: group, value: value})
		}
	}
	return out
}

// queueClaim cuts a claim to claimCellCap cells, the last one "…".
func queueClaim(cell string) string {
	if cellWidth(cell) <= claimCellCap {
		return cell
	}
	return clipped(cell, claimCellCap-1) + "…"
}

// numberWidth is the number slot of a view with count item rows.
func numberWidth(count int) int { return max(3, len(strconv.Itoa(count))) }

// itemRows are the queue rows of items in that order. The number is the
// position in the view, which a marked item shows as [x], and the cells after
// the status are config tui.columns.
func itemRows(st *store.State, items []*model.Item, elsewhere map[string][]queries.Sibling, marks map[string]bool, paneWidth int) []row {
	cfg := st.Config
	displayed := func(it *model.Item) string { return queries.DisplayedStatus(cfg, it, elsewhere[it.ID]) }
	var shown []string
	for _, name := range cfg.TUIColumns {
		if paneWidth < narrowPane && (name == "claim" || name == "size") {
			continue
		}
		shown = append(shown, name)
	}
	statusWidth, claimWidth := 7, len("CLAIM")
	claims := map[string]string{}
	for _, it := range items {
		statusWidth = max(statusWidth, utf8.RuneCountInString(cfg.StatusLabel(displayed(it))))
		if slices.Contains(shown, "claim") {
			claims[it.ID] = queueClaim(queries.ClaimCell(cfg, it, elsewhere[it.ID]))
			claimWidth = max(claimWidth, utf8.RuneCountInString(claims[it.ID]))
		}
	}
	numbers := numberWidth(len(items))
	known := graph.NewLookup(st.Index)
	var out []row
	for n, it := range items {
		blocked := len(graph.Pending(st.Index, known, it, cfg)) > 0
		marker := " "
		if blocked {
			marker = "!"
		}
		status := displayed(it)
		number := strconv.Itoa(n + 1)
		if marks[it.ID] {
			number = "[x]"
		}
		text := padLeft(number, numbers) + marker + " " + padRight(it.ID, 5) + " " +
			padRight(cfg.StatusLabel(status), statusWidth) + " "
		r := row{rowID: rowID{itemRow, it.ID}, status: status, blocked: blocked}
		for _, name := range shown {
			switch name {
			case "claim":
				text += padRight(claims[it.ID], claimWidth) + " "
			case "size":
				text += padRight(valueText(it.Size), 2) + " "
			default:
				r.priorityAt = len(text)
				r.highPriority = it.Importance == 3 || it.Urgency == 3
				text += "P:" + strconv.Itoa(it.Score()) + " "
			}
		}
		r.text = text + it.DisplayTitle()
		out = append(out, r)
	}
	return out
}

// proseSummary is a prose block's line count and its first line that is not
// blank, cut to 30 characters.
func proseSummary(text string) (int, string) {
	const width = 30
	for _, line := range strings.Split(text, "\n") {
		if line = pytext.Strip(line); line == "" {
			continue
		}
		if r := []rune(line); len(r) > width {
			line = string(r[:width-1]) + "…"
		}
		return prose.Lines(text), line
	}
	return prose.Lines(text), ""
}

// proseRows are the roadmap's own prose blocks under a separator.
func proseRows(st *store.State, indent int) []row {
	out := []row{{rowID: rowID{kind: separatorRow}, text: "─ roadmap prose " + strings.Repeat("─", 20)}}
	for _, block := range prose.Blocks(st.Index) {
		count, preview := proseSummary(block.Text)
		out = append(out, row{rowID: rowID{proseRow, block.Ref}, text: strings.Repeat(" ", indent) +
			padRight(block.Ref, 22) + " " + padLeft(strconv.Itoa(count), 3) + "  " + preview})
	}
	return out
}

// siblingRows are the items only a sibling worktree has, as `slicer list`
// lists them.
func siblingRows(only []queries.SiblingOnly, indent int) []row {
	if len(only) == 0 {
		return nil
	}
	idWidth, treeWidth := 0, 0
	for _, s := range only {
		idWidth = max(idWidth, utf8.RuneCountInString(s.ID))
		treeWidth = max(treeWidth, utf8.RuneCountInString(s.Worktree))
	}
	out := []row{{rowID: rowID{kind: separatorRow}, text: "─ only in a sibling " + strings.Repeat("─", 20)}}
	for _, s := range only {
		out = append(out, row{rowID: rowID{siblingRow, s.ID}, text: strings.Repeat(" ", indent) +
			padRight(s.ID, idWidth) + "  " + padRight(s.Worktree, treeWidth) + "  " + s.Title})
	}
	return out
}

// reconcileSelection keeps the selected row when it is still listed, else the
// next one that follows it, else one before it, else the first.
func reconcileSelection(old, listing []row, selected rowID) rowID {
	ids := func(rows []row) []rowID {
		var out []rowID
		for _, r := range rows {
			if r.selectable() {
				out = append(out, r.rowID)
			}
		}
		return out
	}
	available := ids(listing)
	if slices.Contains(available, selected) {
		return selected
	}
	previous := ids(old)
	if at := slices.Index(previous, selected); at >= 0 {
		before := slices.Clone(previous[:at])
		slices.Reverse(before)
		for _, candidate := range append(slices.Clone(previous[at+1:]), before...) {
			if slices.Contains(available, candidate) {
				return candidate
			}
		}
	}
	if len(available) > 0 {
		return available[0]
	}
	return rowID{}
}
