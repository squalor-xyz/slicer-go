package tui

// The detail pane: what it shows for a row, and which lines can be edited.

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/graph"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/prose"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/queries"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// field is an item field the pane edits: its label, the key ops.SetFieldsMany
// takes, the text the pane shows, and the value an edited text stands for.
type field struct {
	label, key string
	current    func(*model.Item) string
	parse      func(key, body string) (any, error)
}

// csvValue reads a comma-separated list, dropping blank entries.
func csvValue(_, body string) (any, error) {
	out := []string{}
	for _, part := range strings.Split(body, ",") {
		if part = pytext.Strip(part); part != "" {
			out = append(out, part)
		}
	}
	return out, nil
}

func textValue(_, body string) (any, error) { return pytext.Strip(body), nil }

// scoreValue is a number; ops checks its range.
func scoreValue(key, body string) (any, error) {
	text := pytext.Strip(body)
	n, err := strconv.Atoi(text)
	if err != nil {
		return nil, &serr.SlicerError{Code: "state",
			Message: fmt.Sprintf("%s must be a number 1-3, not %s", key, pytext.Repr(text))}
	}
	return n, nil
}

// effortValue is blank for no effort.
func effortValue(key, body string) (any, error) {
	if pytext.Strip(body) == "" {
		return nil, nil
	}
	return scoreValue(key, body)
}

func listText(values []string) string { return strings.Join(values, ", ") }

func intText(n *int) string {
	if n == nil {
		return ""
	}
	return strconv.Itoa(*n)
}

// fields are the editable fields in pane order.
var fields = []field{
	{"title", "title", func(it *model.Item) string { return it.Title }, textValue},
	{"size", "size", func(it *model.Item) string { return valueText(it.Size) }, textValue},
	{"trees", "trees", func(it *model.Item) string { return listText(it.Trees) }, csvValue},
	{"findings", "findings", func(it *model.Item) string { return valueText(it.Findings) }, textValue},
	{"depends", "depends_on", func(it *model.Item) string { return listText(it.DependsOn) }, csvValue},
	{"importance", "importance", func(it *model.Item) string { return strconv.Itoa(it.Importance) }, scoreValue},
	{"urgency", "urgency", func(it *model.Item) string { return strconv.Itoa(it.Urgency) }, scoreValue},
	{"effort", "effort", func(it *model.Item) string { return intText(it.Effort) }, effortValue},
	{"short title", "short_title", func(it *model.Item) string { return valueText(it.ShortTitle) }, textValue},
	{"release target", "pass_key", func(it *model.Item) string { return it.PassKey }, textValue},
	{"wave", "wave", func(it *model.Item) string { return intText(it.Wave) }, textValue},
	{"flags", "flags", func(it *model.Item) string { return listText(it.Flags) }, csvValue},
}

// labelWidth is the width of the label column in the detail pane.
const labelWidth = 16

func labelled(label, value string) string { return padRight(label, labelWidth) + value }

type entryKind int

const (
	proseEntry entryKind = iota + 1
	fieldEntry
	leadEntry
	boundaryEntry
	sectionEntry
	noteEntry
	newNoteEntry
	newItemEntry
	wizardEntry // a section of the wizard's draft; never written by apply
)

// entry is one thing the editor can open: a field, a block of a slice, a note
// or a prose block.
type entry struct {
	kind         entryKind
	target, name string
	body         string
	// noteID names a note by id, not by position: another writer may change
	// the list while the editor is open.
	noteID string
}

type panelLine struct {
	text  string
	entry int // the entry the line belongs to, or -1
	role  string
}

func plain(text string) panelLine        { return panelLine{text, -1, "normal"} }
func styled(text, role string) panelLine { return panelLine{text, -1, role} }
func (p panelLine) at(n int) panelLine   { p.entry = n; return p }

func isProse(st *store.State, target string) bool {
	_, ok := proseText(st, target)
	return ok
}

func proseText(st *store.State, ref string) (string, bool) {
	for _, block := range prose.Blocks(st.Index) {
		if block.Ref == ref {
			return block.Text, true
		}
	}
	return "", false
}

// errorLine is the first line of an error with the state directory dropped from
// its paths, so the reason is not cut off at the pane's edge.
func errorLine(st *store.State, err error) panelLine {
	text := strings.ReplaceAll(err.Error(), st.Dir()+string(os.PathSeparator), "")
	text, _, _ = strings.Cut(filepath.ToSlash(text), "\n")
	return styled(text, "error")
}

// entries are what the detail pane offers for editing: the item's fields, then
// its slice's blocks, then its notes. Fields are editable before an item is
// promoted.
func entries(st *store.State, target string) []entry {
	if text, ok := proseText(st, target); ok {
		return []entry{{kind: proseEntry, target: target, name: target, body: text}}
	}
	it := st.Index.Get(target)
	if it == nil {
		return nil
	}
	var out []entry
	for _, f := range fields {
		out = append(out, entry{kind: fieldEntry, target: target, name: f.label, body: f.current(it)})
	}
	if sl, ok, err := st.Slices.Get(target); err == nil && ok {
		out = append(out,
			entry{kind: leadEntry, target: target, name: "lead", body: strings.Join(sl.Lead, "\n\n")},
			entry{kind: boundaryEntry, target: target, name: "boundary", body: sl.Boundary})
		for _, s := range sl.Sections {
			out = append(out, entry{kind: sectionEntry, target: target, name: s.Heading, body: s.Body})
		}
	}
	for i, note := range it.NoteRecords {
		out = append(out, entry{kind: noteEntry, target: target, name: "note " + strconv.Itoa(i+1), body: note.Text, noteID: note.ID})
	}
	return append(out, entry{kind: newNoteEntry, target: target, name: "add a note"})
}

