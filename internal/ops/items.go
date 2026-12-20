package ops

import (
	"crypto/rand"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/graph"
	"github.com/squalor-xyz/slicer-go/internal/ids"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/queries"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
	"github.com/squalor-xyz/slicer-go/internal/verify"
)

// The item mutations of Python ops.py: add, set_fields_many, move and
// sort_queue, with the checks they share.

func stateErr(code, format string, args ...any) error {
	return &serr.SlicerError{Code: code, Message: fmt.Sprintf(format, args...)}
}

// oneLineFields land on one line of a roadmap table cell, so a newline in
// any of them is refused, checked in this order.
var oneLineFields = []string{"title", "short_title", "size", "findings", "pass_key", "group"}

// Field is one field a mutation sets, by Python's attribute name. The value
// is a string, a []string, an int, or nil for a cleared effort or wave; a
// wave may also be the text the command line gave.
type Field struct {
	Key   string
	Value any
}

func lookupField(fields []Field, key string) (any, bool) {
	for _, f := range fields {
		if f.Key == key {
			return f.Value, true
		}
	}
	return nil, false
}

// clean drops blank entries from a list, so `--depends-on ""` clears to []
// rather than storing [""]. Other values pass through.
func clean(value any) any {
	if list, ok := value.([]string); ok {
		return cleanList(list)
	}
	return value
}

func cleanList(list []string) []string {
	out := []string{}
	for _, v := range list {
		if pytext.Strip(v) != "" {
			out = append(out, v)
		}
	}
	return out
}

// ValidWave is a wave as stored: an integer >= 1, or nil for none. Empty
// text clears it; text of ASCII digits is that number; anything else, or a
// number below 1, is code usage.
func ValidWave(value any) (*int, error) {
	switch v := value.(type) {
	case nil:
		return nil, nil
	case *int:
		if v == nil {
			return nil, nil
		}
		return ValidWave(*v)
	case int:
		if v < 1 {
			return nil, stateErr("usage", "wave must be an integer >= 1, not %d; '' clears it", v)
		}
		return &v, nil
	case string:
		text := pytext.Strip(v)
		if text == "" {
			return nil, nil
		}
		if isASCIIDigits(text) {
			n, err := strconv.Atoi(text)
			if err == nil {
				return ValidWave(n)
			}
		}
		return nil, stateErr("usage", "wave must be an integer >= 1, not %s; '' clears it", pytext.Repr(v))
	}
	return nil, stateErr("usage", "wave must be an integer >= 1, not %v; '' clears it", value)
}

func isASCIIDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// rejectBadText refuses text that cannot survive a roadmap row before
// anything changes: a blank title (blank_title), then a newline in a
// one-line field, a tree or a flag (newline_in_field).
func rejectBadText(fields []Field) error {
	if title, ok := lookupField(fields, "title"); ok {
		if s, isText := title.(string); isText && pytext.Strip(s) == "" {
			return stateErr("blank_title", "a title cannot be blank")
		}
	}
	for _, key := range oneLineFields {
		if s, ok := lookupField(fields, key); ok {
			if text, isText := s.(string); isText && strings.Contains(text, "\n") {
				return stateErr("newline_in_field", "%s cannot contain a newline", key)
			}
		}
	}
	if trees, ok := lookupField(fields, "trees"); ok {
		for _, tree := range asList(trees) {
			if strings.Contains(tree, "\n") {
				return stateErr("newline_in_field", "a tree name cannot contain a newline")
			}
		}
	}
	if flags, ok := lookupField(fields, "flags"); ok {
		for _, flag := range asList(flags) {
			if strings.Contains(flag, "\n") {
				return stateErr("newline_in_field", "a flag cannot contain a newline")
			}
		}
	}
	return nil
}

func asList(v any) []string { l, _ := v.([]string); return l }

// validScore is an Eisenhower axis or effort: 1, 2 or 3 (code state).
func validScore(name string, n int) (int, error) {
	if n < 1 || n > 3 {
		return 0, stateErr("state", "%s must be 1, 2 or 3, not %d", name, n)
	}
	return n, nil
}

func requireItem(ix *model.Index, id string) (*model.Item, error) { return queries.Require(ix, id) }

