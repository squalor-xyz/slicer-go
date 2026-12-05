package ops

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/roles"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// The relay role matrix (Python ops.py "relay role matrix"). Every change to
// .slicer/relay-roles.json goes through these. Each checks before it
// changes anything, on a copy of the matrix, so a refused call leaves memory
// and disk as they were. A change is planned first and applied with
// RoleChange.Apply, so the caller writes and renders only when it changes
// something.

// RolesAction is the history action of every matrix edit.
const RolesAction = "relay-roles"

func roleError(code, format string, args ...any) error {
	return &serr.SlicerError{Code: code, Message: fmt.Sprintf(format, args...)}
}

// recordRole writes a matrix edit's history line under relay-roles.ID, or
// relay-roles for init.
func recordRole(st *store.State, suffix, note, from, to string) error {
	item := RolesAction
	if suffix != "" {
		item += "." + suffix
	}
	return Record(st, item, RolesAction, from, to, note, "")
}

// requireRoles is the project's matrix, or code no_relay_roles.
func requireRoles(st *store.State) (*roles.Matrix, error) {
	m, err := st.Roles()
	if err != nil {
		return nil, err
	}
	return roles.RequireMatrix(m, st.RolesPath())
}

func badRoleField(format string, args ...any) error {
	return roleError("bad_role_field", format, args...)
}

func rejectBadRoleText(name string, value *string) error {
	if value != nil && strings.Contains(*value, "\n") {
		return roleError("newline_in_field", "%s cannot contain a newline", name)
	}
	return nil
}

// parseSizes reads free-text sizes: each nonblank single-line value,
// stripped, de-duplicated and ordered.
func parseSizes(values []string) ([]string, error) {
	var sizes []string
	for _, v := range values {
		if err := rejectBadRoleText("size", &v); err != nil {
			return nil, err
		}
		if s := pytext.Strip(v); s != "" {
			sizes = append(sizes, s)
		}
	}
	return roles.NormalizeSizes(sizes), nil
}

var pyIntPattern = regexp.MustCompile(`^[+-]?[0-9]+(_[0-9]+)*$`)

// pyIntText reads text as Python's int(str) reads decimal text.
func pyIntText(s string) (int, bool) {
	s = pytext.Strip(s)
	if !pyIntPattern.MatchString(s) {
		return 0, false
	}
	n, err := strconv.Atoi(strings.ReplaceAll(s, "_", ""))
	return n, err == nil
}