// detailLines is the Details pane: plain context lines, plus lines tagged with
// their entry.
func detailLines(st *store.State, target string, elsewhere map[string][]queries.Sibling) []panelLine {
	if text, ok := proseText(st, target); ok {
		out := []panelLine{styled(target, "heading"), plain("")}
		for _, line := range strings.Split(text, "\n") {
			out = append(out, plain(line).at(0))
		}
		return out
	}
	it := st.Index.Get(target)
	if it == nil {
		return []panelLine{plain("(no such item)")}
	}
	cfg := st.Config
	known := graph.NewLookup(st.Index)
	status := queries.DisplayedStatus(cfg, it, elsewhere[it.ID])
	orDash := func(text string) string {
		if text == "" {
			return "-"
		}
		return text
	}
	out := []panelLine{
		styled(it.ID+"  "+it.Title, "heading"),
		plain(""),
		styled(labelled("status", cfg.StatusLabel(status)),
			statusRole(status, len(graph.Pending(st.Index, known, it, cfg)) > 0, cfg)),
		plain(labelled("claim", orDash(it.ClaimOwner))),
	}
	for n, f := range fields {
		role := "field"
		if f.label == "importance" && it.Importance == 3 || f.label == "urgency" && it.Urgency == 3 {
			role = "priority"
		}
		out = append(out, styled(labelled(f.label, orDash(f.current(it))), role).at(n))
	}
	// Read-only context: recorded by slicer, not edited here.
	citesOnly := *it
	citesOnly.Parent = ""
	cites := strings.TrimPrefix(render.HeaderLines(st.Index, &citesOnly), "Cites: ")
	scoreRole := "normal"
	if it.Importance == 3 || it.Urgency == 3 {
		scoreRole = "priority"
	}
	out = append(out,
		plain(labelled("group", orDash(it.Group))),
		plain(labelled("attempts", strconv.Itoa(it.Attempts))),
		plain(labelled("discovered from", orDash(it.DiscoveredFrom))),
		plain(labelled("parent", orDash(it.Parent))),
		plain(labelled("cites", orDash(cites))),
		styled(labelled("score", strconv.Itoa(it.Score())+" ("+it.Quadrant()+")"), scoreRole),
		plain(""))

	// block appends a heading and body lines, all tagged with one entry.
	block := func(n int, heading string, body []string) {
		out = append(out, styled(heading, "heading").at(n))
		for _, line := range body {
			out = append(out, plain(line).at(n))
		}
	}
	next := len(fields)
	sl, ok, err := st.Slices.Get(target)
	switch {
	case err != nil:
		out = append(out, errorLine(st, err))
	case !ok:
		out = append(out, plain("(no slice yet - press n to promote)"))
	default:
		var lead []string
		for _, paragraph := range sl.Lead {
			lead = append(lead, strings.Split(paragraph, "\n")...)
			lead = append(lead, "")
		}
		if len(sl.Lead) == 0 {
			lead = []string{""}
		}
		block(next, "Lead", lead)
		block(next+1, "Scope boundary", append(strings.Split(sl.Boundary, "\n"), ""))
		next += 2
		for _, s := range sl.Sections {
			block(next, "## "+s.Heading, append(strings.Split(s.Body, "\n"), ""))
			next++
		}
	}
	// Notes live on any item: `e` edits one (empty retracts it), the last line
	// adds one.
	out = append(out, plain(""), styled("Notes", "heading"))
	for i, note := range it.RenderedNotes() {
		role := "normal"
		if it.NoteRecords[i].Retracted() {
			role = "dim"
		}
		for _, line := range strings.Split(note, "\n") {
			out = append(out, styled(line, role).at(next))
		}
		out = append(out, plain("").at(next))
		next++
	}
	return append(out, plain("+ add a note").at(next))
}

// depsLines is the data behind `slicer deps ID`, with what blocks it and any
// open slivers.
func depsLines(st *store.State, target string) []panelLine {
	it := st.Index.Get(target)
	if it == nil {
		return []panelLine{plain("(no such item)")}
	}
	known := graph.NewLookup(st.Index)
	blocked := graph.Pending(st.Index, known, it, st.Config)
	waiting := map[string]bool{}
	for _, id := range blocked {
		waiting[id] = true
	}
	var waitsOn []string
	for _, id := range it.DependsOn {
		if waiting[id] {
			id += " (blocked)"
		}
		waitsOn = append(waitsOn, id)
	}
	joined := func(label string, ids []string) string {
		if len(ids) == 0 {
			return labelled(label, "-")
		}
		return labelled(label, listText(ids))
	}
	role := "normal"
	if len(blocked) > 0 {
		role = "blocked"
	}
	out := []panelLine{
		styled(it.ID+"  "+it.DisplayTitle(), "heading"),
		plain(""),
		plain(joined("waits on", waitsOn)),
		styled(joined("blocked by", blocked), role),
		plain(joined("depended on by", graph.Dependents(st.Index)[target])),
	}
	if held := graph.OpenSlivers(st.Index, it, st.Config.SettledStatuses()); len(held) > 0 {
		out = append(out, plain(joined("held by slivers", held)))
	}
	return out
}

// historyLines is the item's history, newest first, as `slicer log --item`
// prints it. A damaged log must not end the session: it says why.
func historyLines(st *store.State, target string) []panelLine {
	history, err := st.History()
	if err != nil {
		return []panelLine{errorLine(st, err)}
	}
	var out []panelLine
	for _, e := range model.NewestFirst(history) {
		if e.Item == target {
			out = append(out, plain(e.Text()))
		}
	}
	if len(out) == 0 {
		return []panelLine{plain("no history for " + target)}
	}
	return out
}