// checkDepends refuses dependency lists that would leave state check
// rejects: an unknown id (code no_such_item), a self-dependency, a retired
// dependency that can never be done, and a new edge that closes a cycle.
// proposed maps each changed id, in order, to its new list; newItem is an
// item add has not appended yet. Every problem is collected first.
func checkDepends(st *store.State, order []string, proposed map[string][]string, newItem *model.Item) error {
	index := st.Index
	after := *index
	after.Items = make([]model.Item, 0, len(index.Items)+1)
	for _, it := range index.Items {
		if deps, ok := proposed[it.ID]; ok {
			it.DependsOn = deps
		}
		after.Items = append(after.Items, it)
	}
	if newItem != nil {
		after.Items = append(after.Items, *newItem)
	}
	dangling := map[[2]string]bool{}
	for _, pair := range graph.Dangling(&after) {
		if _, ok := proposed[pair[0]]; ok {
			dangling[pair] = true
		}
	}
	cfg := st.Config
	var problems []string
	code := "state"
	for _, id := range order {
		var old []string
		if newItem == nil || id != newItem.ID {
			it, err := requireItem(index, id)
			if err != nil {
				return err
			}
			old = it.DependsOn
		}
		for _, dep := range proposed[id] {
			switch {
			case dangling[[2]string{id, dep}]:
				code = "no_such_item"
				hint := ""
				if strings.Contains(dep, ",") || strings.Contains(dep, " ") {
					hint = "; --depends-on takes one id and is repeatable (--depends-on S1 --depends-on S2)"
				}
				problems = append(problems, fmt.Sprintf("%s: depends on unknown id %s%s", id, pytext.Repr(dep), hint))
			case dep == id:
				problems = append(problems, id+": cannot depend on itself")
			case cfg.RetiredStatus != "" && !cfg.SatisfyingStatuses()[cfg.RetiredStatus] &&
				after.Get(dep).Status == cfg.RetiredStatus &&
				!(after.Get(id).Status == cfg.RetiredStatus || (cfg.DoneStatus != "" && after.Get(id).Status == cfg.DoneStatus)):
				problems = append(problems, fmt.Sprintf("%s: %s is retired and can never be done; restore it or drop the dependency", id, dep))
			case !slices.Contains(old, dep):
				if loop := graph.Path(&after, dep, id); loop != nil {
					problems = append(problems, fmt.Sprintf("%s: depending on %s closes a cycle: %s", id, dep,
						strings.Join(append([]string{id}, loop...), " -> ")))
				}
			}
		}
	}
	if len(problems) > 0 {
		return stateErr(code, "%s. Nothing was changed.", strings.Join(problems, "; "))
	}
	return nil
}

// FilingKey normalizes an explicitly given filing identity: nil is no key,
// and a blank one is code blank_key.
func FilingKey(value *string) (string, error) {
	if value == nil {
		return "", nil
	}
	key := pytext.Strip(*value)
	if key == "" {
		return "", stateErr("blank_key", "key cannot be blank; omit it for an unkeyed item")
	}
	return key, nil
}

// KeyedItem returns the item filed under key in any status, or nil.
func KeyedItem(st *store.State, key string) *model.Item {
	if key == "" {
		return nil
	}
	for n := range st.Index.Items {
		if st.Index.Items[n].Key == key {
			return &st.Index.Items[n]
		}
	}
	return nil
}

// checkParent refuses a parent that would break the one-level rule: the
// item itself (parent_self), a parent that is a sliver, or an item that has
// slivers (parent_nested). An empty parent clears and passes; id is "" for
// an item being filed.
func checkParent(st *store.State, id, parent string) error {
	if parent == "" {
		return nil
	}
	if parent == id {
		return stateErr("parent_self", "%s cannot be its own parent; give it the slice it is a sliver of, "+
			"or clear it with `set %s --parent ''`", id, id)
	}
	target, err := requireItem(st.Index, parent)
	if err != nil {
		return err
	}
	if target.Parent != "" {
		name := id
		if name == "" {
			name = "the new item"
		}
		return stateErr("parent_nested", "%s is itself a sliver of %s, so it cannot be a parent; "+
			"give %s %s as its parent instead, or clear %s's parent with `set %s --parent ''`",
			parent, target.Parent, name, target.Parent, parent, parent)
	}
	if id == "" {
		return nil
	}
	if kids := queries.SliversOf(st.Index, id); len(kids) > 0 {
		names := make([]string, len(kids))
		for n, k := range kids {
			names[n] = k.ID
		}
		return stateErr("parent_nested", "%s has slivers (%s), so it cannot be a sliver itself; "+
			"clear their parents with `set %s --parent ''` first, or leave it without a parent",
			id, strings.Join(names, ", "), strings.Join(names, " "))
	}
	return nil
}