// parseScores reads effort, importance or urgency values: each 1, 2 or 3,
// de-duplicated and sorted.
func parseScores(name string, values []roles.Score) ([]int, error) {
	out := []int{}
	for _, v := range values {
		n, text := v.N, v.Text
		if v.IsText {
			var ok bool
			if n, ok = pyIntText(v.Text); !ok {
				return nil, badRoleField("%s must be 1, 2 or 3, not %s", name, pytext.Repr(v.Text))
			}
			text = strconv.Itoa(n)
		}
		if !slices.Contains(roles.Scores, n) {
			return nil, badRoleField("%s must be 1, 2 or 3, not %s", name, text)
		}
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out, nil
}

func parseYesNoAny(flag, value string) (*bool, error) {
	switch value {
	case "yes":
		b := true
		return &b, nil
	case "no":
		b := false
		return &b, nil
	case "any":
		return nil, nil
	}
	return nil, badRoleField("%s must be yes, no or any, not %s", flag, pytext.Repr(value))
}

// ParseYesNo reads a required yes or no answer, such as recommend --split.
func ParseYesNo(flag, value string) (bool, error) {
	switch value {
	case "yes":
		return true, nil
	case "no":
		return false, nil
	}
	return false, badRoleField("%s must be yes or no, not %s", flag, pytext.Repr(value))
}

func checkRole(role string) error {
	if !slices.Contains(roles.Names, role) {
		return badRoleField("role %s is not one of %s", pytext.Repr(role), strings.Join(roles.Names, ", "))
	}
	return nil
}

func ruleText(text string) (string, error) {
	if pytext.Strip(text) == "" {
		return "", roleError("blank_title", "a rule cannot be blank")
	}
	if err := rejectBadRoleText("rule", &text); err != nil {
		return "", err
	}
	return pytext.Strip(text), nil
}

func allocateRoleID(prefix string, number int, taken func(string) bool) (string, error) {
	id := prefix + strconv.Itoa(number)
	if taken(id) {
		counter := "next_rule"
		if prefix == "r" {
			counter = "next_row"
		}
		return "", roleError("corrupt", "%s (%d) would reuse the existing id %s; relay-roles.json is inconsistent",
			counter, number, id)
	}
	return id, nil
}

// RolesInit writes the example matrix, or, when a matrix exists and
// replaceLegacy is set with the old relay-roles.md present, only removes
// that file. It returns the paths written and removed. The JSON is saved
// before the Markdown file is removed. force replaces a matrix and numbers
// the example from its id counters, so no id is issued twice; a corrupt
// matrix has no counters, so the example starts at r1 and u1.
func RolesInit(st *store.State, force, replaceLegacy bool) (written, removed []string, err error) {
	path := st.RolesPath()
	legacy := filepath.Join(st.Dir(), store.LegacyRolesName)
	info, statErr := os.Stat(path)
	exists := statErr == nil
	if exists && !info.Mode().IsRegular() {
		return nil, nil, roleError("io", "%s is not a file", path)
	}
	legacyInfo, legacyErr := os.Stat(legacy)
	hasLegacy := legacyErr == nil && legacyInfo.Mode().IsRegular()
	if exists && !force {
		if !(replaceLegacy && hasLegacy) {
			return nil, nil, roleError("state", "%s already exists; pass --force to replace it. Nothing was written.", path)
		}
		// The matrix stays; only the file it replaced goes.
		if err := st.DeleteFile(legacy); err != nil {
			return nil, nil, err
		}
		if err := recordRole(st, "", "remove-legacy", "", ""); err != nil {
			return nil, nil, err
		}
		return []string{}, []string{legacy}, nil
	}
	var old *roles.Matrix
	if exists {
		if old, err = st.Roles(); err != nil {
			var se *serr.SlicerError
			if !errors.As(err, &se) || se.Code != "corrupt" {
				return nil, nil, err
			}
			old = nil
		}
	}
	fresh := roles.Skeleton(1, 1)
	if old != nil {
		fresh = roles.Skeleton(old.NextRow, old.NextRule)
	}
	removed = []string{}
	if replaceLegacy && hasLegacy {
		removed = append(removed, legacy)
	}
	st.SetRoles(fresh)
	if err := st.SaveRoles(); err != nil {
		return nil, nil, err
	}
	for _, old := range removed {
		if err := st.DeleteFile(old); err != nil {
			return nil, nil, err
		}
	}
	if err := recordRole(st, "", "init", "", ""); err != nil {
		return nil, nil, err
	}
	return []string{path}, removed, nil
}

// RoleChange is what one planned matrix edit does. Row or Rule is the row or
// rule it touched, as it stands after the edit; Changed says whether it
// changes anything. Apply saves the edited matrix and writes the history
// line.
type RoleChange struct {
	// Op is the history note: add, set, remove, move, rule-add, rule-edit,
	// rule-remove, or the rule-move only a replace derives.
	Op, ID   string
	Row      *roles.Row
	Rule     *roles.Rule
	Changed  bool
	From, To string
	// Names are the fields a set changed, in Python's order.
	Names  []string
	matrix *roles.Matrix
}

func (c *RoleChange) record(st *store.State) error {
	if !c.Changed {
		return nil
	}
	return recordRole(st, c.ID, c.Op, c.From, c.To)
}

// Apply saves the planned matrix and records the change. A change that
// changes nothing writes nothing.
func (c *RoleChange) Apply(st *store.State) error {
	if !c.Changed {
		return nil
	}
	st.SetRoles(c.matrix)
	if err := st.SaveRoles(); err != nil {
		return err
	}
	return c.record(st)
}

// plan runs edit on a copy of the project's matrix.
func plan(st *store.State, edit func(*roles.Matrix) (*RoleChange, error)) (*RoleChange, error) {
	m, err := requireRoles(st)
	if err != nil {
		return nil, err
	}
	work := m.Clone()
	change, err := edit(work)
	if err != nil {
		return nil, err
	}
	change.matrix = work
	return change, nil
}

func textOr(p *string, def string) string {
	if p == nil {
		return def
	}
	return *p
}

// whenFields checks the conditions of fields into when, changing only the
// ones given. orAny reads an empty yes/no/any word as any, as Python's add
// does ("" or "any").
func whenFields(when *roles.When, f roles.Fields, orAny bool) error {
	var err error
	if f.Size != nil {
		if when.Size, err = parseSizes(*f.Size); err != nil {
			return err
		}
	}
	for _, c := range []struct {
		name string
		in   *[]roles.Score
		out  *[]int
	}{{"effort", f.Effort, &when.Effort}, {"importance", f.Importance, &when.Importance}, {"urgency", f.Urgency, &when.Urgency}} {
		if c.in != nil {
			if *c.out, err = parseScores(c.name, *c.in); err != nil {
				return err
			}
		}
	}
	for _, c := range []struct {
		flag string
		in   *string
		out  **bool
	}{{"well-specified", f.WellSpecified, &when.WellSpecified}, {"split", f.Split, &when.Split}, {"sliver", f.Sliver, &when.Sliver}} {
		if c.in == nil {
			continue
		}
		word := *c.in
		if orAny && word == "" {
			word = "any"
		}
		if *c.out, err = parseYesNoAny(c.flag, word); err != nil {
			return err
		}
	}
	return nil
}

func textFields(f roles.Fields) []struct {
	name  string
	value *string
} {
	return []struct {
		name  string
		value *string
	}{{"agent", f.Agent}, {"vendor", f.Vendor}, {"model", f.Model}, {"reasoning", f.Reasoning}, {"note", f.Note}}
}

func matrixAdd(m *roles.Matrix, role string, f roles.Fields) (*RoleChange, error) {
	if err := checkRole(role); err != nil {
		return nil, err
	}
	when := roles.When{Size: []string{}, Effort: []int{}, Importance: []int{}, Urgency: []int{}}
	for _, p := range []**[]roles.Score{&f.Effort, &f.Importance, &f.Urgency} {
		if *p == nil {
			empty := []roles.Score{}
			*p = &empty
		}
	}
	if f.Size == nil {
		empty := []string{}
		f.Size = &empty
	}
	if err := whenFields(&when, f, true); err != nil {
		return nil, err
	}
	for _, t := range textFields(f) {
		if err := rejectBadRoleText(t.name, t.value); err != nil {
			return nil, err
		}
	}
	id, err := allocateRoleID("r", m.NextRow, func(id string) bool { _, err := m.Row(id); return err == nil })
	if err != nil {
		return nil, err
	}
	row := &roles.Row{ID: id, Role: role, When: when, Agent: textOr(f.Agent, ""), Vendor: textOr(f.Vendor, ""),
		Model: textOr(f.Model, ""), Reasoning: textOr(f.Reasoning, ""), Note: textOr(f.Note, "")}
	m.NextRow++
	m.Rows = append(m.Rows, row)
	return &RoleChange{Op: "add", ID: row.ID, Row: row, Changed: true, To: role}, nil
}

// PlanRoleAdd plans a new row with the next id; the counter only moves
// forward. Fields not given take their defaults: no condition, empty text.
func PlanRoleAdd(st *store.State, role string, f roles.Fields) (*RoleChange, error) {
	return plan(st, func(m *roles.Matrix) (*RoleChange, error) { return matrixAdd(m, role, f) })
}

func matrixSet(m *roles.Matrix, id string, role *string, f roles.Fields) (*RoleChange, error) {
	row, err := m.Row(id)
	if err != nil {
		return nil, err
	}
	if role != nil {
		if err := checkRole(*role); err != nil {
			return nil, err
		}
	}
	when := row.When.Clone()
	if err := whenFields(&when, f, false); err != nil {
		return nil, err
	}
	texts := textFields(f)
	for _, t := range texts {
		if err := rejectBadRoleText(t.name, t.value); err != nil {
			return nil, err
		}
	}
	current := map[string]*string{"role": &row.Role, "agent": &row.Agent, "vendor": &row.Vendor,
		"model": &row.Model, "reasoning": &row.Reasoning, "note": &row.Note}
	wanted := append([]struct {
		name  string
		value *string
	}{{"role", role}}, texts...)
	var changed []string
	for _, w := range wanted {
		if w.value != nil && *w.value != *current[w.name] {
			changed = append(changed, w.name)
		}
	}
	var whenChanged []string
	before, after := row.When.ToDict(), when.ToDict()
	for i, member := range after {
		a, _ := jsonio.EncodeCompact(member.Value)
		b, _ := jsonio.EncodeCompact(before[i].Value)
		if string(a) != string(b) {
			whenChanged = append(whenChanged, member.Key)
		}
	}
	if len(changed) == 0 && len(whenChanged) == 0 {
		return &RoleChange{Op: "set", ID: row.ID, Row: row, Changed: false, Names: []string{}}, nil
	}
	for _, w := range wanted {
		if slices.Contains(changed, w.name) {
			*current[w.name] = *w.value
		}
	}
	row.When = when
	changed = append(changed, whenChanged...)
	return &RoleChange{Op: "set", ID: row.ID, Row: row, Changed: true, To: strings.Join(changed, ","), Names: changed}, nil
}

// PlanRoleSet plans a change of only the fields given (role nil keeps the
// role). Names lists the fields that change; none changes nothing.
func PlanRoleSet(st *store.State, id string, role *string, f roles.Fields) (*RoleChange, error) {
	return plan(st, func(m *roles.Matrix) (*RoleChange, error) { return matrixSet(m, id, role, f) })
}

func matrixRemove(m *roles.Matrix, id string) (*RoleChange, error) {
	row, err := m.Row(id)
	if err != nil {
		return nil, err
	}
	m.Rows = slices.DeleteFunc(m.Rows, func(r *roles.Row) bool { return r == row })
	return &RoleChange{Op: "remove", ID: row.ID, Row: row, Changed: true, To: row.Role}, nil
}

// PlanRoleRemove plans dropping a row. Its id is never issued again.
func PlanRoleRemove(st *store.State, id string) (*RoleChange, error) {
	return plan(st, func(m *roles.Matrix) (*RoleChange, error) { return matrixRemove(m, id) })
}

func checkMoveChoice(before *string, last bool) error {
	if (before == nil) == !last {
		return roleError("usage", "choose exactly one of --before or --last")
	}
	return nil
}

func idsOf[T any](items []T, id func(T) string) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = id(it)
	}
	return out
}

