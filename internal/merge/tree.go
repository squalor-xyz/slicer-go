package merge

import (
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
)

// The three-way merge of decoded JSON. A nil Value stands for a key or record
// that is absent, which merges like any other value.

// tree merges three documents into two: one that takes ours at every conflict
// and one that takes theirs. They are equal when there is no conflict.
type tree struct {
	conflicts []string
	// special, when set, merges the paths with a rule of their own and
	// reports false for the rest. It is asked before any other rule.
	special func(path []string, base, ours, theirs jsonio.Value) (jsonio.Value, jsonio.Value, bool)
	// forced are the keys of records that conflict whenever ours and theirs
	// differ, even if only one of them changed the record.
	forced map[string]bool
}

func (m *tree) conflict(path []string, ours, theirs jsonio.Value) (jsonio.Value, jsonio.Value) {
	m.conflicts = append(m.conflicts, strings.Join(path, "/"))
	return ours, theirs
}

// settled is the rule for any value: equal sides agree, and a side equal to
// the base yields to the other.
func settled(base, ours, theirs jsonio.Value) (jsonio.Value, bool) {
	switch {
	case equal(ours, theirs):
		return ours, true
	case equal(ours, base):
		return theirs, true
	case equal(theirs, base):
		return ours, true
	}
	return nil, false
}

// value merges one value. Objects merge key by key; everything else that both
// sides changed differently is a conflict.
func (m *tree) value(path []string, base, ours, theirs jsonio.Value) (jsonio.Value, jsonio.Value) {
	if m.special != nil {
		if o, t, ok := m.special(path, base, ours, theirs); ok {
			return o, t
		}
	}
	if v, ok := settled(base, ours, theirs); ok {
		return v, v
	}
	o, isOurs := ours.(jsonio.Object)
	t, isTheirs := theirs.(jsonio.Object)
	b, isBase := base.(jsonio.Object)
	if isOurs && isTheirs && (isBase || base == nil) {
		return m.object(path, b, o, t)
	}
	return m.conflict(path, ours, theirs)
}

// object merges two objects key by key against the base. When both sides
// reordered the keys, ours wins.
func (m *tree) object(path []string, base, ours, theirs jsonio.Object) (jsonio.Object, jsonio.Object) {
	x, y := map[string]jsonio.Value{}, map[string]jsonio.Value{}
	for _, key := range walk(keysOf(ours), keysOf(theirs)) {
		at := append(slices.Clip(path), key)
		b, o, t := get(base, key), get(ours, key), get(theirs, key)
		if v := nextID(at, b, o, t); v != nil {
			x[key], y[key] = v, v
		} else {
			x[key], y[key] = m.value(at, b, o, t)
		}
	}
	keys, _, _ := order(keysOf(base), keysOf(ours), keysOf(theirs))
	left, right := jsonio.Object{}, jsonio.Object{}
	for _, key := range keys {
		if v := x[key]; v != nil {
			left = append(left, jsonio.Member{Key: key, Value: v})
		}
		if v := y[key]; v != nil {
			right = append(right, jsonio.Member{Key: key, Value: v})
		}
	}
	return left, right
}

// walk is the order values are merged in, and so the order conflicts are
// listed: ours' keys, then the ones only theirs has. A key only the base has
// was deleted by both and needs no merge.
func walk(ours, theirs []string) []string {
	seen := set(ours)
	out := slices.Clone(ours)
	for _, k := range theirs {
		if !seen[k] {
			out = append(out, k)
		}
	}
	return out
}

