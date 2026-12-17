// Package roles is the Go port of Python src/slicer/roles.py: the
// slice-relay role matrix as versioned data. Each row names a role, the slice
// conditions it applies to, and the agent, vendor, model and reasoning effort
// that run it; rules are short texts. The matrix is state in
// .slicer/relay-roles.json, changed only through the relay-roles commands
// (internal/ops); RELAY-ROLES.md under .slicer/render/ is generated from it.
// This package does no I/O and reads nothing from the environment.
package roles

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
)

// Version is the relay-roles schema this build writes (Python
// ROLES_VERSION). 2 added when.sliver; 3 added the orchestrator role. A
// version 1 or 2 file loads unchanged and the next write stamps 3; a newer
// file is refused with code schema_too_new.
const Version = 3

// Names are the roles a matrix row may name, in the order recommend reports
// them (Python ROLE_NAMES).
var Names = []string{"implementer", "reviewer", "gate", "architect", "orchestrator"}

// LedgerOnly are the roles the relay ledger records that no matrix row runs.
var LedgerOnly = []string{"ui", "spec-check"}

// Scores are the values of the effort, importance and urgency conditions.
var Scores = []int{1, 2, 3}

// EmptyCell stands in for an empty cell in the Markdown and recommend text.
const EmptyCell = "-"

// sizeOrder are the conventional sizes, which sort before the rest.
var sizeOrder = []string{"S", "M", "L"}

func corrupt(format string, args ...any) error {
	return &serr.SlicerError{Code: "corrupt", Message: fmt.Sprintf(format, args...)}
}

// NormalizeSizes de-duplicates sizes in a stable order: S, M and L first,
// then the rest by text.
func NormalizeSizes(values []string) []string {
	out := []string{}
	for _, v := range values {
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	rank := func(v string) int {
		if i := slices.Index(sizeOrder, v); i >= 0 {
			return i
		}
		return len(sizeOrder)
	}
	slices.SortStableFunc(out, func(a, b string) int {
		if ra, rb := rank(a), rank(b); ra != rb {
			return ra - rb
		}
		return strings.Compare(a, b)
	})
	return out
}

// When is the slice conditions a row applies to. An empty list or a nil flag
// matches anything.
type When struct {
	Size                        []string
	Effort, Importance, Urgency []int
	WellSpecified               *bool
	// Split is true for a part of a split slice, false for a whole one.
	Split *bool
	// Sliver is true for a sliver (an item with a parent), false for any
	// other item.
	Sliver *bool
}

func flagValue(b *bool) jsonio.Value {
	if b == nil {
		return jsonio.Null{}
	}
	return jsonio.Bool(*b)
}

func intsValue(ns []int) jsonio.Array {
	out := jsonio.Array{}
	for _, n := range ns {
		out = append(out, jsonio.Int(n))
	}
	return out
}

func textsValue(ss []string) jsonio.Array {
	out := jsonio.Array{}
	for _, s := range ss {
		out = append(out, jsonio.String(s))
	}
	return out
}

// ToDict is the conditions' JSON form, keys in Python's order.
func (w When) ToDict() jsonio.Object {
	return jsonio.Object{
		{Key: "size", Value: textsValue(w.Size)},
		{Key: "effort", Value: intsValue(w.Effort)},
		{Key: "importance", Value: intsValue(w.Importance)},
		{Key: "urgency", Value: intsValue(w.Urgency)},
		{Key: "well_specified", Value: flagValue(w.WellSpecified)},
		{Key: "split", Value: flagValue(w.Split)},
		{Key: "sliver", Value: flagValue(w.Sliver)},
	}
}

// Clone copies the conditions, sharing nothing with w.
func (w When) Clone() When {
	cp := func(b *bool) *bool {
		if b == nil {
			return nil
		}
		v := *b
		return &v
	}
	return When{Size: slices.Clone(w.Size), Effort: slices.Clone(w.Effort), Importance: slices.Clone(w.Importance),
		Urgency: slices.Clone(w.Urgency), WellSpecified: cp(w.WellSpecified), Split: cp(w.Split), Sliver: cp(w.Sliver)}
}

// Matches reports whether every condition holds for item and the two
// answers the caller gives. A nonempty list must hold the item's value, so
// an item with no size or effort matches only rows that name none. A sliver
// is an item with a parent, read from the item itself.
func (w When) Matches(item *model.Item, wellSpecified, split bool) bool {
	if w.WellSpecified != nil && *w.WellSpecified != wellSpecified {
		return false
	}
	if w.Split != nil && *w.Split != split {
		return false
	}
	if w.Sliver != nil && *w.Sliver != IsSliver(item) {
		return false
	}
	if len(w.Size) > 0 {
		size, ok := itemSize(item)
		if !ok || !slices.Contains(w.Size, size) {
			return false
		}
	}
	if len(w.Effort) > 0 && (item.Effort == nil || !slices.Contains(w.Effort, *item.Effort)) {
		return false
	}
	if len(w.Importance) > 0 && !slices.Contains(w.Importance, item.Importance) {
		return false
	}
	if len(w.Urgency) > 0 && !slices.Contains(w.Urgency, item.Urgency) {
		return false
	}
	return true
}

// itemSize is the item's size as text; a stored size that is not text
// equals no condition value, as in Python.
func itemSize(item *model.Item) (string, bool) {
	switch v := item.Size.(type) {
	case nil:
		return "", true
	case jsonio.String:
		return string(v), true
	}
	return "", false
}

// IsSliver reports whether the item was carved from a larger slice, which
// its parent records.
func IsSliver(item *model.Item) bool { return item.Parent != "" }

func either(values []string) string {
	if len(values) == 1 {
		return values[0]
	}
	return strings.Join(values[:len(values)-1], ", ") + " or " + values[len(values)-1]
}

func intTexts(ns []int) []string {
	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = strconv.Itoa(n)
	}
	return out
}

