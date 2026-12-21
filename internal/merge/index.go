package merge

import (
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

// IndexResult is what Index found. Git must treat the file as conflicted when
// Problems or Conflicts is non-empty. Ours then holds conflict markers, unless
// the only conflicts are inside item rows and no problem was found: then the
// split header is written clean and the markers are in those item files.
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
// other objects key by key, and next_id by the largest value. In the split
// layout each item's row is read from its item file in the merge's commits, and
// the result is the header with the ids.
func Index(base, ours, theirs string) (IndexResult, error) {
	return IndexIn("", base, ours, theirs)
}

// IndexIn is Index for the project that store.Discover finds from dir, "" being
// the working directory. A driver run by git starts at the top of the checkout,
// so a project below the top is named by dir.
func IndexIn(dir, base, ours, theirs string) (IndexResult, error) {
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
	split := 0
	for i, text := range texts {
		doc, parsed, ok := readIndex(text)
		if !ok {
			return IndexResult{Unreadable: true}, mergeText(ours, texts)
		}
		docs[i], sides[i] = doc, parsed
		if parsed.Split() {
			split++
		}
	}
	var result IndexResult
	if split > 0 {
		// A split side's rows are in its item files, and an inline side's are in
		// its text, so the merge needs all three in one layout.
		if split < len(texts) {
			result.Problems = []string{"the index layouts differ: one side is split and another is not; the merge needs all three in one layout"}
			return result, jsonio.WriteAtomic(ours, []byte(wholeFile(texts[1], texts[2])))
		}
		rows, err := itemRows(dir, sides)
		if err != nil {
			result.Problems = []string{"the item files cannot be read: " + err.Error()}
			return result, jsonio.WriteAtomic(ours, []byte(wholeFile(texts[1], texts[2])))
		}
		for i := range docs {
			docs[i] = inlineDoc(docs[i], rows[i])
			if sides[i], err = model.IndexFromDict(docs[i]); err != nil {
				result.Problems = []string{"the item files cannot be read: " + err.Error()}
				return result, jsonio.WriteAtomic(ours, []byte(wholeFile(texts[1], texts[2])))
			}
		}
	}
	// walk merges the documents with the items named in forced marked.
	walk := func(forced map[string]bool) (jsonio.Object, jsonio.Object, []string) {
		m := &tree{forced: forced}
		m.special = m.indexRules
		left, right := m.object(nil, docs[0], docs[1], docs[2])
		return left, right, m.conflicts
	}
	left, right, conflicts := walk(nil)
	result.Conflicts = conflicts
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
			return result, writeMerged(ours, left, merged, split > 0)
		}
		left, right, _ = walk(forced)
	}
	a, err := encodeShown(left, split > 0)
	if err != nil {
		return IndexResult{}, err
	}
	b, err := encodeShown(right, split > 0)
	if err != nil {
		return IndexResult{}, err
	}
	// The split form shows items by id, so a conflict inside one row can leave both
	// renderings equal. The header then has nothing to mark: the row's markers are
	// in its item file, so the header is written clean when neither side breaks a
	// rule. Otherwise both index texts are kept whole.
	if string(a) == string(b) {
		if split > 0 && len(result.Problems) == 0 {
			merged, ok := cleanMerge(sides, left)
			_, rightOK := cleanMerge(sides, right)
			if ok && rightOK {
				return result, writeMerged(ours, left, merged, true)
			}
		}
		return result, jsonio.WriteAtomic(ours, []byte(wholeFile(texts[1], texts[2])))
	}
	return result, jsonio.WriteAtomic(ours, []byte(markers(string(a), string(b), reasons)))
}

func itemsOf(doc jsonio.Object) jsonio.Array {
	items, _ := get(doc, "items").(jsonio.Array)
	return items
}

// readIndex decodes text if it is an index this build can merge, inline or
// split. A split index names its items by id; their rows are read from the
// item files by Index.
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

// inlineDoc is a split side with its rows in place of the ids, which is how the
// merge reads every side. It has no version, which reads as the inline layout;
// the merged index is written in the split layout again.
func inlineDoc(doc jsonio.Object, rows jsonio.Array) jsonio.Object {
	out := jsonio.Object{}
	for _, m := range doc {
		switch m.Key {
		case "version":
		case "items":
			out = append(out, jsonio.Member{Key: "items", Value: rows})
		default:
			out = append(out, m)
		}
	}
	return out
}