func rowID(r *roles.Row) string   { return r.ID }
func ruleID(r *roles.Rule) string { return r.ID }

func matrixMove(m *roles.Matrix, id string, before *string, last bool) (*RoleChange, error) {
	if err := checkMoveChoice(before, last); err != nil {
		return nil, err
	}
	row, err := m.Row(id)
	if err != nil {
		return nil, err
	}
	var anchor *roles.Row
	if before != nil {
		if anchor, err = m.Row(*before); err != nil {
			return nil, err
		}
		if anchor.ID == row.ID {
			return nil, roleError("usage", "a row cannot be moved before itself")
		}
	}
	oldOrder := idsOf(m.Rows, rowID)
	rest := slices.DeleteFunc(slices.Clone(m.Rows), func(r *roles.Row) bool { return r.ID == row.ID })
	at := len(rest)
	if anchor != nil {
		at = slices.Index(idsOf(rest, rowID), anchor.ID)
	}
	rest = slices.Insert(rest, at, row)
	newOrder := idsOf(rest, rowID)
	if slices.Equal(newOrder, oldOrder) {
		return &RoleChange{Op: "move", ID: row.ID, Row: row, Changed: false}, nil
	}
	m.Rows = rest
	return &RoleChange{Op: "move", ID: row.ID, Row: row, Changed: true,
		From: strconv.Itoa(slices.Index(oldOrder, row.ID) + 1), To: strconv.Itoa(slices.Index(newOrder, row.ID) + 1)}, nil
}

