package roles

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
)

// Change sets: the input of `relay-roles apply`, one JSON object
// {"expect": REVISION?, "ops": [OP, ...]}, or {"replace": {"rows": [...],
// "rules": [...]}} in place of ops. This half only reads the shape;
// internal/ops checks the values against a copy of the matrix and applies
// them, as Python's roles.py and ops.py split it.

// Score is one value of an effort, importance or urgency list as given: a
// number, or text that internal/ops reads as Python's int() does.
type Score struct {
	N      int
	Text   string // the number's literal, or the text given
	IsText bool
}

// ScoreOf is an integer score.
func ScoreOf(n int) Score { return Score{N: n, Text: strconv.Itoa(n)} }

// ScoreText is a score given as text, such as a --effort flag part.
func ScoreText(s string) Score { return Score{Text: s, IsText: true} }

// Fields are the row fields of an add, set or replace step, or of the
// add and set flags. A nil field was not given. The list fields take []
// to clear them; the yes/no/any fields are the words yes, no or any.
type Fields struct {
	Size                                  *[]string
	Effort, Importance, Urgency           *[]Score
	WellSpecified, Split, Sliver          *string
	Agent, Vendor, Model, Reasoning, Note *string
}

// Op is one step of a change set. Problem is set when its shape is wrong;
// the step is then not run. Where names a step a replace derived
// (replace.rows[3]); a step of ops is named by its position (ops[3]).
type Op struct {
	Op        string
	ID        string // id, or "@ref"
	Before    string // before, or "@ref"
	HasBefore bool
	Last      bool
	Role      *string
	Text      string
	Fields    Fields
	Ref       string
	Problem   string
	Where     string
}

// ReplaceRow is one row of a replace as given, its fields complete.
type ReplaceRow struct {
	Index   int
	ID      *string
	Role    string
	Fields  Fields
	Problem string
}

// ReplaceRule is one rule of a replace as given.
type ReplaceRule struct {
	Index   int
	ID      *string
	Text    string
	Problem string
}

// Replace is a whole matrix a change set gives in place of ops.
type Replace struct {
	Rows  []*ReplaceRow
	Rules []*ReplaceRule
}

// ChangeSet is a parsed change set: Ops, or Replace when it gave one.
type ChangeSet struct {
	Expect  *string
	Ops     []*Op
	Replace *Replace
}

var (
	scoreFields   = []string{"effort", "importance", "urgency"}
	listFields    = append([]string{"size"}, scoreFields...)
	yesNoFields   = []string{"well_specified", "split", "sliver"}
	textFields    = []string{"agent", "vendor", "model", "reasoning", "note"}
	rowFields     = slices.Concat(listFields, yesNoFields, textFields)
	conditionKeys = slices.Concat(listFields, yesNoFields)
	rowKeys       = slices.Concat([]string{"id", "role", "when"}, rowFields)
	changeSetKeys = []string{"expect", "ops", "replace"}
	replaceKeys   = []string{"rows", "rules"}
	ruleOps       = []string{"rule-add", "rule-edit", "rule-remove"}
)

// opSpec is one op's required keys, then its optional ones.
type opSpec struct {
	name               string
	required, optional []string
}

// opKeys are the ops in Python's order. Every other key is refused.
// rule-move is not here: only a replace derives it.
var opKeys = []opSpec{
	{"add", []string{"role"}, slices.Concat([]string{"ref"}, rowFields)},
	{"set", []string{"id"}, slices.Concat([]string{"role"}, rowFields)},
	{"remove", []string{"id"}, nil},
	{"move", []string{"id"}, []string{"before", "last"}},
	{"rule-add", []string{"text"}, []string{"ref"}},
	{"rule-edit", []string{"id", "text"}, nil},
	{"rule-remove", []string{"id"}, nil},
}

func opNames() string {
	names := make([]string, len(opKeys))
	for i, k := range opKeys {
		names[i] = k.name
	}
	return strings.Join(names, ", ")
}

func usage(format string, args ...any) error {
	return &serr.SlicerError{Code: "usage", Message: fmt.Sprintf(format, args...)}
}

func keysOf(o jsonio.Object) []string {
	out := make([]string, len(o))
	for i, m := range o {
		out[i] = m.Key
	}
	return out
}

