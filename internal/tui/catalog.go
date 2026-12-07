package tui

// The catalog view: browse the records and cite them on the selected item.
// Adding, editing, retiring and moving records stay CLI-only.

import (
	"slices"

	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/prose"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// catalogRecords is every record in the CLI's kind order, active records before
// retired ones.
func catalogRecords(ix *model.Index) []model.CatalogRecord {
	var out []model.CatalogRecord
	for _, kind := range prose.Kinds {
		out = append(out, ix.Catalog.OfKind(kind, true)...)
	}
	return out
}

// catalogLines is the view's lines and the line of the chosen record. The kind
// headings are never chosen.
func (m *Model) catalogLines() (out []panelLine, chosen int) {
	var cites []string
	if it := m.st.Index.Get(m.selected.target); it != nil && m.kind() == itemRow {
		cites = it.Cites
	}
	kind := ""
	for n, r := range catalogRecords(m.st.Index) {
		if r.Kind != kind {
			kind = r.Kind
			out = append(out, panelLine{text: prose.Heading(kind), role: "heading"})
		}
		cursor, check, retired := " ", " ", ""
		if n == m.catalogAt {
			cursor, chosen = ">", len(out)
		}
		if slices.Contains(cites, r.ID) {
			check = "x"
		}
		if r.Status == "retired" {
			retired = "  retired"
		}
		out = append(out, panelLine{text: cursor + " [" + check + "] " + r.ID + "  " + r.Title + retired, role: "normal"})
	}
	if out == nil {
		out = []panelLine{{text: "no catalog records", role: "normal"}}
	}
	return out, chosen
}

func (m *Model) catalogKey(k string) {
	records := catalogRecords(m.st.Index)
	m.catalogAt = max(0, min(m.catalogAt, len(records)-1))
	switch k {
	case "C", "q", "esc":
		m.mode = normalMode
		m.say("")
	case "j", "down":
		m.catalogAt = min(m.catalogAt+1, max(0, len(records)-1))
	case "k", "up":
		m.catalogAt = max(0, m.catalogAt-1)
	case "space":
		switch {
		case m.selected == (rowID{}):
			m.say("no item selected")
		case m.kind() != itemRow:
			m.say("selected row is not an item")
		case len(records) == 0:
			m.say("no catalog records")
		default:
			m.accept(m.toggleCite(m.selected.target, records[m.catalogAt].ID))
		}
	}
	m.refresh()
}

// toggleCite cites the record on the item, or uncites it if it is cited.
func (m *Model) toggleCite(target, record string) result {
	return m.write(func(st *store.State, begin func() error) (result, error) {
		it := st.Index.Get(target)
		if it == nil {
			return info("no item selected"), nil
		}
		change, verb := ops.CatalogCite, " cited "
		if slices.Contains(it.Cites, record) {
			change, verb = ops.CatalogUncite, " uncited "
		}
		if err := begin(); err != nil {
			return result{}, err
		}
		_, err := change(st, target, []string{record})
		return success(target + verb + record), err
	})
}

func (m *Model) drawCatalog(c *canvas, visible int) {
	c.put(0, 0, "Catalog: j/k or arrows choose, Space cite/uncite, C, q or Esc close", role("heading"), wholeLine)
	lines, chosen := m.catalogLines()
	top := max(0, chosen-visible+1)
	for n := 0; n < visible && top+n < len(lines); n++ {
		line := lines[top+n]
		c.put(n+1, 0, line.text, selectable(line.role, top+n == chosen, true), wholeLine)
	}
}