// PlanRoleMove plans placing a row before another (before) or at the end
// (last); exactly one is given, checked before the matrix is read.
func PlanRoleMove(st *store.State, id string, before *string, last bool) (*RoleChange, error) {
	if err := checkMoveChoice(before, last); err != nil {
		return nil, err
	}
	return plan(st, func(m *roles.Matrix) (*RoleChange, error) { return matrixMove(m, id, before, last) })
}

func matrixRuleAdd(m *roles.Matrix, text string) (*RoleChange, error) {
	text, err := ruleText(text)
	if err != nil {
		return nil, err
	}
	id, err := allocateRoleID("u", m.NextRule, func(id string) bool { _, err := m.Rule(id); return err == nil })
	if err != nil {
		return nil, err
	}
	rule := &roles.Rule{ID: id, Text: text}
	m.NextRule++
	m.Rules = append(m.Rules, rule)
	return &RoleChange{Op: "rule-add", ID: rule.ID, Rule: rule, Changed: true}, nil
}

// PlanRuleAdd plans a new rule with the next id.
func PlanRuleAdd(st *store.State, text string) (*RoleChange, error) {
	return plan(st, func(m *roles.Matrix) (*RoleChange, error) { return matrixRuleAdd(m, text) })
}

func matrixRuleEdit(m *roles.Matrix, id, text string) (*RoleChange, error) {
	rule, err := m.Rule(id)
	if err != nil {
		return nil, err
	}
	if text, err = ruleText(text); err != nil {
		return nil, err
	}
	if text == rule.Text {
		return &RoleChange{Op: "rule-edit", ID: rule.ID, Rule: rule, Changed: false}, nil
	}
	rule.Text = text
	return &RoleChange{Op: "rule-edit", ID: rule.ID, Rule: rule, Changed: true}, nil
}