func unknownKeys(o jsonio.Object, allowed []string) []string {
	var out []string
	for _, k := range keysOf(o) {
		if !slices.Contains(allowed, k) {
			out = append(out, k)
		}
	}
	return out
}

// ParseChangeSet reads the JSON text of a change set. A shape problem of the
// whole set is code usage. A shape problem of one step stays on the step,
// so every step's problem is reported together, in order, with the
// problems its values give.
func ParseChangeSet(text string) (*ChangeSet, error) {
	v, err := jsonio.Decode([]byte(text))
	if err != nil {
		return nil, usage("the change set is not JSON: %v", err)
	}
	data, ok := v.(jsonio.Object)
	if !ok {
		return nil, usage(`the change set must be one JSON object, {"expect": ..., "ops": [...]}`)
	}
	d := dict(data)
	if unknown := unknownKeys(data, changeSetKeys); len(unknown) > 0 {
		return nil, usage("the change set has unknown key(s): %s; its keys are %s",
			strings.Join(unknown, ", "), strings.Join(changeSetKeys, ", "))
	}
	cs := &ChangeSet{}
	switch e, _ := d.get("expect"); x := e.(type) {
	case nil, jsonio.Null:
	case jsonio.String:
		s := string(x)
		cs.Expect = &s
	default:
		return nil, usage("expect must be a revision such as the one `relay-roles show --json` prints")
	}
	_, hasOps := d.get("ops")
	replace, hasReplace := d.get("replace")
	if hasOps && hasReplace {
		return nil, usage(`the change set has both "ops" and "replace"; give one: steps to run, or the whole matrix`)
	}
	if hasReplace {
		if cs.Replace, err = parseReplace(replace); err != nil {
			return nil, err
		}
		return cs, nil
	}
	steps, _ := d.get("ops")
	list, ok := steps.(jsonio.Array)
	if !ok || len(list) == 0 {
		return nil, usage(`the change set needs "ops" (a non-empty list of steps) or "replace" (a whole matrix)`)
	}
	refs := map[string]string{} // ref name -> "row" or "rule", for the refs defined so far
	for _, step := range list {
		cs.Ops = append(cs.Ops, parseOp(step, refs))
	}
	return cs, nil
}