// nextID is the id counter rule: index.json's next_id and the catalog's take
// the largest of the three integers, so no issued id is issued again. It
// returns nil where the ordinary rule applies. The catalog's counter may be
// absent from the base.
func nextID(path []string, base, ours, theirs jsonio.Value) jsonio.Value {
	values := []jsonio.Value{base, ours, theirs}
	switch {
	case slices.Equal(path, []string{"next_id"}):
	case slices.Equal(path, []string{"catalog", "next_id"}):
		if base == nil {
			values = values[1:]
		}
	default:
		return nil
	}
	var largest *big.Int
	var out jsonio.Value
	for _, v := range values {
		n, ok := integer(v)
		if !ok {
			return nil
		}
		if largest == nil || n.Cmp(largest) > 0 {
			largest, out = n, v
		}
	}
	return out
}

// record is one entry of a list that merges by identity: key tells entries
// apart and name is how a conflict path calls it.
type record struct {
	key, name string
	value     jsonio.Value
}

// records merges lists entry by entry. An entry both sides added differently
// is one conflict; so is a pair of different reorderings, as "order".
func (m *tree) records(path []string, base, ours, theirs []record) (jsonio.Array, jsonio.Array) {
	baseKeys, baseAt := index(base)
	oursKeys, oursAt := index(ours)
	theirsKeys, theirsAt := index(theirs)
	keys, theirKeys, reordered := order(baseKeys, oursKeys, theirsKeys)
	left, right := map[string]jsonio.Value{}, map[string]jsonio.Value{}
	for _, key := range walk(oursKeys, theirsKeys) {
		b, o, t := baseAt[key], oursAt[key], theirsAt[key]
		name := o.name
		if o.value == nil {
			name = t.name
		}
		at := append(slices.Clip(path), name)
		addedTwice := b.value == nil && o.value != nil && t.value != nil
		if (m.forced[key] || addedTwice) && !equal(o.value, t.value) {
			left[key], right[key] = m.conflict(at, o.value, t.value)
			continue
		}
		left[key], right[key] = m.value(at, b.value, o.value, t.value)
	}
	if reordered {
		m.conflicts = append(m.conflicts, strings.Join(append(slices.Clip(path), "order"), "/"))
	}
	collect := func(keys []string, values map[string]jsonio.Value) jsonio.Array {
		out := jsonio.Array{}
		for _, key := range keys {
			if v := values[key]; v != nil {
				out = append(out, v)
			}
		}
		return out
	}
	return collect(keys, left), collect(theirKeys, right)
}

// index lists the keys in first-seen order; a repeated key takes its last
// entry, as in a Python dict.
func index(list []record) ([]string, map[string]record) {
	var keys []string
	at := map[string]record{}
	for _, r := range list {
		if _, seen := at[r.key]; !seen {
			keys = append(keys, r.key)
		}
		at[r.key] = r
	}
	return keys, at
}

// order arranges the keys of ours and theirs around the anchors, the keys all
// three share. The anchors are in the order of the side that moved them, ours
// when neither or both did. Every other key goes behind the anchor it follows
// on its side, or before the first one: ours' keys, then theirs'. A key on
// both sides takes the earlier of its two places. When both moved the anchors
// differently, reordered is true and theirsOrder is the arrangement led by
// theirs; otherwise it equals merged.
func order(base, ours, theirs []string) (merged, theirsOrder []string, reordered bool) {
	inBase, inOurs, inTheirs := set(base), set(ours), set(theirs)
	anchor := func(k string) bool { return inBase[k] && inOurs[k] && inTheirs[k] }
	// split separates a side into its anchors, the keys before the first of
	// them and the keys behind each.
	split := func(keys []string) (anchors, head []string, behind map[string][]string) {
		behind = map[string][]string{}
		for _, k := range keys {
			switch {
			case anchor(k):
				anchors = append(anchors, k)
			case len(anchors) == 0:
				head = append(head, k)
			default:
				last := anchors[len(anchors)-1]
				behind[last] = append(behind[last], k)
			}
		}
		return anchors, head, behind
	}
	b, _, _ := split(base)
	o, oursHead, oursBehind := split(ours)
	t, theirsHead, theirsBehind := split(theirs)
	arrange := func(lead []string) []string {
		var out []string
		placed := map[string]bool{}
		place := func(runs ...[]string) {
			for _, run := range runs {
				for _, k := range run {
					if !placed[k] {
						placed[k] = true
						out = append(out, k)
					}
				}
			}
		}
		place(oursHead, theirsHead)
		for _, k := range lead {
			place([]string{k}, oursBehind[k], theirsBehind[k])
		}
		return out
	}
	oursMoved, theirsMoved := !slices.Equal(o, b), !slices.Equal(t, b)
	if theirsMoved && !oursMoved {
		merged = arrange(t)
	} else {
		merged = arrange(o)
	}
	if oursMoved && theirsMoved && !slices.Equal(o, t) {
		return merged, arrange(t), true
	}
	return merged, merged, false
}