// Describe is the When cell, generated from the conditions.
func (w When) Describe() string {
	var parts []string
	word := func(b *bool, yes, no string) {
		if b == nil {
			return
		}
		if *b {
			parts = append(parts, yes)
		} else {
			parts = append(parts, no)
		}
	}
	word(w.WellSpecified, "well specified", "not well specified")
	word(w.Split, "split part", "whole slice")
	word(w.Sliver, "sliver", "not a sliver")
	for _, c := range []struct {
		label  string
		values []string
	}{
		{"effort", intTexts(w.Effort)}, {"size", w.Size},
		{"importance", intTexts(w.Importance)}, {"urgency", intTexts(w.Urgency)},
	} {
		if len(c.values) > 0 {
			parts = append(parts, c.label+" "+either(c.values))
		}
	}
	if len(parts) == 0 {
		return "every slice"
	}
	return strings.Join(parts, ", ")
}

// Row is one role, when it applies, and who runs it. Reasoning is free text
// such as low, medium, high or xhigh.
type Row struct {
	ID, Role                              string
	When                                  When
	Agent, Vendor, Model, Reasoning, Note string
}

// ToDict is the row's JSON form, keys in Python's order.
func (r *Row) ToDict() jsonio.Object {
	return jsonio.Object{
		{Key: "id", Value: jsonio.String(r.ID)},
		{Key: "role", Value: jsonio.String(r.Role)},
		{Key: "when", Value: r.When.ToDict()},
		{Key: "agent", Value: jsonio.String(r.Agent)},
		{Key: "vendor", Value: jsonio.String(r.Vendor)},
		{Key: "model", Value: jsonio.String(r.Model)},
		{Key: "reasoning", Value: jsonio.String(r.Reasoning)},
		{Key: "note", Value: jsonio.String(r.Note)},
	}
}

// Rule is one short rule text.
type Rule struct{ ID, Text string }

// ToDict is the rule's JSON form.
func (r *Rule) ToDict() jsonio.Object {
	return jsonio.Object{{Key: "id", Value: jsonio.String(r.ID)}, {Key: "text", Value: jsonio.String(r.Text)}}
}

// Matrix is the rows, the rules and the counters that keep their ids from
// being reused.
type Matrix struct {
	Rows              []*Row
	Rules             []*Rule
	NextRow, NextRule int
	Version           int
}

