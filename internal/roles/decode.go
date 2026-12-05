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

// Reading a matrix as Python's RoleMatrix.from_dict does. A wrong shape is
// code corrupt with the text of the exception Python raises (a missing key
// is its KeyError, the quoted key); the store names the file in front of it.
// A version newer than Version is code schema_too_new.

// pyRepr is Python's repr() of a decoded JSON value.
func pyRepr(v jsonio.Value) string {
	switch x := v.(type) {
	case nil, jsonio.Null:
		return "None"
	case jsonio.Bool:
		if x {
			return "True"
		}
		return "False"
	case jsonio.String:
		return pytext.Repr(string(x))
	case jsonio.Array:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = pyRepr(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case jsonio.Object:
		parts := make([]string, len(x))
		for i, m := range x {
			parts[i] = pytext.Repr(m.Key) + ": " + pyRepr(m.Value)
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	b, err := jsonio.EncodeCompact(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return strings.TrimSuffix(string(b), "\n")
}

// pyInt is a JSON value read as a Python int: a whole-number literal. A bool
// is not one here, as the matrix checks refuse it first.
func pyInt(v jsonio.Value) (int, bool) {
	switch x := v.(type) {
	case jsonio.Int:
		return int(x), true
	case jsonio.Number:
		if strings.ContainsAny(string(x), ".eE") {
			return 0, false
		}
		n, err := strconv.Atoi(string(x))
		if err != nil {
			// Too large for an int: still a Python int, and never a score.
			return 1 << 62, true
		}
		return n, true
	}
	return 0, false
}

// isInt reports whether v is a JSON integer (not a bool or a float).
func isInt(v jsonio.Value) bool { _, ok := pyInt(v); return ok }

// dict is a JSON object read with Python's d[key] lookups.
type dict jsonio.Object

func asDict(v jsonio.Value, what string) (dict, error) {
	o, ok := v.(jsonio.Object)
	if !ok {
		return nil, corrupt("%s must be an object", what)
	}
	return dict(o), nil
}

func (d dict) get(key string) (jsonio.Value, bool) {
	for _, m := range d {
		if m.Key == key {
			return m.Value, true
		}
	}
	return nil, false
}

// must is d[key]: a missing key is Python's KeyError text.
func (d dict) must(key string) (jsonio.Value, error) {
	if v, ok := d.get(key); ok {
		return v, nil
	}
	return nil, corrupt("%s", pytext.Repr(key))
}

func (d dict) text(name string) (string, error) {
	v, err := d.must(name)
	if err != nil {
		return "", err
	}
	s, ok := v.(jsonio.String)
	if !ok {
		return "", corrupt("%s must be text", name)
	}
	return string(s), nil
}

func textList(name string, v jsonio.Value) ([]string, error) {
	a, ok := v.(jsonio.Array)
	if !ok {
		return nil, corrupt("%s must be a list of text", name)
	}
	out := []string{}
	for _, e := range a {
		s, ok := e.(jsonio.String)
		if !ok {
			return nil, corrupt("%s must be a list of text", name)
		}
		out = append(out, string(s))
	}
	return out, nil
}

func ints(name string, v jsonio.Value) ([]int, error) {
	a, ok := v.(jsonio.Array)
	if !ok {
		return nil, corrupt("%s must be a list", name)
	}
	out := []int{}
	for _, e := range a {
		n, ok := pyInt(e)
		if !ok || !slices.Contains(Scores, n) {
			return nil, corrupt("%s holds %s; each must be 1, 2 or 3", name, pyRepr(e))
		}
		out = append(out, n)
	}
	return out, nil
}

// whenFromDict reads a row's conditions. A matrix written before slivers
// existed has no sliver key; it means either.
func whenFromDict(v jsonio.Value) (When, error) {
	d, err := asDict(v, "when")
	if err != nil {
		return When{}, err
	}
	var flags [3]*bool
	for i, name := range []string{"well_specified", "split", "sliver"} {
		value, ok := d.get(name)
		if !ok && name != "sliver" {
			return When{}, corrupt("%s", pytext.Repr(name))
		}
		switch x := value.(type) {
		case nil, jsonio.Null:
		case jsonio.Bool:
			b := bool(x)
			flags[i] = &b
		default:
			return When{}, corrupt("%s must be true, false or null", name)
		}
	}
	w := When{WellSpecified: flags[0], Split: flags[1], Sliver: flags[2]}
	raw, err := d.must("size")
	if err != nil {
		return When{}, err
	}
	if w.Size, err = textList("size", raw); err != nil {
		return When{}, err
	}
	for _, c := range []struct {
		name string
		dst  *[]int
	}{{"effort", &w.Effort}, {"importance", &w.Importance}, {"urgency", &w.Urgency}} {
		raw, err := d.must(c.name)
		if err != nil {
			return When{}, err
		}
		if *c.dst, err = ints(c.name, raw); err != nil {
			return When{}, err
		}
	}
	return w, nil
}

func rowFromDict(v jsonio.Value) (*Row, error) {
	d, err := asDict(v, "a row")
	if err != nil {
		return nil, err
	}
	r := &Row{}
	if r.Role, err = d.text("role"); err != nil {
		return nil, err
	}
	if !slices.Contains(Names, r.Role) {
		return nil, corrupt("role %s is not one of %s", pytext.Repr(r.Role), strings.Join(Names, ", "))
	}
	if r.ID, err = d.text("id"); err != nil {
		return nil, err
	}
	when, err := d.must("when")
	if err != nil {
		return nil, err
	}
	if r.When, err = whenFromDict(when); err != nil {
		return nil, err
	}
	for _, f := range []struct {
		name string
		dst  *string
	}{{"agent", &r.Agent}, {"vendor", &r.Vendor}, {"model", &r.Model}, {"reasoning", &r.Reasoning}, {"note", &r.Note}} {
		if *f.dst, err = d.text(f.name); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func ruleFromDict(v jsonio.Value) (*Rule, error) {
	d, err := asDict(v, "a rule")
	if err != nil {
		return nil, err
	}
	r := &Rule{}
	if r.ID, err = d.text("id"); err != nil {
		return nil, err
	}
	if r.Text, err = d.text("text"); err != nil {
		return nil, err
	}
	return r, nil
}

func list(d dict, key string) (jsonio.Array, error) {
	v, err := d.must(key)
	if err != nil {
		return nil, err
	}
	a, ok := v.(jsonio.Array)
	if !ok {
		return nil, corrupt("%s must be a list", key)
	}
	return a, nil
}

// MatrixFromDict reads a matrix of schema 1 to Version. An older file loads
// as it is and is stamped Version, so the next write is current; nothing is
// written here.
func MatrixFromDict(v jsonio.Value) (*Matrix, error) {
	d, err := asDict(v, "relay-roles.json")
	if err != nil {
		return nil, err
	}
	raw, err := d.must("version")
	if err != nil {
		return nil, err
	}
	version, ok := pyInt(raw)
	if !ok {
		return nil, corrupt("version must be a number")
	}
	if version > Version {
		return nil, &serr.SlicerError{Code: "schema_too_new",
			Message: fmt.Sprintf("relay-roles.json schema %d is newer than %d; Upgrade slicer", version, Version)}
	}
	m := &Matrix{Version: Version}
	rows, err := list(d, "rows")
	if err != nil {
		return nil, err
	}
	for _, rv := range rows {
		r, err := rowFromDict(rv)
		if err != nil {
			return nil, err
		}
		m.Rows = append(m.Rows, r)
	}
	rules, err := list(d, "rules")
	if err != nil {
		return nil, err
	}
	for _, rv := range rules {
		r, err := ruleFromDict(rv)
		if err != nil {
			return nil, err
		}
		m.Rules = append(m.Rules, r)
	}
	rowIDs, ruleIDs := map[string]bool{}, map[string]bool{}
	for _, r := range m.Rows {
		if rowIDs[r.ID] {
			return nil, corrupt("two rows share an id")
		}
		rowIDs[r.ID] = true
	}
	for _, r := range m.Rules {
		if ruleIDs[r.ID] {
			return nil, corrupt("two rules share an id")
		}
		ruleIDs[r.ID] = true
	}
	nextRow, err := d.must("next_row")
	if err != nil {
		return nil, err
	}
	nextRule, err := d.must("next_rule")
	if err != nil {
		return nil, err
	}
	var ok1, ok2 bool
	m.NextRow, ok1 = pyInt(nextRow)
	m.NextRule, ok2 = pyInt(nextRule)
	if !ok1 || !ok2 || m.NextRow < 1 || m.NextRule < 1 {
		return nil, corrupt("next_row and next_rule must be positive numbers")
	}
	return m, nil
}