// SiblingIndexes returns the index of every readable sibling checkout, by
// worktree, or none when root is not the top of a git worktree.
func SiblingIndexes(root string) (paths []string, indexes []model.Index) {
	if !vcs.AtWorktreeRoot(root) {
		return nil, nil
	}
	for _, sibling := range vcs.SiblingWorktrees(root) {
		ix, err := store.ReadIndex(sibling)
		if err != nil {
			continue
		}
		paths = append(paths, sibling)
		indexes = append(indexes, *ix)
	}
	return paths, indexes
}

// IDFloor is the highest id counter a sibling worktree has reached for the
// index's prefix, so a new id clears it.
func IDFloor(st *store.State) int {
	_, indexes := SiblingIndexes(st.Root)
	return ids.FloorFrom(indexes, st.Index.IDPrefix)
}

// refuseIDTakenElsewhere is Python's _refuse_id_taken_elsewhere: an explicit
// id that a sibling checkout filed itself would collide on merge, so it is
// refused with code id_taken_elsewhere, or case_collision when only the case
// differs. An id both checkouts inherited from their merge base
// (verify.InheritedIDs) is one item, not a clash, and is left to
// ids.Allocate.
func refuseIDTakenElsewhere(st *store.State, id string) error {
	if !vcs.IsRepo(st.Root) {
		return nil
	}
	oursHead, _ := vcs.Resolve(st.Root, "HEAD")
	paths, indexes := SiblingIndexes(st.Root)
	folded := queries.Casefold(id)
	for n, ix := range indexes {
		var theirs *model.Item
		for i := range ix.Items {
			if queries.Casefold(ix.Items[i].ID) == folded {
				theirs = &ix.Items[i]
				break
			}
		}
		if theirs == nil {
			continue
		}
		inherited := false
		for value := range verify.InheritedIDs(st, oursHead, paths[n]) {
			if queries.Casefold(value) == folded {
				inherited = true
				break
			}
		}
		if inherited {
			continue
		}
		name := filepath.Base(paths[n])
		if theirs.ID != id {
			return stateErr("case_collision", "id %s differs only in case from %s, filed in worktree %s as %s; "+
				"on a case-insensitive filesystem they would be the same file. "+
				"Use `slicer next-id` for a free id, or leave out --id", id, theirs.ID, name, pytext.Repr(theirs.Title))
		}
		return stateErr("id_taken_elsewhere", "id %s is already filed in worktree %s as %s, and this "+
			"checkout did not inherit it from their merge base, so the two would collide on merge. "+
			"Use `slicer next-id` for a free id, or leave out --id", id, name, pytext.Repr(theirs.Title))
	}
	return nil
}

// provisionalIDs reports whether st's checkout files provisional ids: only the
// top of a linked git worktree does (adj 12), so the main checkout, a non-git
// project and a directory below a worktree's top keep the official numbers.
func provisionalIDs(st *store.State) bool {
	_, linked := vcs.LinkedWorktreeCommonDir(st.Root)
	return linked
}

// AddOptions are the fields `add` files an item with. A nil pointer was not
// given: a nil PassKey inherits the previous item's release target, a nil
// Status is the open status, nil scores are 2, 2 and unset.
type AddOptions struct {
	ID                               *string
	IDFloor                          int
	Section                          *string
	Body                             string
	Key, ShortTitle, PassKey, Status *string
	Size, Findings                   string
	Trees, DependsOn                 []string
	DiscoveredFrom, Parent           string
	Wave                             *string
	Importance, Urgency, Effort      *int
}