// PlanRuleEdit plans replacing a rule's text.
func PlanRuleEdit(st *store.State, id, text string) (*RoleChange, error) {
	return plan(st, func(m *roles.Matrix) (*RoleChange, error) { return matrixRuleEdit(m, id, text) })
}

// matrixRuleMove places a rule before another. Only a replace derives it.
func matrixRuleMove(m *roles.Matrix, id, before string) (*RoleChange, error) {
	rule, err := m.Rule(id)
	if err != nil {
		return nil, err
	}
	anchor, err := m.Rule(before)
	if err != nil {
		return nil, err
	}
	if anchor.ID == rule.ID {
		return nil, roleError("usage", "a rule cannot be moved before itself")
	}
	oldOrder := idsOf(m.Rules, ruleID)
	rest := slices.DeleteFunc(slices.Clone(m.Rules), func(r *roles.Rule) bool { return r.ID == rule.ID })
	rest = slices.Insert(rest, slices.Index(idsOf(rest, ruleID), anchor.ID), rule)
	newOrder := idsOf(rest, ruleID)
	if slices.Equal(newOrder, oldOrder) {
		return &RoleChange{Op: "rule-move", ID: rule.ID, Rule: rule, Changed: false}, nil
	}
	m.Rules = rest
	return &RoleChange{Op: "rule-move", ID: rule.ID, Rule: rule, Changed: true,
		From: strconv.Itoa(slices.Index(oldOrder, rule.ID) + 1), To: strconv.Itoa(slices.Index(newOrder, rule.ID) + 1)}, nil
}

func matrixRuleRemove(m *roles.Matrix, id string) (*RoleChange, error) {
	rule, err := m.Rule(id)
	if err != nil {
		return nil, err
	}
	m.Rules = slices.DeleteFunc(m.Rules, func(r *roles.Rule) bool { return r == rule })
	return &RoleChange{Op: "rule-remove", ID: rule.ID, Rule: rule, Changed: true}, nil
}

// PlanRuleRemove plans dropping a rule.
func PlanRuleRemove(st *store.State, id string) (*RoleChange, error) {
	return plan(st, func(m *roles.Matrix) (*RoleChange, error) { return matrixRuleRemove(m, id) })
}

// RoleStep is one step a change set ran: its op, the real id it touched
// and whether it changed anything.
type RoleStep struct {
	Op, ID  string
	Changed bool
}

// RolesApplied is the outcome of a change set: what each step did and the
// matrix it leaves.
type RolesApplied struct {
	DryRun, Changed          bool
	RevisionBefore, Revision string
	Steps                    []RoleStep
	Matrix                   *roles.Matrix
	done                     []*RoleChange
}

// ToDict is the result's JSON form.
func (r *RolesApplied) ToDict() jsonio.Object {
	steps, rows, rules := jsonio.Array{}, jsonio.Array{}, jsonio.Array{}
	for _, s := range r.Steps {
		steps = append(steps, jsonio.Object{{Key: "op", Value: jsonio.String(s.Op)},
			{Key: "id", Value: jsonio.String(s.ID)}, {Key: "changed", Value: jsonio.Bool(s.Changed)}})
	}
	for _, row := range r.Matrix.Rows {
		rows = append(rows, row.ToDict())
	}
	for _, rule := range r.Matrix.Rules {
		rules = append(rules, rule.ToDict())
	}
	return jsonio.Object{
		{Key: "dry_run", Value: jsonio.Bool(r.DryRun)},
		{Key: "changed", Value: jsonio.Bool(r.Changed)},
		{Key: "revision_before", Value: jsonio.String(r.RevisionBefore)},
		{Key: "revision", Value: jsonio.String(r.Revision)},
		{Key: "steps", Value: steps},
		{Key: "rows", Value: rows},
		{Key: "rules", Value: rules},
	}
}