// splitForm is a merged inline index as the split layout writes its header: the
// version first, and the items as ids. It is the text a conflict shows.
func splitForm(doc jsonio.Object) jsonio.Object {
	out := jsonio.Object{{Key: "version", Value: jsonio.Int(model.SchemaVersion)}}
	for _, m := range doc {
		switch m.Key {
		case "version":
		case "items":
			ids := jsonio.Array{}
			for _, row := range itemsOf(doc) {
				o, _ := row.(jsonio.Object)
				id, _ := get(o, "id").(jsonio.String)
				ids = append(ids, id)
			}
			out = append(out, jsonio.Member{Key: "items", Value: ids})
		default:
			out = append(out, m)
		}
	}
	return out
}

// encodeShown encodes a merged document as a conflict shows it.
func encodeShown(doc jsonio.Object, split bool) ([]byte, error) {
	if split {
		doc = splitForm(doc)
	}
	return jsonio.Encode(doc)
}

// cleanMerge loads a merged document and returns it when newProblems finds no
// broken rule in it.
func cleanMerge(sides [3]*model.Index, doc jsonio.Object) (*model.Index, bool) {
	merged, err := model.IndexFromDict(doc)
	if err != nil || len(newProblems(sides, merged)) > 0 {
		return nil, false
	}
	return merged, true
}

// writeMerged writes a clean merge: in the split layout, as the store writes
// it, when the sides are split.
func writeMerged(path string, doc jsonio.Object, merged *model.Index, split bool) error {
	if !split {
		return writeJSON(path, doc)
	}
	merged.Version = model.SchemaVersion
	return writeJSON(path, merged.ToDict())
}

// itemRows reads the row of each item the three split sides name, from the
// commit that holds the side: the base of the merge, ours (HEAD) and theirs
// (theirsCommit). Git hands a driver the index alone, so the rows come from the
// commits that the merge names.
func itemRows(dir string, sides [3]*model.Index) ([3]jsonio.Array, error) {
	var rows [3]jsonio.Array
	root, err := store.Discover(dir)
	if err != nil {
		return rows, err
	}
	ours, ok := vcs.Resolve(root, "HEAD")
	if !ok {
		return rows, errors.New("HEAD names no commit")
	}
	theirs, err := theirsCommit(root)
	if err != nil {
		return rows, err
	}
	base, found, err := vcs.MergeBase(root, ours, theirs)
	if err != nil {
		return rows, err
	}
	if !found {
		return rows, errors.New("the two sides share no commit")
	}
	commits := [3]string{base, ours, theirs}
	for i, side := range sides {
		for _, it := range side.Items {
			path, err := store.ItemPath(root, it.ID)
			if err != nil {
				return rows, err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return rows, err
			}
			rel = filepath.ToSlash(rel)
			text, found, err := vcs.ShowFile(root, commits[i], rel)
			if err != nil {
				return rows, err
			}
			if !found {
				return rows, fmt.Errorf("%s is not in the commit it is read from", rel)
			}
			row, err := rowOf(it.ID, text)
			if err != nil {
				return rows, err
			}
			rows[i] = append(rows[i], row)
		}
	}
	return rows, nil
}

// theirsCommit names the commit the merge brings in. When git runs the driver,
// its environment holds GITHEAD_<commit>=<name> for each branch, and git has not
// yet written MERGE_HEAD. MERGE_HEAD is the fallback when no GITHEAD_ variable is
// set, as when the driver runs by hand in a merge. More than one branch is
// refused: only one side's rows could be read.
func theirsCommit(root string) (string, error) {
	var heads []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if commit, ok := strings.CutPrefix(name, "GITHEAD_"); ok {
			heads = append(heads, commit)
		}
	}
	switch {
	case len(heads) > 1:
		return "", errors.New("more than one branch is merged, and the rows of only one can be read")
	case len(heads) == 1:
		commit, ok := vcs.Resolve(root, heads[0])
		if !ok {
			return "", errors.New("the branch git merges names no commit")
		}
		return commit, nil
	}
	if !vcs.MergeInProgress(root) {
		return "", errors.New("git names no commit to merge, and no merge is in progress")
	}
	commit, ok := vcs.Resolve(root, "MERGE_HEAD")
	if !ok {
		return "", errors.New("MERGE_HEAD names no commit")
	}
	return commit, nil
}

// rowOf decodes the item file text of id, which must hold that item.
func rowOf(id, text string) (jsonio.Value, error) {
	v, err := jsonio.Decode([]byte(text))
	if err != nil {
		return nil, fmt.Errorf("%s: %v", id, err)
	}
	item, err := model.ItemFromDict(v)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", id, err)
	}
	if item.ID != id {
		return nil, fmt.Errorf("the file of %s holds %s", id, item.ID)
	}
	return v, nil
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