// ToDict is the matrix's JSON form, keys in Python's order.
func (m *Matrix) ToDict() jsonio.Object {
	rows, rules := jsonio.Array{}, jsonio.Array{}
	for _, r := range m.Rows {
		rows = append(rows, r.ToDict())
	}
	for _, r := range m.Rules {
		rules = append(rules, r.ToDict())
	}
	return jsonio.Object{
		{Key: "version", Value: jsonio.Int(m.Version)},
		{Key: "rows", Value: rows},
		{Key: "rules", Value: rules},
		{Key: "next_row", Value: jsonio.Int(m.NextRow)},
		{Key: "next_rule", Value: jsonio.Int(m.NextRule)},
	}
}

// Clone is a deep copy, as Python's RoleMatrix.from_dict(m.to_dict()).
func (m *Matrix) Clone() *Matrix {
	out := &Matrix{NextRow: m.NextRow, NextRule: m.NextRule, Version: Version}
	for _, r := range m.Rows {
		cp := *r
		cp.When = r.When.Clone()
		out.Rows = append(out.Rows, &cp)
	}
	for _, r := range m.Rules {
		cp := *r
		out.Rules = append(out.Rules, &cp)
	}
	return out
}

// Row returns the row with id, or code unknown_role_row.
func (m *Matrix) Row(id string) (*Row, error) {
	for _, r := range m.Rows {
		if r.ID == id {
			return r, nil
		}
	}
	return nil, &serr.SlicerError{Code: "unknown_role_row",
		Message: "no such relay role row: " + id + "; `slicer relay-roles show` lists them"}
}

// Rule returns the rule with id, or code unknown_role_rule.
func (m *Matrix) Rule(id string) (*Rule, error) {
	for _, r := range m.Rules {
		if r.ID == id {
			return r, nil
		}
	}
	return nil, &serr.SlicerError{Code: "unknown_role_rule",
		Message: "no such relay role rule: " + id + "; `slicer relay-roles show` lists them"}
}

// Revision is twelve hex digits that name this exact matrix: rows, rules,
// their order and both counters (sha256 of its JSON as written).
func Revision(m *Matrix) string {
	data, err := jsonio.Encode(m.ToDict())
	if err != nil {
		// A matrix holds only strings, ints, bools and nulls; it always encodes.
		panic(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])[:12]
}

// RequireMatrix is the missing-matrix refusal (code no_relay_roles) the
// read-only commands share; path names the file.
func RequireMatrix(m *Matrix, path string) (*Matrix, error) {
	if m == nil {
		return nil, &serr.SlicerError{Code: "no_relay_roles",
			Message: path + " does not exist; run `slicer relay-roles init` to write the example matrix"}
	}
	return m, nil
}