// Add appends a roadmap item, as Python ops.add. A key another item was
// filed under returns that item unchanged. With a Section, the item gets its
// slice in the same call, seeded as promote seeds it with Body in that
// section, and the history is the add, promote and edit lines.
func Add(st *store.State, title string, o AddOptions) (*model.Item, error) {
	cfg := st.Config
	key, err := FilingKey(o.Key)
	if err != nil {
		return nil, err
	}
	if existing := KeyedItem(st, key); existing != nil {
		return existing, nil
	}
	text := []Field{{"title", title}, {"size", o.Size}, {"trees", o.Trees}, {"findings", o.Findings}}
	if o.ShortTitle != nil {
		text = append(text, Field{"short_title", *o.ShortTitle})
	}
	if o.PassKey != nil {
		text = append(text, Field{"pass_key", *o.PassKey})
	}
	if err := rejectBadText(text); err != nil {
		return nil, err
	}
	var waveText any
	if o.Wave != nil {
		waveText = *o.Wave
	}
	wave, err := ValidWave(waveText)
	if err != nil {
		return nil, err
	}
	if o.DiscoveredFrom != "" {
		if _, err := requireItem(st.Index, o.DiscoveredFrom); err != nil {
			return nil, err
		}
	}
	if err := checkParent(st, "", o.Parent); err != nil {
		return nil, err
	}
	if o.ID != nil {
		if err := refuseIDTakenElsewhere(st, *o.ID); err != nil {
			return nil, err
		}
	}
	nextID := st.Index.NextID
	var newID string
	if o.ID == nil && provisionalIDs(st) {
		newID, err = ids.Provisional(st.Index, nil, rand.Reader)
	} else {
		newID, err = ids.Allocate(st.Index, o.ID, o.IDFloor)
	}
	if err != nil {
		return nil, err
	}
	// A refusal below leaves the counter where it was.
	fail := func(err error) (*model.Item, error) { st.Index.NextID = nextID; return nil, err }
	passKey := ""
	if o.PassKey != nil {
		passKey = *o.PassKey
	} else if n := len(st.Index.Items); n > 0 {
		passKey = st.Index.Items[n-1].PassKey
	}
	shortTitle := title
	if o.ShortTitle != nil && *o.ShortTitle != "" {
		shortTitle = *o.ShortTitle
	}
	status := cfg.OpenStatus
	if o.Status != nil && *o.Status != "" {
		status = *o.Status
	}
	it := model.Item{
		ID: newID, Key: key, Title: title, ShortTitle: jsonio.String(shortTitle), Status: status,
		HasSlice: o.Section != nil, Size: jsonio.String(o.Size), Trees: cleanList(o.Trees),
		Findings: jsonio.String(o.Findings), DiscoveredFrom: o.DiscoveredFrom, Parent: o.Parent,
		PassKey: passKey, Wave: wave, DependsOn: cleanList(o.DependsOn), Importance: 2, Urgency: 2,
		Flags: []string{}, Cites: []string{},
	}
	for _, s := range []struct {
		name  string
		value *int
		into  func(int)
	}{
		{"importance", o.Importance, func(n int) { it.Importance = n }},
		{"urgency", o.Urgency, func(n int) { it.Urgency = n }},
		{"effort", o.Effort, func(n int) { it.Effort = &n }},
	} {
		if s.value == nil {
			continue
		}
		n, err := validScore(s.name, *s.value)
		if err != nil {
			return fail(err)
		}
		s.into(n)
	}
	if !knownStatus(st, it.Status) {
		return fail(unknownStatus(st, it.Status))
	}
	if len(it.DependsOn) > 0 {
		if err := checkDepends(st, []string{it.ID}, map[string][]string{it.ID: it.DependsOn}, &it); err != nil {
			return fail(err)
		}
	}
	// In the index first: the slice's folder follows the item's status. The
	// slice is written before the index, the order promote writes them in.
	st.Index.Items = append(st.Index.Items, it)
	added := &st.Index.Items[len(st.Index.Items)-1]
	if o.Section != nil {
		sl := seededSlice(st, added)
		if filled := sl.Section(*o.Section); filled != nil {
			filled.Body = o.Body
		} else {
			sl.Sections = append(sl.Sections, model.Section{Heading: *o.Section, Body: o.Body})
		}
		if _, err := st.SaveSlice(sl); err != nil {
			return nil, err
		}
	}
	if err := st.SaveIndex(); err != nil {
		return nil, err
	}
	if err := Record(st, added.ID, "add", "", added.Status, title, ""); err != nil {
		return nil, err
	}
	if o.Section != nil {
		if err := Record(st, added.ID, "promote", "", "", "", ""); err != nil {
			return nil, err
		}
		if err := Record(st, added.ID, "edit", "", "", *o.Section, ""); err != nil {
			return nil, err
		}
	}
	return added, nil
}