// Apply saves the matrix the change set leaves and writes each changed
// step's history line, as its single verb does. A set that changes nothing
// writes nothing.
func (r *RolesApplied) Apply(st *store.State) error {
	if !r.Changed {
		return nil
	}
	st.SetRoles(r.Matrix)
	if err := st.SaveRoles(); err != nil {
		return err
	}
	for _, c := range r.done {
		if err := c.record(st); err != nil {
			return err
		}
	}
	return nil
}

// runRoleOp runs one step on the copy. It returns nil, nil when the step
// names a ref whose add was itself refused.
func runRoleOp(m *roles.Matrix, step *roles.Op, refs map[string]string) (*RoleChange, error) {
	resolve := func(value string) (string, bool) {
		if !strings.HasPrefix(value, "@") {
			return value, true
		}
		id, ok := refs[value[1:]]
		return id, ok
	}
	id, ok := resolve(step.ID)
	if !ok {
		return nil, nil
	}
	var before *string
	if step.HasBefore {
		b, ok := resolve(step.Before)
		if !ok {
			return nil, nil
		}
		before = &b
	}
	switch step.Op {
	case "add":
		return matrixAdd(m, *step.Role, step.Fields)
	case "set":
		return matrixSet(m, id, step.Role, step.Fields)
	case "remove":
		return matrixRemove(m, id)
	case "move":
		return matrixMove(m, id, before, step.Last)
	case "rule-add":
		return matrixRuleAdd(m, step.Text)
	case "rule-edit":
		return matrixRuleEdit(m, id, step.Text)
	case "rule-move":
		return matrixRuleMove(m, id, *before)
	}
	return matrixRuleRemove(m, id)
}

// PlanRolesApply checks every step of a change set against a copy of the
// matrix. All or nothing, like import: every problem is collected, each
// naming its step (ops[3]: ..., replace.rows[3]: ...), and the set is
// refused with the first problem's code. A stale expect is code
// stale_revision before any step runs. A replace's steps are derived from
// the matrix as it is, once expect has held. Apply on the result saves it.
func PlanRolesApply(st *store.State, cs *roles.ChangeSet, dryRun bool) (*RolesApplied, error) {
	m, err := requireRoles(st)
	if err != nil {
		return nil, err
	}
	before := roles.Revision(m)
	if cs.Expect != nil && *cs.Expect != before {
		return nil, roleError("stale_revision", "the matrix is at revision %s, not %s; it changed after it was "+
			"read. Run `slicer relay-roles show --json` again and rebuild the change set. Nothing was written.",
			before, *cs.Expect)
	}
	work := m.Clone()
	refs := map[string]string{}
	var problems []*serr.SlicerError
	var done []*RoleChange
	var doneSteps []*roles.Op
	steps := cs.Ops
	if cs.Replace != nil {
		steps = roles.ReplaceSteps(m, cs.Replace)
	}
	for i, step := range steps {
		where := step.Where
		if where == "" {
			where = fmt.Sprintf("ops[%d]", i)
		}
		if step.Problem != "" {
			problems = append(problems, &serr.SlicerError{Code: "usage", Message: where + ": " + step.Problem})
			continue
		}
		change, err := runRoleOp(work, step, refs)
		if err != nil {
			var se *serr.SlicerError
			if !errors.As(err, &se) {
				return nil, err
			}
			problems = append(problems, &serr.SlicerError{Code: se.Code, Message: where + ": " + se.Message})
			continue
		}
		if change == nil {
			continue // its cause is reported at the step that failed
		}
		if step.Ref != "" {
			refs[step.Ref] = change.ID
		}
		done = append(done, change)
		doneSteps = append(doneSteps, step)
	}
	if len(problems) > 0 {
		noun := "problems"
		if len(problems) == 1 {
			noun = "problem"
		}
		lines := make([]string, len(problems))
		for i, p := range problems {
			lines[i] = "  " + p.Message
		}
		return nil, roleError(problems[0].Code, "the change set has %d %s; nothing was written:\n%s",
			len(problems), noun, strings.Join(lines, "\n"))
	}
	result := &RolesApplied{DryRun: dryRun, RevisionBefore: before, Revision: roles.Revision(work), Matrix: work,
		Steps: []RoleStep{}, done: done}
	for i, c := range done {
		result.Steps = append(result.Steps, RoleStep{Op: doneSteps[i].Op, ID: c.ID, Changed: c.Changed})
		result.Changed = result.Changed || c.Changed
	}
	return result, nil
}
