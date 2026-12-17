package roles

import (
	"errors"
	"strings"
	"testing"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
)

// The expected values here are Python roles.py's for the same input.

func decode(t *testing.T, text string) jsonio.Value {
	t.Helper()
	v, err := jsonio.Decode([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func code(err error) string {
	var se *serr.SlicerError
	if errors.As(err, &se) {
		return se.Code
	}
	return ""
}

func intp(n int) *int { return &n }

// matrixJSON is a one-row matrix at version; when holds the row's when
// object.
func matrixJSON(version, when string) string {
	return `{"version": ` + version + `, "rows": [{"id": "r1", "role": "gate", "when": ` + when +
		`, "agent": "A", "vendor": "V", "model": "m", "reasoning": "", "note": ""}],` +
		` "rules": [{"id": "u1", "text": "R."}], "next_row": 2, "next_rule": 2}`
}

const whenV1 = `{"size": [], "effort": [], "importance": [], "urgency": [], "well_specified": null, "split": null}`
const whenV2 = `{"size": [], "effort": [], "importance": [], "urgency": [], "well_specified": null, "split": null, "sliver": true}`

// Schemas 1 and 2 load as they are and are stamped Version, so the next
// write is schema 3; a schema 1 row has no sliver condition.
func TestMatrixFromDict_OlderSchemasLoad(t *testing.T) {
	for _, c := range []struct {
		version, when string
		sliver        *bool
	}{{"1", whenV1, nil}, {"2", whenV2, yes()}, {"3", whenV2, yes()}} {
		m, err := MatrixFromDict(decode(t, matrixJSON(c.version, c.when)))
		if err != nil {
			t.Fatalf("schema %s: %v", c.version, err)
		}
		if m.Version != Version {
			t.Errorf("schema %s loads as version %d; want %d", c.version, m.Version, Version)
		}
		got := m.Rows[0].When.Sliver
		if (got == nil) != (c.sliver == nil) || (got != nil && *got != *c.sliver) {
			t.Errorf("schema %s: sliver = %v; want %v", c.version, got, c.sliver)
		}
		if m.NextRow != 2 || m.NextRule != 2 || m.Rules[0].Text != "R." {
			t.Errorf("schema %s: matrix = %+v", c.version, m)
		}
	}
}

// A newer schema is schema_too_new; a wrong shape is corrupt with Python's
// text.
func TestMatrixFromDict_Refusals(t *testing.T) {
	for _, c := range []struct{ text, code, message string }{
		{matrixJSON("4", whenV2), "schema_too_new", "relay-roles.json schema 4 is newer than 3; Upgrade slicer"},
		{matrixJSON(`"3"`, whenV2), "corrupt", "version must be a number"},
		{`{"version": 3, "rows": [], "rules": [], "next_row": 0, "next_rule": 1}`, "corrupt",
			"next_row and next_rule must be positive numbers"},
		{`{"version": 3, "rows": [], "rules": [{"id": "u1", "text": "a"}, {"id": "u1", "text": "b"}], "next_row": 1, "next_rule": 2}`,
			"corrupt", "two rules share an id"},
		{strings.Replace(matrixJSON("3", whenV2), `"when": `, `"cond": `, 1), "corrupt", "'when'"},
		{matrixJSON("2", `{"size": [], "effort": [4], "importance": [], "urgency": [], "well_specified": null, "split": null}`),
			"corrupt", "effort holds 4; each must be 1, 2 or 3"},
		{strings.Replace(matrixJSON("3", whenV2), `"gate"`, `"janitor"`, 1), "corrupt",
			"role 'janitor' is not one of implementer, reviewer, gate, architect, orchestrator"},
	} {
		_, err := MatrixFromDict(decode(t, c.text))
		if code(err) != c.code || err.Error() != c.message {
			t.Errorf("MatrixFromDict(%s) = %v (%s); want %s: %s", c.text, err, code(err), c.code, c.message)
		}
	}
}

// when.sliver matches an item with a parent (true), one without (false), or
// either (nil); the other conditions must all hold.
func TestWhen_Matches(t *testing.T) {
	whole := &model.Item{ID: "S01", Size: jsonio.String("S"), Effort: intp(1), Importance: 2, Urgency: 1}
	sliver := &model.Item{ID: "S02", Parent: "S01", Size: jsonio.String("S"), Effort: intp(1), Importance: 2, Urgency: 1}
	for _, c := range []struct {
		name          string
		when          When
		item          *model.Item
		ws, split, ok bool
	}{
		{"any", When{}, whole, false, false, true},
		{"sliver yes on sliver", When{Sliver: yes()}, sliver, false, false, true},
		{"sliver yes on whole", When{Sliver: yes()}, whole, false, false, false},
		{"sliver no on sliver", When{Sliver: no()}, sliver, false, false, false},
		{"sliver no on whole", When{Sliver: no()}, whole, false, false, true},
		{"size", When{Size: []string{"M"}}, whole, false, false, false},
		{"effort", When{Effort: []int{2, 3}}, whole, false, false, false},
		{"importance", When{Importance: []int{2}}, whole, false, false, true},
		{"urgency", When{Urgency: []int{2}}, whole, false, false, false},
		{"well specified", When{WellSpecified: yes()}, whole, false, false, false},
		{"split", When{Split: no()}, whole, true, true, false},
		{"no effort", When{Effort: []int{1}}, &model.Item{ID: "S03"}, false, false, false},
	} {
		if got := c.when.Matches(c.item, c.ws, c.split); got != c.ok {
			t.Errorf("%s: Matches = %v; want %v", c.name, got, c.ok)
		}
	}
}

func TestWhen_Describe(t *testing.T) {
	for _, c := range []struct {
		when When
		want string
	}{
		{When{}, "every slice"},
		{When{Sliver: yes()}, "sliver"},
		{When{WellSpecified: no(), Split: yes(), Sliver: no()}, "not well specified, split part, not a sliver"},
		{When{Size: []string{"S", "M", "XL"}, Effort: []int{1, 2}, Importance: []int{3}, Urgency: []int{1}},
			"effort 1 or 2, size S, M or XL, importance 3, urgency 1"},
	} {
		if got := c.when.Describe(); got != c.want {
			t.Errorf("Describe(%+v) = %q; want %q", c.when, got, c.want)
		}
	}
}

// Skeleton numbers its rows and rules from the counters it is given, so a
// replaced matrix never issues an id twice.
func TestSkeleton_Numbering(t *testing.T) {
	m := Skeleton(3, 2)
	if len(m.Rows) != 16 || len(m.Rules) != 11 || m.NextRow != 19 || m.NextRule != 13 || m.Version != Version {
		t.Fatalf("Skeleton(3, 2): %d rows, %d rules, next %d/%d, version %d", len(m.Rows), len(m.Rules),
			m.NextRow, m.NextRule, m.Version)
	}
	if m.Rows[0].ID != "r3" || m.Rows[len(m.Rows)-1].ID != "r18" || m.Rules[0].ID != "u2" || m.Rules[10].ID != "u12" {
		t.Errorf("ids: first row %s, last row %s, rules %s..%s", m.Rows[0].ID, m.Rows[len(m.Rows)-1].ID,
			m.Rules[0].ID, m.Rules[10].ID)
	}
	if got := m.Rows[10].Note; got != "UI pass, only for a slice that touches the UI (u11)" {
		t.Errorf("UI-pass note = %q", got)
	}
	if got := m.Rows[11].Note; got != "spec check (u12); not a reviewer fallback" {
		t.Errorf("spec-check note = %q", got)
	}
	if !strings.Contains(m.Rules[1].Text, "u2 still holds") || !strings.Contains(m.Rules[10].Text, "u2 does not bind") {
		t.Errorf("rule texts do not name u2: %q / %q", m.Rules[1].Text, m.Rules[10].Text)
	}
	if m.Rules[9].ID != "u11" || !strings.Contains(m.Rules[9].Text, "runs the UI pass row") {
		t.Errorf("rule 9 = %s %q, want the UI-pass rule u11", m.Rules[9].ID, m.Rules[9].Text)
	}
	for _, r := range Skeleton(1, 1).Rows {
		if r.Agent == "Grok" || r.Vendor == "xAI" || strings.HasPrefix(r.Model, "grok") {
			t.Errorf("row %s is a Grok row: %+v", r.ID, r)
		}
	}
	if got := Revision(Skeleton(1, 1)); got != Revision(Skeleton(1, 1)) || got == Revision(m) || len(got) != 12 {
		t.Errorf("Revision = %q", got)
	}
}

func lineup(picks []Pick) string {
	var lines []string
	for _, p := range picks {
		lines = append(lines, RecommendLines(p)...)
	}
	return strings.Join(lines, "\n")
}

// Resolve: an override wins, then the first matching row on the preferred
// agent, then matrix order; every other matching row is an alternative.
func TestResolve(t *testing.T) {
	m := Skeleton(1, 1)
	item := &model.Item{ID: "S01", Size: jsonio.String("S"), Effort: intp(1), Importance: 2, Urgency: 2}
	prefer := " codeX "
	sel, err := ParseSelectors([]string{" reviewer = r11 "})
	if err != nil {
		t.Fatal(err)
	}
	picks, err := Resolve(m, item, true, false, &prefer, sel)
	if err != nil {
		t.Fatal(err)
	}
	want := "implementer  r8  Codex  OpenAI  gpt-6.1-terra  high  [preferred_agent]\n" +
		"  alternative  r7  Claude Code  Claude  haiku  high\n" +
		"  alternative  r9  Claude Code  Claude  sonnet  high\n" +
		"reviewer  r11  Claude Code  Claude  opus  medium  [override]\n" +
		"  alternative  r10  Claude Code  Claude  opus  medium\n" +
		"  alternative  r12  Claude Code  Claude  sonnet  medium\n" +
		"gate  r13  Claude Code  Claude  opus  medium  [matrix_order]\n" +
		"architect  (no matching row)\n" +
		"orchestrator  r16  Codex  OpenAI  gpt-6.1-sol  high  [preferred_agent]\n" +
		"  alternative  r15  Claude Code  Claude  opus  high"
	if got := lineup(picks); got != want {
		t.Errorf("lineup =\n%s\nwant\n%s", got, want)
	}
	nobody := "Nobody"
	picks, err = Resolve(m, item, true, false, &nobody, nil)
	if err != nil || picks[0].Row.ID != "r7" || picks[0].SelectedBy != "matrix_order" ||
		picks[3].SelectedBy != "unmatched" {
		t.Errorf("an agent no row names falls back to matrix order: %+v, %v", picks, err)
	}
	blank := "  "
	if _, err := Resolve(m, item, true, false, &blank, nil); code(err) != "bad_role_field" {
		t.Errorf("blank prefer = %v", err)
	}
	for _, c := range []struct{ sel, message string }{
		{"gate=r10", "row r10 has role reviewer, not gate; the gate rows that match this slice are r13"},
		{"architect=r14", "architect row r14 does not match this slice (it applies to size L); no architect row matches this slice"},
		{"gate=r99", "no such relay role row: r99; `slicer relay-roles show` lists them"},
	} {
		sel, err := ParseSelectors([]string{c.sel})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Resolve(m, item, true, false, nil, sel); err == nil || err.Error() != c.message {
			t.Errorf("select %s = %v; want %s", c.sel, err, c.message)
		}
	}
}

func TestParseSelectors_Refusals(t *testing.T) {
	for _, c := range []struct {
		values  []string
		message string
	}{
		{[]string{"gate"}, "selector 'gate' is not ROLE=ROW_ID, such as implementer=r9; `slicer relay-roles show` lists the row ids"},
		{[]string{"gate= "}, "selector 'gate= ' is not ROLE=ROW_ID, such as implementer=r9; `slicer relay-roles show` lists the row ids"},
		{[]string{"ui=r1"}, "selector 'ui=r1' names role 'ui', which is not one of implementer, reviewer, gate, architect, orchestrator"},
		{[]string{"gate=r1", "gate=r2"}, "role gate is selected twice (r1 and r2); give one --select per role"},
	} {
		_, err := ParseSelectors(c.values)
		if code(err) != "bad_role_field" || err.Error() != c.message {
			t.Errorf("ParseSelectors(%q) = %v; want %s", c.values, err, c.message)
		}
	}
}

// A shape problem of the whole change set is code usage; a step's own
// problem stays on the step so every one is reported together.
func TestParseChangeSet(t *testing.T) {
	for _, c := range []struct{ text, message string }{
		{"[]", `the change set must be one JSON object, {"expect": ..., "ops": [...]}`},
		{`{"ops": [], "replace": {}}`, `the change set has both "ops" and "replace"; give one: steps to run, or the whole matrix`},
		{`{"ops": []}`, `the change set needs "ops" (a non-empty list of steps) or "replace" (a whole matrix)`},
		{`{"ops": [{}], "x": 1}`, "the change set has unknown key(s): x; its keys are expect, ops, replace"},
		{`{"expect": 3, "ops": [{}]}`, "expect must be a revision such as the one `relay-roles show --json` prints"},
	} {
		_, err := ParseChangeSet(c.text)
		if code(err) != "usage" || err.Error() != c.message {
			t.Errorf("ParseChangeSet(%s) = %v; want %s", c.text, err, c.message)
		}
	}
	cs, err := ParseChangeSet(`{"expect": "abc", "ops": [{"op": "add", "role": "gate", "ref": "g"},` +
		` {"op": "move", "id": "@g", "last": true}, {"op": "move", "id": "@h", "last": true}, {"op": "remove"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if *cs.Expect != "abc" || len(cs.Ops) != 4 || cs.Ops[0].Problem != "" || cs.Ops[1].Problem != "" || cs.Ops[1].ID != "@g" {
		t.Errorf("ops = %+v", cs.Ops)
	}
	if want := `"id" '@h' names no earlier row step with that "ref"`; cs.Ops[2].Problem != want {
		t.Errorf("unknown ref problem = %q; want %q", cs.Ops[2].Problem, want)
	}
	if cs.Ops[3].Problem == "" {
		t.Error("a remove with no id has no problem")
	}
}

func replaceOf(t *testing.T, m *Matrix) *Replace {
	t.Helper()
	d := m.ToDict()
	data, err := jsonio.Encode(jsonio.Object{{Key: "replace", Value: jsonio.Object{d[1], d[2]}}})
	if err != nil {
		t.Fatal(err)
	}
	cs, err := ParseChangeSet(string(data))
	if err != nil {
		t.Fatal(err)
	}
	return cs.Replace
}

func stepList(steps []*Op) string {
	var out []string
	for _, s := range steps {
		out = append(out, s.Op+" "+s.ID+s.Problem)
	}
	return strings.Join(out, "; ")
}

// A replace equal to the matrix derives no step; reordering derives moves,
// and a row or rule left out derives its remove.
func TestReplaceSteps(t *testing.T) {
	m := Skeleton(1, 1)
	if steps := ReplaceSteps(m, replaceOf(t, m)); len(steps) != 0 {
		t.Errorf("replace equal to the matrix derives %s", stepList(steps))
	}
	want := m.Clone()
	want.Rows = []*Row{want.Rows[2], want.Rows[0]}
	want.Rules = want.Rules[1:2]
	got := stepList(ReplaceSteps(m, replaceOf(t, want)))
	if !strings.HasPrefix(got, "remove r2; remove r4; ") || !strings.Contains(got, "move r3") ||
		!strings.Contains(got, "rule-remove u1; ") || strings.Contains(got, "rule-remove u2") || strings.Contains(got, "set ") {
		t.Errorf("steps = %s", got)
	}
}