func knownStatus(st *store.State, status string) bool {
	for _, s := range st.Config.Statuses {
		if s.Key == status {
			return true
		}
	}
	return false
}

func unknownStatus(st *store.State, status string) error {
	keys := make([]string, 0, len(st.Config.Statuses))
	for _, s := range st.Config.Statuses {
		keys = append(keys, s.Key)
	}
	slices.Sort(keys)
	return stateErr("state", "unknown status %s; known: %s", pytext.Repr(status), pytext.ReprList(keys))
}

// valueText is Python's str() of a field the index keeps unchecked; nil is
// the default "".
func valueText(v jsonio.Value) string {
	switch t := v.(type) {
	case nil:
		return ""
	case jsonio.String:
		return string(t)
	case jsonio.Null:
		return "None"
	case jsonio.Bool:
		if t {
			return "True"
		}
		return "False"
	}
	b, err := jsonio.EncodeCompact(v)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(string(b), "\n")
}

// seededSlice is the slice promote gives an item with no source: the
// configured sections, empty.
func seededSlice(st *store.State, it *model.Item) *model.Slice {
	sections := make([]model.Section, 0, len(st.Config.Sections))
	for _, h := range st.Config.Sections {
		sections = append(sections, model.Section{Heading: h})
	}
	return &model.Slice{
		ID: it.ID, Title: it.Title, Lead: []string{}, FindingsNote: valueText(it.Findings), Size: valueText(it.Size),
		Flags: slices.Clone(it.Flags), TreesNote: strings.Join(it.Trees, ", "), TreesPlural: len(it.Trees) > 1,
		Sections: sections, Boundary: st.Config.Boundary, Notes: []string{},
	}
}

// relocateSlice moves a slice file to the folder its item's status names.
// It records nothing: the caller owns the history.
func relocateSlice(st *store.State, id string) error {
	src := st.FindSliceFile(id)
	if src == "" {
		return nil
	}
	dst, err := st.SlicePath(id)
	if err != nil {
		return err
	}
	if src != dst {
		return st.MoveSlice(src, dst)
	}
	return nil
}

// syncSlice pushes the fields a slice duplicates from its item back onto it:
// title, findings, size, flags and trees. short_title is not among them.
func syncSlice(st *store.State, it *model.Item) error {
	sl, ok, err := st.Slices.Get(it.ID)
	if err != nil || !ok {
		return err
	}
	findings, size, trees := valueText(it.Findings), valueText(it.Size), strings.Join(it.Trees, ", ")
	plural := len(it.Trees) > 1
	if sl.Title == it.Title && sl.FindingsNote == findings && sl.Size == size && slices.Equal(sl.Flags, it.Flags) &&
		sl.TreesNote == trees && sl.TreesPlural == plural {
		return nil
	}
	sl.Title, sl.FindingsNote, sl.Size, sl.Flags = it.Title, findings, size, slices.Clone(it.Flags)
	sl.TreesNote, sl.TreesPlural = trees, plural
	_, err = st.SaveSlice(sl)
	return err
}

// mergedFlags keeps current's order, drops remove, then appends add's new
// flags.
func mergedFlags(current, remove, add []string) []string {
	merged := []string{}
	for _, f := range current {
		if !slices.Contains(remove, f) {
			merged = append(merged, f)
		}
	}
	for _, f := range add {
		if !slices.Contains(merged, f) {
			merged = append(merged, f)
		}
	}
	return merged
}

