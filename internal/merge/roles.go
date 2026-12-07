package merge

import (
	"fmt"
	"math/big"
	"slices"
	"strings"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/roles"
)

// Reissue is a relay roles row or rule that theirs added under an id ours had
// issued too; it took the id New.
type Reissue struct{ Kind, Old, New string }

// matrixLists are the keyed lists of relay-roles.json, in the order they are
// merged.
var matrixLists = []struct{ key, kind, prefix, counter string }{
	{"rows", "row", "r", "next_row"},
	{"rules", "rule", "u", "next_rule"},
}

// Roles merges relay-roles.json. Every input is read as the current schema,
// rows and rules merge by id field by field, and an id issued on both sides is
// reissued. Any conflict refuses the whole merge and leaves ours unchanged.
func Roles(base, ours, theirs string) ([]Reissue, error) {
	var docs [3]jsonio.Object
	for i, side := range []struct{ name, path string }{{"base", base}, {"ours", ours}, {"theirs", theirs}} {
		doc, err := readMatrix(side.name, side.path)
		if err != nil {
			return nil, err
		}
		docs[i] = doc
	}
	m := &tree{}
	var reissued []Reissue
	out := jsonio.Object{{Key: "version", Value: jsonio.Int(roles.Version)}}
	counters := jsonio.Object{}
	for _, list := range matrixLists {
		var next *big.Int
		for _, doc := range docs {
			if n, _ := integer(get(doc, list.counter)); next == nil || n.Cmp(next) > 0 {
				next = n
			}
		}
		var sides [3][]record
		for i, doc := range docs {
			a, _ := get(doc, list.key).(jsonio.Array)
			sides[i] = byID(a)
		}
		_, inBase := index(sides[0])
		_, inOurs := index(sides[1])
		from, _ := integer(get(docs[0], list.counter))
		to, _ := integer(get(docs[1], list.counter))
		for i, r := range sides[2] {
			if _, old := inBase[r.key]; old {
				continue
			}
			// Ours issued the id too if it holds another record under it, or if
			// its counter passed the number since the base.
			mine, held := inOurs[r.key]
			n, numbered := number(r.key, list.prefix)
			passed := numbered && n.Cmp(from) >= 0 && n.Cmp(to) < 0
			if held && equal(mine.value, r.value) || !held && !passed {
				continue
			}
			id := list.prefix + next.String()
			next = new(big.Int).Add(next, big.NewInt(1))
			renamed := slices.Clone(r.value.(jsonio.Object))
			for j := range renamed {
				if renamed[j].Key == "id" {
					renamed[j].Value = jsonio.String(id)
				}
			}
			sides[2][i] = record{id, id, renamed}
			reissued = append(reissued, Reissue{list.kind, r.key, id})
		}
		merged, _ := m.records([]string{list.key}, sides[0], sides[1], sides[2])
		out = append(out, jsonio.Member{Key: list.key, Value: merged})
		counters = append(counters, jsonio.Member{Key: list.counter, Value: jsonio.Number(next.String())})
	}
	if len(m.conflicts) > 0 {
		return nil, &serr.SlicerError{Code: "merge_conflict", Message: "both sides changed the same relay roles value differently: " +
			conflictList(m.conflicts) + ". Nothing was merged and the file is unchanged; keep one side with " +
			"`git checkout --ours|--theirs .slicer/relay-roles.json`, `git add` it, finish the merge, then re-apply the other side's changes " +
			"(every row and rule it added or edited, not only the conflicting value) with `slicer relay-roles`."}
	}
	return reissued, writeJSON(ours, append(out, counters...))
}

// readMatrix reads one side as the current schema. An empty base is an empty
// matrix: the file was added on both branches.
func readMatrix(side, path string) (jsonio.Object, error) {
	text, err := readText(path)
	if err != nil {
		return nil, err
	}
	if side == "base" && strings.TrimSpace(text) == "" {
		return (&roles.Matrix{Version: roles.Version, NextRow: 1, NextRule: 1}).ToDict(), nil
	}
	refuse := func(detail string) error {
		return &serr.SlicerError{Code: "corrupt", Message: "the " + side + " version of relay-roles.json is not a relay roles matrix (" +
			detail + "); nothing was merged and the file is unchanged"}
	}
	v, err := jsonio.Decode([]byte(text))
	if err != nil {
		return nil, refuse(err.Error())
	}
	doc, ok := v.(jsonio.Object)
	if !ok {
		return nil, refuse("not an object")
	}
	if version, ok := integer(get(doc, "version")); ok && version.Cmp(big.NewInt(roles.Version)) > 0 {
		return nil, &serr.SlicerError{Code: "schema_too_new", Message: fmt.Sprintf(
			"relay-roles.json: written by a newer slicer (schema %s; this build knows %d). Upgrade slicer to open this project.",
			version, roles.Version)}
	}
	matrix, err := roles.MatrixFromDict(doc)
	if err != nil {
		return nil, refuse(err.Error())
	}
	out := matrix.ToDict()
	// A counter at or below an id in use would issue that id again.
	for _, list := range matrixLists {
		next, _ := integer(get(out, list.counter))
		a, _ := get(out, list.key).(jsonio.Array)
		for _, r := range byID(a) {
			if n, ok := number(r.key, list.prefix); ok && n.Cmp(next) >= 0 {
				return nil, refuse(fmt.Sprintf("%s %s is at or below an id in use", list.counter, next))
			}
		}
	}
	return out, nil
}

// number reads the number of a row or rule id.
func number(id, prefix string) (*big.Int, bool) {
	digits, ok := strings.CutPrefix(id, prefix)
	if !ok || digits == "" || strings.Trim(digits, "0123456789") != "" {
		return nil, false
	}
	return new(big.Int).SetString(digits, 10)
}
