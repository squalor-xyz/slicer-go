package merge

import (
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

// IndexResult is what Index found. Unless it is the zero value, ours holds
// conflict markers and Git must treat the file as conflicted.
type IndexResult struct {
	// Problems are what a merge without conflicts would have broken that no
	// version already had, for example a dependency on a deleted item.
	Problems []string
	// Conflicts are the paths both sides changed differently, for example
	// items/S01/readiness.
	Conflicts []string
	// Unreadable reports that an input is not an index, so the three files
	// were merged as text.
	Unreadable bool
}

// Index merges index.json: items, catalog records and note records by id,
// other objects key by key, and next_id by the largest value.
func Index(base, ours, theirs string) (IndexResult, error) {
	var texts [3]string
	for i, path := range []string{base, ours, theirs} {
		text, err := readText(path)
		if err != nil {
			return IndexResult{}, err
		}
		texts[i] = text
	}
	var docs [3]jsonio.Object
	var sides [3]*model.Index
	for i, text := range texts {
		doc, parsed, ok := readIndex(text)
		if !ok {
			return IndexResult{Unreadable: true}, mergeText(ours, texts)
		}
		docs[i], sides[i] = doc, parsed
	}
	// walk merges the documents with the items named in forced marked.
	walk := func(forced map[string]bool) (jsonio.Object, jsonio.Object, []string) {
		m := &tree{forced: forced}
		m.special = m.indexRules
		left, right := m.object(nil, docs[0], docs[1], docs[2])
		return left, right, m.conflicts
	}
	left, right, conflicts := walk(nil)
	result := IndexResult{Conflicts: conflicts}
	reasons := map[string]string{}
	if len(conflicts) == 0 {
		merged, err := model.IndexFromDict(left)
		if err != nil {
			// Each side loads; what they merge to need not. No item can be
			// named, so both files are kept whole.
			result.Problems = []string{"the merged index does not load: " + err.Error()}
			return result, jsonio.WriteAtomic(ours, []byte(wholeFile(texts[1], texts[2])))
		}
		_, oursItems := index(byID(itemsOf(docs[1])))
		_, theirsItems := index(byID(itemsOf(docs[2])))
		forced := map[string]bool{}
		for _, p := range newProblems(sides, merged) {
			result.Problems = append(result.Problems, p.text)
			// An item the two sides agree on cannot be shown as a conflict.
			marked := false
			for _, id := range p.items {
				if !equal(oursItems[id].value, theirsItems[id].value) {
					forced[id], reasons[id], marked = true, p.text, true
				}
			}
			if !marked {
				return result, jsonio.WriteAtomic(ours, []byte(wholeFile(texts[1], texts[2])))
			}
		}
		if len(forced) == 0 {
			return result, writeJSON(ours, left)
		}
		left, right, _ = walk(forced)
	}
	a, err := jsonio.Encode(left)
	if err != nil {
		return IndexResult{}, err
	}
	b, err := jsonio.Encode(right)
	if err != nil {
		return IndexResult{}, err
	}
	return result, jsonio.WriteAtomic(ours, []byte(markers(string(a), string(b), reasons)))
}

func itemsOf(doc jsonio.Object) jsonio.Array {
	items, _ := get(doc, "items").(jsonio.Array)
	return items
}

// readIndex decodes text if it is an index this build can read.
func readIndex(text string) (jsonio.Object, *model.Index, bool) {
	v, err := jsonio.Decode([]byte(text))
	if err != nil {
		return nil, nil, false
	}
	doc, ok := v.(jsonio.Object)
	if !ok || get(doc, "items") == nil {
		return nil, nil, false
	}
	parsed, err := model.IndexFromDict(doc)
	if err != nil {
		return nil, nil, false
	}
	seen := map[string]bool{}
	for _, item := range parsed.Items {
		if seen[item.ID] {
			return nil, nil, false
		}
		seen[item.ID] = true
	}
	return doc, parsed, true
}

// indexRules are the paths of index.json that do not merge key by key.
func (m *tree) indexRules(path []string, base, ours, theirs jsonio.Value) (jsonio.Value, jsonio.Value, bool) {
	b, isBase := base.(jsonio.Array)
	o, isOurs := ours.(jsonio.Array)
	t, isTheirs := theirs.(jsonio.Array)
	// A side without the list has no records of it.
	listed := (isBase || base == nil) && (isOurs || ours == nil) && (isTheirs || theirs == nil)
	if slices.Equal(path, []string{"items"}) || slices.Equal(path, []string{"catalog", "records"}) {
		// Merged by id even when only one side changed the list, so that a
		// forced record is marked.
		if !listed {
			return nil, nil, false
		}
		left, right := m.records(path, byID(b), byID(o), byID(t))
		return left, right, true
	}
	if len(path) != 3 || path[0] != "items" {
		return nil, nil, false
	}
	if _, ok := settled(base, ours, theirs); ok {
		return nil, nil, false
	}
	switch {
	case path[2] == "readiness":
		// A readiness attestation is one fact: its fields are never mixed.
		x, y := m.conflict(path, ours, theirs)
		return x, y, true
	case path[2] == "note_records" && listed && isOurs && isTheirs:
		left, right := m.notes(path, b, o, t)
		return left, right, true
	}
	return nil, nil, false
}

// byID keys the records of a readable index by their id.
func byID(list jsonio.Array) []record {
	out := make([]record, 0, len(list))
	for _, v := range list {
		o, _ := v.(jsonio.Object)
		id, _ := get(o, "id").(jsonio.String)
		out = append(out, record{string(id), string(id), v})
	}
	return out
}

// writtenNote is a stored note record in its written-out form: the model's keys
// in its order, each one the record omits at the model's default, then any
// other keys it has.
func writtenNote(v jsonio.Value) jsonio.Value {
	stored, _ := v.(jsonio.Object)
	out := jsonio.Object{}
	known := map[string]bool{}
	for _, k := range (&model.NoteRecord{}).PersistedDict() {
		known[k.Key] = true
		value := get(stored, k.Key)
		if value == nil {
			value = k.Value
		}
		out = append(out, jsonio.Member{Key: k.Key, Value: value})
	}
	for _, m := range stored {
		if !known[m.Key] {
			out = append(out, m)
		}
	}
	return out
}

// notes merges note records by id as whole records and orders them by
// created_at; equal times keep ours' notes first, then those only theirs has.
// Two records with one id on a side leave nothing to match by, so the lists
// conflict as one value.
func (m *tree) notes(path []string, base, ours, theirs jsonio.Array) (jsonio.Value, jsonio.Value) {
	var keys []string
	var at [3]map[string]record
	for i, list := range []jsonio.Array{base, ours, theirs} {
		written := make(jsonio.Array, len(list))
		for j, v := range list {
			written[j] = writtenNote(v)
		}
		ids, records := index(byID(written))
		if len(ids) != len(list) {
			return m.conflict(path, ours, theirs)
		}
		at[i] = records
		if i > 0 {
			for _, id := range ids {
				if i == 1 || at[1][id].value == nil {
					keys = append(keys, id)
				}
			}
		}
	}
	left, right := jsonio.Array{}, jsonio.Array{}
	for _, id := range keys {
		b, o, t := at[0][id].value, at[1][id].value, at[2][id].value
		x, ok := settled(b, o, t)
		y := x
		if !ok {
			x, y = m.conflict(path, o, t)
		}
		if x != nil {
			left = append(left, x)
		}
		if y != nil {
			right = append(right, y)
		}
	}
	created := func(v jsonio.Value) string {
		note, _ := v.(jsonio.Object)
		at, _ := get(note, "created_at").(jsonio.String)
		return string(at)
	}
	for _, list := range []jsonio.Array{left, right} {
		slices.SortStableFunc(list, func(a, b jsonio.Value) int { return strings.Compare(created(a), created(b)) })
	}
	return left, right
}

// markers joins two renderings into one text, with each run of differing lines
// between conflict markers. reasons says why an item's lines are marked.
func markers(ours, theirs string, reasons map[string]string) string {
	a := strings.Split(strings.TrimSuffix(ours, "\n"), "\n")
	b := strings.Split(strings.TrimSuffix(theirs, "\n"), "\n")
	aOwners, bOwners := owners(a), owners(b)
	var out []string
	for _, h := range render.Hunks(a, b) {
		if h.Equal {
			out = append(out, a[h.I1:h.I2]...)
			continue
		}
		var found []string
		for _, id := range slices.Concat(aOwners[h.I1:h.I2], bOwners[h.J1:h.J2]) {
			if reason := reasons[id]; reason != "" {
				found = append(found, reason)
			}
		}
		slices.Sort(found)
		why := strings.Join(slices.Compact(found), "; ")
		if why != "" {
			why = " (" + why + ")"
		}
		out = append(out, "<<<<<<< ours"+why)
		out = append(out, a[h.I1:h.I2]...)
		out = append(out, "=======")
		out = append(out, b[h.J1:h.J2]...)
		out = append(out, ">>>>>>> theirs"+why)
	}
	return strings.Join(out, "\n") + "\n"
}

// owners names the item each line of an encoded index belongs to, or "". Items
// are found by their indentation: a JSON string holds no raw newline, so no
// value can imitate it.
func owners(lines []string) []string {
	out := make([]string, len(lines))
	start := -1
	for n, line := range lines {
		switch {
		case line == "    {":
			start = n
		case start >= 0 && (line == "    }" || line == "    },"):
			for _, member := range lines[start:n] {
				if id, ok := strings.CutPrefix(member, `      "id": "`); ok && strings.HasSuffix(id, `",`) {
					for i := start; i <= n; i++ {
						out[i] = strings.TrimSuffix(id, `",`)
					}
					break
				}
			}
			start = -1
		}
	}
	return out
}

// counterLine is index.json's own next_id: only a top-level key has the
// writer's two-space indent.
var counterLine = regexp.MustCompile(`(?m)^  "next_id": (\d+)(,?)$`)

// settleCounter gives each text the largest next_id of the three, so that the
// line merge does not call the counter a conflict. Texts that do not each have
// exactly one are left as they are.
func settleCounter(texts [3]string) [3]string {
	var top *big.Int
	for _, text := range texts {
		found := counterLine.FindAllStringSubmatch(text, -1)
		if len(found) != 1 {
			return texts
		}
		n, ok := new(big.Int).SetString(found[0][1], 10)
		if !ok {
			return texts
		}
		if top == nil || n.Cmp(top) > 0 {
			top = n
		}
	}
	for i, text := range texts {
		texts[i] = counterLine.ReplaceAllString(text, `  "next_id": `+top.String()+`${2}`)
	}
	return texts
}

// mergeText writes into path Git's line merge of the three texts, run in the
// working directory so the repository's merge settings apply. A merge Git
// calls clean is still written as one conflict, of the texts as they came: a
// file that cannot be read as an index is never reported merged.
func mergeText(path string, texts [3]string) error {
	dir, err := os.MkdirTemp("", "slicer-merge-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	var paths [3]string
	counted := settleCounter(texts)
	for i, name := range []string{"base", "ours", "theirs"} {
		paths[i] = filepath.Join(dir, name)
		if err := os.WriteFile(paths[i], []byte(counted[i]), 0o600); err != nil {
			return err
		}
	}
	conflicts, merged, err := vcs.MergeFile(".", paths[0], paths[1], paths[2])
	if err != nil {
		return err
	}
	if conflicts == 0 {
		merged = wholeFile(texts[1], texts[2])
	}
	return jsonio.WriteAtomic(path, []byte(merged))
}

// wholeFile keeps both versions complete, as one conflict.
func wholeFile(ours, theirs string) string {
	line := func(s string) string {
		if s != "" && !strings.HasSuffix(s, "\n") {
			return s + "\n"
		}
		return s
	}
	return "<<<<<<< ours\n" + line(ours) + "=======\n" + line(theirs) + ">>>>>>> theirs\n"
}