var settableFields = []string{"title", "short_title", "status", "size", "trees", "findings", "pass_key", "depends_on",
	"flags", "group", "parent", "discovered_from", "importance", "urgency", "effort", "attempts", "wave"}

// fmtValue is how a history note writes a field value: a list joined with
// commas, and "-" for none or empty.
func fmtValue(v any) string {
	switch t := v.(type) {
	case []string:
		if len(t) == 0 {
			return "-"
		}
		return strings.Join(t, ",")
	case *int:
		if t == nil {
			return "-"
		}
		return strconv.Itoa(*t)
	case int:
		return strconv.Itoa(t)
	case string:
		if t == "" {
			return "-"
		}
		return t
	case jsonio.Value:
		if _, isNull := t.(jsonio.Null); isNull {
			return "-"
		}
		return fmtValue(valueText(t))
	}
	return "-"
}

func sameValue(old, new any) bool {
	switch o := old.(type) {
	case []string:
		return slices.Equal(o, new.([]string))
	case *int:
		n := new.(*int)
		return (o == nil) == (n == nil) && (o == nil || *o == *n)
	case int:
		return o == new.(int)
	case string:
		return o == new.(string)
	case nil:
		return new.(string) == ""
	case jsonio.String:
		return string(o) == new.(string)
	}
	return false
}

// itemField returns an item's field by Python attribute name, and setItemField
// sets it.
func itemField(it *model.Item, key string) any {
	switch key {
	case "title":
		return it.Title
	case "short_title":
		return it.ShortTitle
	case "status":
		return it.Status
	case "size":
		return it.Size
	case "trees":
		return it.Trees
	case "findings":
		return it.Findings
	case "pass_key":
		return it.PassKey
	case "depends_on":
		return it.DependsOn
	case "flags":
		return it.Flags
	case "group":
		return it.Group
	case "parent":
		return it.Parent
	case "discovered_from":
		return it.DiscoveredFrom
	case "importance":
		return it.Importance
	case "urgency":
		return it.Urgency
	case "effort":
		return it.Effort
	case "attempts":
		return it.Attempts
	case "wave":
		return it.Wave
	}
	return nil
}

func setItemField(it *model.Item, key string, value any) {
	switch key {
	case "title":
		it.Title = value.(string)
	case "short_title":
		it.ShortTitle = jsonio.String(value.(string))
	case "status":
		it.Status = value.(string)
	case "size":
		it.Size = jsonio.String(value.(string))
	case "trees":
		it.Trees = slices.Clone(value.([]string))
	case "findings":
		it.Findings = jsonio.String(value.(string))
	case "pass_key":
		it.PassKey = value.(string)
	case "depends_on":
		it.DependsOn = slices.Clone(value.([]string))
	case "flags":
		it.Flags = slices.Clone(value.([]string))
	case "group":
		it.Group = value.(string)
	case "parent":
		it.Parent = value.(string)
	case "discovered_from":
		it.DiscoveredFrom = value.(string)
	case "importance":
		it.Importance = value.(int)
	case "urgency":
		it.Urgency = value.(int)
	case "effort":
		it.Effort = copyInt(value.(*int))
	case "attempts":
		it.Attempts = value.(int)
	case "wave":
		it.Wave = copyInt(value.(*int))
	}
}

func copyInt(n *int) *int {
	if n == nil {
		return nil
	}
	v := *n
	return &v
}