func parseOp(step jsonio.Value, refs map[string]string) *Op {
	obj, ok := step.(jsonio.Object)
	if !ok {
		return &Op{Problem: `a step must be a JSON object with an "op" key`}
	}
	d := dict(obj)
	nameValue, _ := d.get("op")
	name, isText := nameValue.(jsonio.String)
	at := slices.IndexFunc(opKeys, func(k opSpec) bool { return isText && k.name == string(name) })
	if at < 0 {
		op := &Op{}
		if isText {
			op.Op = string(name)
		}
		if _, null := nameValue.(jsonio.Null); nameValue == nil || null {
			op.Problem = `a step needs an "op" key; the ops are ` + opNames()
		} else {
			op.Problem = "unknown op " + pyRepr(nameValue) + "; the ops are " + opNames()
		}
		return op
	}
	spec := opKeys[at]
	op := &Op{Op: spec.name}
	bad := func(problem string) *Op { op.Problem = problem; return op }
	// A valid ref is taken even when the step has another problem, so a later
	// @NAME does not report a second, derived problem.
	kind := "row"
	if slices.Contains(ruleOps, spec.name) {
		kind = "rule"
	}
	if refValue, has := d.get("ref"); has {
		ref, ok := refValue.(jsonio.String)
		if !ok || ref == "" {
			return bad(`"ref" must be a non-empty name`)
		}
		if _, taken := refs[string(ref)]; taken {
			return bad(`"ref" ` + pytext.Repr(string(ref)) + " is already used by an earlier step")
		}
		refs[string(ref)] = kind
		op.Ref = string(ref)
	}
	allowed := slices.Concat(spec.required, spec.optional)
	var unknown []string
	for _, k := range keysOf(obj) {
		if k != "op" && !slices.Contains(allowed, k) {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		return bad(spec.name + " has unknown key(s): " + strings.Join(unknown, ", "))
	}
	var missing []string
	for _, k := range spec.required {
		if _, has := d.get(k); !has {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		return bad(spec.name + " needs " + strings.Join(missing, ", "))
	}
	for _, key := range allowed {
		value, has := d.get(key)
		if !has || key == "ref" {
			continue
		}
		if problem := checkValue(spec.name, key, value, refs); problem != "" {
			return bad(problem)
		}
		op.set(key, value)
	}
	if op.Op == "move" && op.HasBefore == op.Last {
		return bad(`move needs exactly one of "before" or "last": true`)
	}
	return op
}

// set stores a checked value under key, as Python's op.args[key] =
// _normalize(key, value).
func (op *Op) set(key string, value jsonio.Value) {
	switch key {
	case "id":
		op.ID = string(value.(jsonio.String))
	case "before":
		op.Before, op.HasBefore = string(value.(jsonio.String)), true
	case "last":
		op.Last = bool(value.(jsonio.Bool))
	case "role":
		s := string(value.(jsonio.String))
		op.Role = &s
	case "text":
		op.Text = string(value.(jsonio.String))
	default:
		op.Fields.set(key, value)
	}
}

// set stores a checked row field. A list field given as "any" clears it.
func (f *Fields) set(key string, value jsonio.Value) {
	if slices.Contains(listFields, key) {
		var items jsonio.Array
		if a, ok := value.(jsonio.Array); ok {
			items = a
		}
		if key == "size" {
			sizes := []string{}
			for _, e := range items {
				sizes = append(sizes, string(e.(jsonio.String)))
			}
			f.Size = &sizes
			return
		}
		scores := []Score{}
		for _, e := range items {
			if s, ok := e.(jsonio.String); ok {
				scores = append(scores, ScoreText(string(s)))
				continue
			}
			n, _ := pyInt(e)
			text := pyRepr(e)
			scores = append(scores, Score{N: n, Text: text})
		}
		switch key {
		case "effort":
			f.Effort = &scores
		case "importance":
			f.Importance = &scores
		default:
			f.Urgency = &scores
		}
		return
	}
	s := string(value.(jsonio.String))
	switch key {
	case "well_specified":
		f.WellSpecified = &s
	case "split":
		f.Split = &s
	case "sliver":
		f.Sliver = &s
	case "agent":
		f.Agent = &s
	case "vendor":
		f.Vendor = &s
	case "model":
		f.Model = &s
	case "reasoning":
		f.Reasoning = &s
	case "note":
		f.Note = &s
	}
}

// checkValue says why value has the wrong type for key, or "". Whether it
// is a good value is internal/ops's to say.
func checkValue(op, key string, value jsonio.Value, refs map[string]string) string {
	switch {
	case key == "id" || key == "before":
		s, ok := value.(jsonio.String)
		if !ok || pytext.Strip(string(s)) == "" {
			return `"` + key + `" must be an id`
		}
		if strings.HasPrefix(string(s), "@") {
			wanted := "row"
			if slices.Contains(ruleOps, op) {
				wanted = "rule"
			}
			if refs[string(s)[1:]] != wanted {
				return `"` + key + `" ` + pytext.Repr(string(s)) + " names no earlier " + wanted + ` step with that "ref"`
			}
		}
		return ""
	case key == "last":
		if _, ok := value.(jsonio.Bool); ok {
			return ""
		}
		return `"last" must be true or false`
	case slices.Contains(listFields, key):
		if s, ok := value.(jsonio.String); ok && pytext.Casefold(pytext.Strip(string(s))) == "any" {
			return ""
		}
		a, ok := value.(jsonio.Array)
		if !ok {
			return `"` + key + `" must be a list, or "any" to clear it`
		}
		for _, e := range a {
			_, text := e.(jsonio.String)
			if key == "size" && !text || key != "size" && !text && !isInt(e) {
				if key == "size" {
					return `"size" must hold only text`
				}
				return `"` + key + `" must hold only numbers or text`
			}
		}
		return ""
	}
	if _, ok := value.(jsonio.String); !ok {
		return `"` + key + `" must be text`
	}
	return ""
}

// ---- replace -----------------------------------------------------------

// flagWord is a yes/no/any condition as the word a step gives for it.
func flagWord(b *bool) string {
	switch {
	case b == nil:
		return "any"
	case *b:
		return "yes"
	}
	return "no"
}

func parseReplace(v jsonio.Value) (*Replace, error) {
	obj, ok := v.(jsonio.Object)
	if !ok {
		return nil, usage(`"replace" must be an object, {"rows": [...], "rules": [...]}`)
	}
	if unknown := unknownKeys(obj, replaceKeys); len(unknown) > 0 {
		return nil, usage("replace has unknown key(s): %s; its keys are %s",
			strings.Join(unknown, ", "), strings.Join(replaceKeys, ", "))
	}
	d := dict(obj)
	lists := map[string]jsonio.Array{}
	for _, key := range replaceKeys {
		value, has := d.get(key)
		if !has {
			return nil, usage(`replace needs "%s": the whole list, `+"`[]`"+` to have none (replace.%s)`, key, key)
		}
		a, ok := value.(jsonio.Array)
		if !ok {
			return nil, usage(`"replace.%s" must be a list`, key)
		}
		lists[key] = a
	}
	r := &Replace{}
	for i, raw := range lists["rows"] {
		r.Rows = append(r.Rows, parseReplaceRow(i, raw))
	}
	for i, raw := range lists["rules"] {
		r.Rules = append(r.Rules, parseReplaceRule(i, raw))
	}
	first := map[string]int{}
	for _, row := range r.Rows {
		if row.ID == nil || row.Problem != "" {
			continue
		}
		if at, seen := first[*row.ID]; seen {
			row.Problem = fmt.Sprintf(`"id" %s is also at replace.rows[%d]; give it once`, pytext.Repr(*row.ID), at)
		} else {
			first[*row.ID] = row.Index
		}
	}
	first = map[string]int{}
	for _, rule := range r.Rules {
		if rule.ID == nil || rule.Problem != "" {
			continue
		}
		if at, seen := first[*rule.ID]; seen {
			rule.Problem = fmt.Sprintf(`"id" %s is also at replace.rules[%d]; give it once`, pytext.Repr(*rule.ID), at)
		} else {
			first[*rule.ID] = rule.Index
		}
	}
	return r, nil
}

// replaceID is a row's or rule's id and a problem with it. "@" names a ref,
// which a replace has none of.
func replaceID(d dict) (*string, string) {
	value, has := d.get("id")
	if !has {
		return nil, ""
	}
	s, ok := value.(jsonio.String)
	if !ok || pytext.Strip(string(s)) == "" {
		return nil, `"id" must be an id`
	}
	if strings.HasPrefix(string(s), "@") {
		return nil, `"id" ` + pytext.Repr(string(s)) + " is not an id; a replace has no refs"
	}
	id := string(s)
	return &id, ""
}

func parseReplaceRow(index int, raw jsonio.Value) *ReplaceRow {
	row := &ReplaceRow{Index: index}
	obj, ok := raw.(jsonio.Object)
	if !ok {
		row.Problem = "a row must be a JSON object"
		return row
	}
	if unknown := unknownKeys(obj, rowKeys); len(unknown) > 0 {
		row.Problem = "a row has unknown key(s): " + strings.Join(unknown, ", ")
		return row
	}
	d := dict(obj)
	if row.ID, row.Problem = replaceID(d); row.Problem != "" {
		return row
	}
	roleValue, has := d.get("role")
	if !has {
		row.Problem = "a row needs role"
		return row
	}
	conditions := jsonio.Object{}
	for _, key := range conditionKeys {
		if v, has := d.get(key); has {
			conditions = append(conditions, jsonio.Member{Key: key, Value: v})
		}
	}
	if when, has := d.get("when"); has {
		if len(conditions) > 0 {
			row.Problem = `a row gives its conditions in "when" or as flat keys, not both (flat: ` +
				strings.Join(keysOf(conditions), ", ") + ")"
			return row
		}
		w, ok := when.(jsonio.Object)
		if !ok {
			row.Problem = `"when" must be an object`
			return row
		}
		if unknown := unknownKeys(w, conditionKeys); len(unknown) > 0 {
			row.Problem = "when has unknown key(s): " + strings.Join(unknown, ", ")
			return row
		}
		conditions = w
	}
	for _, key := range append([]string{"role"}, textFields...) {
		if v, has := d.get(key); has {
			if problem := checkValue("add", key, v, nil); problem != "" {
				row.Problem = problem
				return row
			}
		}
	}
	row.Role = string(roleValue.(jsonio.String))
	cd := dict(conditions)
	for _, key := range conditionKeys {
		value, has := cd.get(key)
		if slices.Contains(yesNoFields, key) {
			switch x := value.(type) {
			case nil, jsonio.Null:
				value = jsonio.String("any")
			case jsonio.Bool:
				b := bool(x)
				value = jsonio.String(flagWord(&b))
			}
		} else if !has {
			value = jsonio.Array{}
		}
		if problem := checkValue("add", key, value, nil); problem != "" {
			row.Problem = problem
			return row
		}
		row.Fields.set(key, value)
	}
	for _, key := range textFields {
		value := jsonio.Value(jsonio.String(""))
		if v, has := d.get(key); has {
			value = v
		}
		row.Fields.set(key, value)
	}
	return row
}

func parseReplaceRule(index int, raw jsonio.Value) *ReplaceRule {
	rule := &ReplaceRule{Index: index}
	obj, ok := raw.(jsonio.Object)
	if !ok {
		rule.Problem = "a rule must be a JSON object"
		return rule
	}
	if unknown := unknownKeys(obj, []string{"id", "text"}); len(unknown) > 0 {
		rule.Problem = "a rule has unknown key(s): " + strings.Join(unknown, ", ")
		return rule
	}
	d := dict(obj)
	if rule.ID, rule.Problem = replaceID(d); rule.Problem != "" {
		return rule
	}
	text, ok := d.get("text")
	s, isText := text.(jsonio.String)
	if !ok || !isText {
		rule.Problem = `a rule needs "text"`
		return rule
	}
	rule.Text = string(s)
	return rule
}

func scoresEqual(given []Score, have []int) bool {
	if len(given) != len(have) {
		return false
	}
	for i, s := range given {
		if s.IsText || s.N != have[i] || s.Text != strconv.Itoa(have[i]) {
			return false
		}
	}
	return true
}

// rowIs reports whether row already has exactly the fields a replace gives,
// so no step is derived.
func rowIs(row *Row, r *ReplaceRow) bool {
	f := r.Fields
	w := row.When
	return r.Role == row.Role &&
		slices.Equal(*f.Size, w.Size) && scoresEqual(*f.Effort, w.Effort) &&
		scoresEqual(*f.Importance, w.Importance) && scoresEqual(*f.Urgency, w.Urgency) &&
		*f.WellSpecified == flagWord(w.WellSpecified) && *f.Split == flagWord(w.Split) &&
		*f.Sliver == flagWord(w.Sliver) &&
		*f.Agent == row.Agent && *f.Vendor == row.Vendor && *f.Model == row.Model &&
		*f.Reasoning == row.Reasoning && *f.Note == row.Note
}

// orderSteps are the moves that leave current in the order wanted, one per
// item out of place, each putting the next item due before the one standing
// in its place. Nothing is derived unless wanted holds exactly current's
// items.
func orderSteps(current, wanted []string, op string, where map[string]string) []*Op {
	a, b := slices.Clone(current), slices.Clone(wanted)
	slices.Sort(a)
	slices.Sort(b)
	if !slices.Equal(a, b) {
		return nil
	}
	var steps []*Op
	order := slices.Clone(current)
	for at, item := range wanted {
		if order[at] == item {
			continue
		}
		steps = append(steps, &Op{Op: op, ID: item, Before: order[at], HasBefore: true, Where: where[item]})
		order = slices.Delete(order, slices.Index(order, item), slices.Index(order, item)+1)
		order = slices.Insert(order, at, item)
	}
	return steps
}

// ReplaceSteps are the steps that make m what r says. Pure: it reads and
// changes nothing. Order: removes, sets, adds, moves so the rows end in the
// order given, then rule removes, rule edits, rule adds and rule moves. A
// row or rule with an id is kept and gets exactly the fields given; one
// without is added with the next id; one left out is removed. An id the
// matrix lacks gets a step that refuses it. A shape problem stays on its
// step. An item that already is what r says derives no step.
func ReplaceSteps(m *Matrix, r *Replace) []*Op {
	var steps []*Op
	haveRows := map[string]*Row{}
	for _, row := range m.Rows {
		haveRows[row.ID] = row
	}
	givenRows := map[string]bool{}
	for _, row := range r.Rows {
		if row.ID != nil {
			givenRows[*row.ID] = true
		}
	}
	for _, row := range m.Rows {
		if !givenRows[row.ID] {
			steps = append(steps, &Op{Op: "remove", ID: row.ID, Where: "replace.rows"})
		}
	}
	var added []*ReplaceRow
	for _, item := range r.Rows {
		where := fmt.Sprintf("replace.rows[%d]", item.Index)
		switch {
		case item.Problem != "":
			op := "add"
			if item.ID != nil {
				op = "set"
			}
			steps = append(steps, &Op{Op: op, Problem: item.Problem, Where: where})
		case item.ID == nil:
			added = append(added, item)
		default:
			if have, ok := haveRows[*item.ID]; !ok || !rowIs(have, item) {
				role := item.Role
				steps = append(steps, &Op{Op: "set", ID: *item.ID, Role: &role, Fields: item.Fields, Where: where})
			}
		}
	}
	for _, item := range added {
		role := item.Role
		steps = append(steps, &Op{Op: "add", Role: &role, Fields: item.Fields,
			Ref: fmt.Sprintf("rows[%d]", item.Index), Where: fmt.Sprintf("replace.rows[%d]", item.Index)})
	}
	var current, wanted []string
	where := map[string]string{}
	for _, row := range m.Rows {
		if givenRows[row.ID] {
			current = append(current, row.ID)
		}
	}
	for _, item := range added {
		current = append(current, fmt.Sprintf("@rows[%d]", item.Index))
	}
	for _, item := range r.Rows {
		name := fmt.Sprintf("@rows[%d]", item.Index)
		if item.ID != nil {
			name = *item.ID
		}
		wanted = append(wanted, name)
		where[name] = fmt.Sprintf("replace.rows[%d]", item.Index)
	}
	steps = append(steps, orderSteps(current, wanted, "move", where)...)

	haveRules := map[string]*Rule{}
	for _, rule := range m.Rules {
		haveRules[rule.ID] = rule
	}
	givenRules := map[string]bool{}
	for _, rule := range r.Rules {
		if rule.ID != nil {
			givenRules[*rule.ID] = true
		}
	}
	for _, rule := range m.Rules {
		if !givenRules[rule.ID] {
			steps = append(steps, &Op{Op: "rule-remove", ID: rule.ID, Where: "replace.rules"})
		}
	}
	var newRules []*ReplaceRule
	for _, item := range r.Rules {
		where := fmt.Sprintf("replace.rules[%d]", item.Index)
		switch {
		case item.Problem != "":
			op := "rule-add"
			if item.ID != nil {
				op = "rule-edit"
			}
			steps = append(steps, &Op{Op: op, Problem: item.Problem, Where: where})
		case item.ID == nil:
			newRules = append(newRules, item)
		default:
			if have, ok := haveRules[*item.ID]; !ok || have.Text != item.Text {
				steps = append(steps, &Op{Op: "rule-edit", ID: *item.ID, Text: item.Text, Where: where})
			}
		}
	}
	for _, item := range newRules {
		steps = append(steps, &Op{Op: "rule-add", Text: item.Text,
			Ref: fmt.Sprintf("rules[%d]", item.Index), Where: fmt.Sprintf("replace.rules[%d]", item.Index)})
	}
	current, wanted = nil, nil
	where = map[string]string{}
	for _, rule := range m.Rules {
		if givenRules[rule.ID] {
			current = append(current, rule.ID)
		}
	}
	for _, item := range newRules {
		current = append(current, fmt.Sprintf("@rules[%d]", item.Index))
	}
	for _, item := range r.Rules {
		name := fmt.Sprintf("@rules[%d]", item.Index)
		if item.ID != nil {
			name = *item.ID
		}
		wanted = append(wanted, name)
		where[name] = fmt.Sprintf("replace.rules[%d]", item.Index)
	}
	return append(steps, orderSteps(current, wanted, "rule-move", where)...)
}