// capitalize is Python's str.capitalize for a role name.
func capitalize(s string) string {
	if s == "" {
		return s
	}
	r := []rune(strings.ToLower(s))
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

func cell(text string) string {
	if text == "" {
		return EmptyCell
	}
	return strings.ReplaceAll(text, "|", `\|`)
}

// RenderMarkdown is the matrix as Markdown, without the generated banner.
// level is the depth of the title heading: at 1 the text has a title, deeper
// it is a section with its headings one level below level.
func RenderMarkdown(m *Matrix, level int) string {
	mark := strings.Repeat("#", level+1)
	var lines []string
	if level == 1 {
		lines = append(lines, "# Relay roles", "")
	}
	lines = append(lines, mark+" Matrix", "")
	if len(m.Rows) > 0 {
		lines = append(lines,
			"| ID | Role | When | Agent | Vendor | Model | Reasoning | Note |",
			"| --- | --- | --- | --- | --- | --- | --- | --- |")
		for _, r := range m.Rows {
			cells := []string{r.ID, capitalize(r.Role), r.When.Describe(), r.Agent, r.Vendor, r.Model, r.Reasoning, r.Note}
			for i, c := range cells {
				cells[i] = cell(c)
			}
			lines = append(lines, "| "+strings.Join(cells, " | ")+" |")
		}
	} else {
		lines = append(lines, "No rows.")
	}
	lines = append(lines, "", mark+" Rules", "")
	if len(m.Rules) > 0 {
		for _, r := range m.Rules {
			lines = append(lines, "- "+r.ID+": "+r.Text)
		}
	} else {
		lines = append(lines, "No rules.")
	}
	return strings.Join(lines, "\n") + "\n"
}

func yes() *bool { b := true; return &b }
func no() *bool  { b := false; return &b }

// Skeleton is the example matrix `relay-roles init` writes: the default lineup, with no Grok
// row. Implementers come in three kinds of row: slivers (r1-r3), parts of a split slice (r4-r6)
// and whole slices (r7-r9). Each kind runs Claude haiku high first, then Codex terra high, then
// Claude sonnet high as the fallback. For a whole slice, haiku (r7) runs first only when the
// slice is well specified; otherwise terra (r8) leads. Reviewer: Claude opus medium for every
// slice (r10), the UI pass (r11) for a slice that touches the UI, and the spec check on sonnet
// medium (r12). Gate: Claude opus medium (r13). Architect: Claude opus high, size L only (r14).
// Orchestrator: Claude opus high (r15), with Codex sol as the alternate (r16). Nothing here
// assumes a vendor is installed: every row is written, and rule u9 sends a role to its next
// matching row when a row's agent is missing. Rows and rules are numbered from firstRow and
// firstRule, so a replaced matrix never hands an id out again.
func Skeleton(firstRow, firstRule int) *Matrix {
	// ruleID names the rule at index i of texts, as the Rules loop numbers it.
	ruleID := func(i int) string { return "u" + strconv.Itoa(firstRule+i) }
	row := func(n int, role, model, reasoning string, when When, note, agent, vendor string) *Row {
		return &Row{ID: "r" + strconv.Itoa(firstRow+n-1), Role: role, When: when, Agent: agent, Vendor: vendor,
			Model: model, Reasoning: reasoning, Note: note}
	}
	claude := func(n int, role, model, reasoning string, when When, note string) *Row {
		return row(n, role, model, reasoning, when, note, "Claude Code", "Claude")
	}
	terra := func(n int, reasoning string, when When, note string) *Row {
		return row(n, "implementer", "gpt-6.1-terra", reasoning, when, note, "Codex", "OpenAI")
	}
	rows := []*Row{
		claude(1, "implementer", "haiku", "high", When{Sliver: yes()}, "per sliver, first choice"),
		terra(2, "high", When{Sliver: yes()}, "per sliver, second choice"),
		claude(3, "implementer", "sonnet", "high", When{Sliver: yes()}, "per sliver, fallback"),
		claude(4, "implementer", "haiku", "high", When{Split: yes()}, "per part of a split slice, first choice"),
		terra(5, "high", When{Split: yes()}, "per part of a split slice, second choice"),
		claude(6, "implementer", "sonnet", "high", When{Split: yes()}, "per part of a split slice, fallback"),
		claude(7, "implementer", "haiku", "high", When{WellSpecified: yes(), Split: no(), Sliver: no()},
			"well-specified whole slice, first choice"),
		terra(8, "high", When{Split: no(), Sliver: no()}, "whole slice, second choice"),
		claude(9, "implementer", "sonnet", "high", When{Split: no(), Sliver: no()}, "whole slice, fallback"),
		claude(10, "reviewer", "opus", "medium", When{}, "reviewer, every slice"),
		claude(11, "reviewer", "opus", "medium", When{}, "UI pass, only for a slice that touches the UI ("+ruleID(9)+")"),
		claude(12, "reviewer", "sonnet", "medium", When{}, "spec check ("+ruleID(10)+"); not a reviewer fallback"),
		claude(13, "gate", "opus", "medium", When{}, "gate, every slice"),
		claude(14, "architect", "opus", "high", When{Size: []string{"L"}}, "size L only"),
		claude(15, "orchestrator", "opus", "high", When{}, "default orchestrator"),
		row(16, "orchestrator", "gpt-6.1-sol", "high", When{}, "alternate orchestrator", "Codex", "OpenAI"),
	}
	texts := []string{
		"A reviewer never wrote code in the slice it reviews.",
		"Rows for any role may be selected across vendors, automatically or by the owner; " +
			ruleID(0) + " still holds, so nobody who wrote code in a slice reviews or gates it.",
		"Roles on the orchestrator's own agent run as subagents; a role on another agent " +
			"runs headless in the slice worktree with the same brief.",
		"\"well specified\" means the slice names its files, failing tests, implementation " +
			"steps and checks, and needs no open owner decision.",
		"Split a slice only into parts with disjoint files and their own tests; a slice too " +
			"big for one implementer is two slices or a slivered slice.",
		"Sliver a slice only at effort 1, or at effort 2 when every sliver is effort 1; " +
			"never at effort 3.",
		"Slivers with disjoint files and their own tests may run in parallel, at most 3 at " +
			"once; the rest run in order.",
		"A sliver, split part or whole slice that fails its gate twice, or whose diff falls short of " +
			"the orchestrator's check, moves to the next implementer row that matches it (haiku high, then " +
			"terra high, then sonnet high); it never moves down.",
		"A row whose agent is not installed is skipped; the role takes its next matching row.",
		"A slice that touches the project's user interface (its UI code, its UI documentation, or the " +
			"golden views of either) also runs the UI pass row as its own role, in parallel with the " +
			"reviewer and not instead of it. The UI pass edits nothing; it sends suggested design edits to " +
			"the orchestrator for the implementer, and the gate still decides.",
		"The spec check before a slice or a wave runs the spec-check row: one read-only pass over each " +
			"slice's spec. The UI-pass and spec-check rows are reviewer rows with notes, never a fallback of " +
			"the reviewer or the gate; " + ruleID(0) + " does not bind the spec check, which writes no code.",
	}
	m := &Matrix{Rows: rows, NextRow: firstRow + len(rows), NextRule: firstRule + len(texts), Version: Version}
	for i, text := range texts {
		m.Rules = append(m.Rules, &Rule{ID: "u" + strconv.Itoa(firstRule+i), Text: text})
	}
	return m
}

// Pick is one role's resolved row, why it was chosen (override,
// preferred_agent, matrix_order or unmatched), and every other row that
// matches the slice, in matrix order.
type Pick struct {
	Role         string
	Row          *Row
	Alternatives []*Row
	SelectedBy   string
}

// ToDict is the pick's JSON form.
func (p Pick) ToDict() jsonio.Object {
	var row jsonio.Value = jsonio.Null{}
	if p.Row != nil {
		row = p.Row.ToDict()
	}
	alts := jsonio.Array{}
	for _, r := range p.Alternatives {
		alts = append(alts, r.ToDict())
	}
	return jsonio.Object{
		{Key: "role", Value: jsonio.String(p.Role)},
		{Key: "row", Value: row},
		{Key: "alternatives", Value: alts},
		{Key: "selected_by", Value: jsonio.String(p.SelectedBy)},
	}
}

func badField(format string, args ...any) error {
	return &serr.SlicerError{Code: "bad_role_field", Message: fmt.Sprintf(format, args...)}
}

// Selection names the row a role must use (--select ROLE=ROW_ID).
type Selection struct{ Role, RowID string }

func selected(sel []Selection, role string) (string, bool) {
	for _, s := range sel {
		if s.Role == role {
			return s.RowID, true
		}
	}
	return "", false
}

// ParseSelectors reads ROLE=ROW_ID selectors, at most one per role, in the
// order given. A bad one is code bad_role_field.
func ParseSelectors(values []string) ([]Selection, error) {
	var out []Selection
	for _, value := range values {
		role, rowID, sep := strings.Cut(value, "=")
		role, rowID = pytext.Strip(role), pytext.Strip(rowID)
		if !sep || role == "" || rowID == "" {
			return nil, badField("selector %s is not ROLE=ROW_ID, such as implementer=r9; "+
				"`slicer relay-roles show` lists the row ids", pytext.Repr(value))
		}
		if !slices.Contains(Names, role) {
			return nil, badField("selector %s names role %s, which is not one of %s",
				pytext.Repr(value), pytext.Repr(role), strings.Join(Names, ", "))
		}
		if prev, ok := selected(out, role); ok {
			return nil, badField("role %s is selected twice (%s and %s); give one --select per role", role, prev, rowID)
		}
		out = append(out, Selection{role, rowID})
	}
	return out, nil
}

func rowIDs(rows []*Row) string {
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	return strings.Join(ids, ", ")
}

// checkSelection returns the row an override names, once it is a row of role
// that matches the slice.
func checkSelection(m *Matrix, role, rowID string, eligible []*Row) (*Row, error) {
	row, err := m.Row(rowID)
	if err != nil {
		return nil, err
	}
	tail := "no " + role + " row matches this slice"
	if row.Role != role {
		if len(eligible) > 0 {
			tail = "the " + role + " rows that match this slice are " + rowIDs(eligible)
		}
		return nil, badField("row %s has role %s, not %s; %s", row.ID, row.Role, role, tail)
	}
	if !slices.Contains(eligible, row) {
		if len(eligible) > 0 {
			tail = "the " + role + " rows that match are " + rowIDs(eligible)
		}
		return nil, badField("%s row %s does not match this slice (it applies to %s); %s",
			role, row.ID, row.When.Describe(), tail)
	}
	return row, nil
}

// Resolve returns, for each role in Names order, the row to use and the
// rows that could have been. A row is eligible when its conditions match the
// slice. A selection for a role wins and must be an eligible row of that
// role; otherwise the first eligible row on preferAgent (nil for none,
// compared stripped and casefolded) wins; otherwise the first eligible row
// in matrix order. Every other eligible row is an alternative. Resolve reads
// only its arguments: nothing from the environment, so the harness a relay
// was launched from has no effect.
func Resolve(m *Matrix, item *model.Item, wellSpecified, split bool, preferAgent *string, sel []Selection) ([]Pick, error) {
	var preferred *string
	if preferAgent != nil {
		p := pytext.Casefold(pytext.Strip(*preferAgent))
		if p == "" {
			return nil, badField("--prefer-agent is blank; name an agent such as one in `relay-roles show`")
		}
		preferred = &p
	}
	for _, s := range sel {
		if !slices.Contains(Names, s.Role) {
			return nil, badField("role %s is not one of %s", pytext.Repr(s.Role), strings.Join(Names, ", "))
		}
	}
	var picks []Pick
	for _, role := range Names {
		var eligible []*Row
		for _, r := range m.Rows {
			if r.Role == role && r.When.Matches(item, wellSpecified, split) {
				eligible = append(eligible, r)
			}
		}
		var chosen *Row
		by := "unmatched"
		if rowID, ok := selected(sel, role); ok {
			row, err := checkSelection(m, role, rowID, eligible)
			if err != nil {
				return nil, err
			}
			chosen, by = row, "override"
		} else {
			if preferred != nil {
				for _, r := range eligible {
					if pytext.Casefold(pytext.Strip(r.Agent)) == *preferred {
						chosen = r
						break
					}
				}
				by = "preferred_agent"
			}
			if chosen == nil && len(eligible) > 0 {
				chosen, by = eligible[0], "matrix_order"
			}
		}
		if chosen == nil {
			by = "unmatched"
		}
		alts := []*Row{}
		for _, r := range eligible {
			if r != chosen {
				alts = append(alts, r)
			}
		}
		picks = append(picks, Pick{Role: role, Row: chosen, Alternatives: alts, SelectedBy: by})
	}
	return picks, nil
}

func rowCells(r *Row) string {
	cells := []string{r.ID, r.Agent, r.Vendor, r.Model, r.Reasoning}
	for i, c := range cells {
		if c == "" {
			cells[i] = EmptyCell
		}
	}
	return strings.Join(cells, "  ")
}

// RecommendLines is a role's selected row and why, then its alternatives
// indented below it.
func RecommendLines(p Pick) []string {
	if p.Row == nil {
		return []string{p.Role + "  (no matching row)"}
	}
	lines := []string{p.Role + "  " + rowCells(p.Row) + "  [" + p.SelectedBy + "]"}
	for _, r := range p.Alternatives {
		lines = append(lines, "  alternative  "+rowCells(r))
	}
	return lines
}