// SetFieldsMany is `slicer set`, as Python set_fields_many: it validates the
// whole request, then changes every item and saves once. fields are in the
// order the command gives them; an omitted field stays unchanged. addFlags
// and removeFlags, when either is non-nil, adjust each item's flags instead
// of replacing them, and a change that matches every item's flags already
// saves and records nothing. Every target's slice is read before anything
// changes, so an unreadable one refuses the whole batch. A status change
// moves the slice file to its folder, a done item loses its claim, and each
// item's slice gets its title, findings, size, flags and trees.
func SetFieldsMany(st *store.State, itemIDs []string, fields []Field, addFlags, removeFlags []string) ([]*model.Item, error) {
	adjusting := addFlags != nil || removeFlags != nil
	for _, flag := range append(slices.Clone(addFlags), removeFlags...) {
		if strings.Contains(flag, "\n") {
			return nil, stateErr("newline_in_field", "a flag cannot contain a newline")
		}
	}
	addFlags, removeFlags = cleanList(addFlags), cleanList(removeFlags)
	if len(itemIDs) == 0 {
		return nil, stateErr("usage", "provide at least one item id")
	}
	var items []*model.Item
	seen := map[string]bool{}
	for _, id := range itemIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		it, err := requireItem(st.Index, id)
		if err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	if err := rejectBadText(fields); err != nil {
		return nil, err
	}
	var values []Field
	for _, f := range fields {
		key, value := f.Key, f.Value
		if !slices.Contains(settableFields, key) {
			known := slices.Clone(settableFields)
			slices.Sort(known)
			return nil, stateErr("state", "unknown field %s; known: %s", pytext.Repr(key), pytext.ReprList(known))
		}
		if value == nil && key != "effort" && key != "wave" {
			return nil, stateErr("state", "%s cannot be null", key)
		}
		switch key {
		case "status":
			if !knownStatus(st, value.(string)) {
				return nil, unknownStatus(st, value.(string))
			}
		case "importance", "urgency", "effort":
			if value != nil {
				n, err := validScore(key, value.(int))
				if err != nil {
					return nil, err
				}
				value = n
			}
			if key == "effort" {
				var effort *int
				if value != nil {
					n := value.(int)
					effort = &n
				}
				value = effort
			}
		case "wave":
			wave, err := ValidWave(value)
			if err != nil {
				return nil, err
			}
			value = wave
		case "attempts":
			if n := value.(int); n < 0 {
				return nil, stateErr("usage", "attempts must be an integer >= 0, not %d", n)
			}
		}
		values = append(values, Field{key, clean(value)})
	}
	if deps, ok := lookupField(values, "depends_on"); ok {
		order := []string{}
		proposed := map[string][]string{}
		for _, it := range items {
			if _, dup := proposed[it.ID]; !dup {
				order = append(order, it.ID)
			}
			proposed[it.ID] = slices.Clone(deps.([]string))
		}
		if err := checkDepends(st, order, proposed, nil); err != nil {
			return nil, err
		}
	}
	if parent, ok := lookupField(values, "parent"); ok {
		for _, it := range items {
			if err := checkParent(st, it.ID, parent.(string)); err != nil {
				return nil, err
			}
		}
	}
	if source, _ := lookupField(values, "discovered_from"); source != nil && source.(string) != "" {
		for _, it := range items {
			if it.ID == source {
				return nil, stateErr("discovered_from_self", "%s cannot be its own discovery source; name the item it "+
					"was found while working on, or clear it with `set %s --discovered-from ''`", source, source)
			}
		}
		if _, err := requireItem(st.Index, source.(string)); err != nil {
			return nil, err
		}
	}
	// Every explicit set syncs duplicated slice fields. Refuse unreadable
	// targets before changing any status or moving any file in the batch.
	for _, it := range items {
		if _, _, err := st.Slices.Get(it.ID); err != nil {
			return nil, err
		}
	}

	type transition struct {
		item     *model.Item
		previous string
		moved    bool
		changes  []string
	}
	var transitions []transition
	anyChange := false
	_, settingShort := lookupField(values, "short_title")
	for _, it := range items {
		previous := it.Status
		var changes []string
		itemValues := slices.Clone(values)
		// A short title that still equals the title was never chosen; keep it
		// in step, per item.
		if title, ok := lookupField(values, "title"); ok && !settingShort {
			if short, isText := it.ShortTitle.(jsonio.String); isText && string(short) == it.Title {
				itemValues = append(itemValues, Field{"short_title", title})
			}
		}
		if adjusting {
			itemValues = append(itemValues, Field{"flags", mergedFlags(it.Flags, removeFlags, addFlags)})
		}
		for _, f := range itemValues {
			old := itemField(it, f.Key)
			if !sameValue(old, f.Value) {
				changes = append(changes, fmt.Sprintf("%s %s→%s", f.Key, fmtValue(old), fmtValue(f.Value)))
			}
			setItemField(it, f.Key, f.Value)
		}
		if it.Status == st.Config.DoneStatus && it.ClaimOwner != "" {
			it.ClaimOwner, it.ClaimAt = "", ""
		}
		moved := it.Status != previous
		if moved {
			if err := relocateSlice(st, it.ID); err != nil {
				return nil, err
			}
		}
		if err := syncSlice(st, it); err != nil {
			return nil, err
		}
		if len(changes) > 0 {
			anyChange = true
		}
		transitions = append(transitions, transition{it, previous, moved, changes})
	}
	if adjusting && len(values) == 0 && !anyChange {
		return items, nil
	}
	if err := st.SaveIndex(); err != nil {
		return nil, err
	}
	for _, t := range transitions {
		if adjusting && len(values) == 0 && len(t.changes) == 0 {
			continue
		}
		note := strings.Join(t.changes, "; ")
		if len(t.changes) == 0 {
			keys := make([]string, 0, len(values))
			for _, f := range values {
				keys = append(keys, f.Key)
			}
			slices.Sort(keys)
			note = strings.Join(keys, ",")
		}
		from, to := "", ""
		if t.moved {
			from, to = t.previous, t.item.Status
		}
		if err := Record(st, t.item.ID, "set", from, to, note, ""); err != nil {
			return nil, err
		}
	}
	return items, nil
}