func set(keys []string) map[string]bool {
	out := make(map[string]bool, len(keys))
	for _, k := range keys {
		out[k] = true
	}
	return out
}

func keysOf(o jsonio.Object) []string {
	out := make([]string, len(o))
	for i, m := range o {
		out[i] = m.Key
	}
	return out
}

// get returns the value of key in o, or nil when it is absent.
func get(o jsonio.Object, key string) jsonio.Value {
	for _, m := range o {
		if m.Key == key {
			return m.Value
		}
	}
	return nil
}

// equal is Python's _same: the two values are of one type and alike, so the
// integer 1, the float 1.0 and true are three different values. Key order
// does not matter.
func equal(a, b jsonio.Value) bool {
	return kind(a) == kind(b) && alike(a, b)
}

// kind names the Python type of a value.
func kind(v jsonio.Value) string {
	if _, ok := integer(v); ok {
		return "int"
	}
	if _, ok := float(v); ok {
		return "float"
	}
	return fmt.Sprintf("%T", v)
}

// alike is Python's ==, which is what compares the members of a list or an
// object: there numbers and booleans compare by value.
func alike(a, b jsonio.Value) bool {
	switch x := a.(type) {
	case nil:
		return b == nil
	case jsonio.Object:
		y, ok := b.(jsonio.Object)
		if !ok || len(x) != len(y) {
			return false
		}
		for _, m := range x {
			if !alike(m.Value, get(y, m.Key)) {
				return false
			}
		}
		return true
	case jsonio.Array:
		y, ok := b.(jsonio.Array)
		return ok && slices.EqualFunc(x, y, alike)
	}
	if x, ok := numeric(a); ok {
		y, ok := numeric(b)
		return ok && x == y
	}
	return a == b
}

// numeric writes the exact value of a number or boolean. NaN is alike to
// itself, as the one NaN Python's decoder returns is.
func numeric(v jsonio.Value) (string, bool) {
	if b, ok := v.(jsonio.Bool); ok {
		if b {
			return "1", true
		}
		return "0", true
	}
	if n, ok := integer(v); ok {
		return new(big.Rat).SetInt(n).RatString(), true
	}
	if f, ok := float(v); ok {
		if r := new(big.Rat).SetFloat64(f); r != nil {
			return r.RatString(), true
		}
		return strconv.FormatFloat(f, 'g', -1, 64), true
	}
	return "", false
}

// integer reads a JSON integer.
func integer(v jsonio.Value) (*big.Int, bool) {
	switch x := v.(type) {
	case jsonio.Int:
		return big.NewInt(int64(x)), true
	case jsonio.Number:
		return new(big.Int).SetString(string(x), 10)
	}
	return nil, false
}

// float reads a JSON number written with a fraction or exponent.
func float(v jsonio.Value) (float64, bool) {
	switch x := v.(type) {
	case jsonio.Float:
		return float64(x), true
	case jsonio.Number:
		if !strings.ContainsAny(string(x), ".eE") {
			return 0, false
		}
		// Out of range gives ±Inf or 0, as Python's float() does.
		f, _ := strconv.ParseFloat(string(x), 64)
		return f, true
	}
	return 0, false
}