func position(ix *model.Index, id string) (int, error) {
	for n := range ix.Items {
		if ix.Items[n].ID == id {
			return n, nil
		}
	}
	return 0, stateErr("no_such_item", "no such item: %s", id)
}

// Move reorders the queue, as Python ops.move: id goes before or after
// another item, or to a 1-based position. Moving an item relative to itself
// changes nothing. It returns the item's new 1-based position.
func Move(st *store.State, id string, before, after *string, to *int) (int, error) {
	index := st.Index
	at, err := position(index, id)
	if err != nil {
		return 0, err
	}
	if (before != nil && *before == id) || (after != nil && *after == id) {
		return at + 1, nil
	}
	moving := index.Items[at]
	rest := slices.Delete(slices.Clone(index.Items), at, at+1)
	var target int
	switch {
	case before != nil:
		if target, err = position(&model.Index{Items: rest}, *before); err != nil {
			return 0, err
		}
	case after != nil:
		if target, err = position(&model.Index{Items: rest}, *after); err != nil {
			return 0, err
		}
		target++
	case to != nil:
		last := len(rest) + 1
		if *to < 1 || *to > last {
			return 0, stateErr("usage", "position %d is out of range 1..%d", *to, last)
		}
		target = *to - 1
	default:
		return 0, stateErr("state", "move needs --before, --after or --to")
	}
	index.Items = slices.Insert(rest, target, moving)
	if err := st.SaveIndex(); err != nil {
		return 0, err
	}
	if err := Record(st, id, "move", strconv.Itoa(at+1), strconv.Itoa(target+1), "", ""); err != nil {
		return 0, err
	}
	return target + 1, nil
}

// SortQueue reorders the whole queue, as Python ops.sort_queue: by
// effective score, highest first, or by effort, lightest first and unset
// last. The sort is stable. It returns how many items changed position and
// saves and records only when one did.
func SortQueue(st *store.State, by string) (int, error) {
	index := st.Index
	before := make([]string, len(index.Items))
	for n, it := range index.Items {
		before[n] = it.ID
	}
	if by == "effort" {
		slices.SortStableFunc(index.Items, func(a, b model.Item) int { return model.CompareEffort(&a, &b) })
	} else {
		eff := graph.EffectiveScores(index)
		slices.SortStableFunc(index.Items, func(a, b model.Item) int { return eff[b.ID] - eff[a.ID] })
	}
	moved := 0
	for n, it := range index.Items {
		if before[n] != it.ID {
			moved++
		}
	}
	if moved == 0 {
		return 0, nil
	}
	if err := st.SaveIndex(); err != nil {
		return 0, err
	}
	return moved, Record(st, "*", "sort", "", "", fmt.Sprintf("by %s (%d moved)", by, moved), "")
}
