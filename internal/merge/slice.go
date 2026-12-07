package merge

import (
	"errors"
	"strconv"
	"strings"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
)

// Slice merges one slice file. Fields are single values, sections merge by
// heading and its occurrence, and notes never conflict. Any conflict refuses
// the whole merge and leaves ours unchanged.
func Slice(base, ours, theirs string) error {
	var docs [3]jsonio.Object
	for i, side := range []struct{ name, path string }{{"base", base}, {"ours", ours}, {"theirs", theirs}} {
		doc, err := readSlice(side.name, side.path)
		if err != nil {
			return err
		}
		docs[i] = doc
	}
	m := &tree{}
	out := jsonio.Object{}
	var sections jsonio.Array
	// The keys of a written slice, ending with sections and notes.
	keys := keysOf((&model.Slice{}).ToDict())
	for _, key := range keys {
		b, o, t := get(docs[0], key), get(docs[1], key), get(docs[2], key)
		var value jsonio.Value
		switch key {
		case "sections":
			sections, _ = m.records([]string{key}, byHeading(b), byHeading(o), byHeading(t))
			value = sections
		case "notes":
			value = mergeNotes(b, o, t)
		default:
			v, ok := settled(b, o, t)
			if !ok {
				v, _ = m.conflict([]string{key}, o, t)
			}
			value = v
		}
		out = append(out, jsonio.Member{Key: key, Value: value})
	}
	if len(m.conflicts) > 0 {
		return &serr.SlicerError{Code: "merge_conflict", Message: "both sides changed the same slice value differently: " +
			conflictList(m.conflicts) + ". Nothing was merged and the file is unchanged; keep one side with " +
			"`git checkout --ours|--theirs` on the slice file, `git add` it, finish the merge, then re-apply the other side's changes " +
			"(every section and field it changed, not only the conflicting value) with `slicer edit`."}
	}
	return writeJSON(ours, out)
}

// readSlice reads one side as it will be written: every key of a slice, with
// unknown keys dropped and no boundary derived. An empty base is the empty
// slice: the file was added on both branches.
func readSlice(side, path string) (jsonio.Object, error) {
	text, err := readText(path)
	if err != nil {
		return nil, err
	}
	if side == "base" && strings.TrimSpace(text) == "" {
		return (&model.Slice{}).ToDict(), nil
	}
	out, err := parseSlice(text)
	if err != nil {
		return nil, &serr.SlicerError{Code: "corrupt", Message: "the " + side + " version of the slice file is not a slice (" +
			err.Error() + "); nothing was merged and the file is unchanged"}
	}
	return out, nil
}

// parseSlice checks the types in Python's order, so both report the same
// first fault.
func parseSlice(text string) (jsonio.Object, error) {
	v, err := jsonio.Decode([]byte(text))
	if err != nil {
		return nil, err
	}
	doc, ok := v.(jsonio.Object)
	if !ok {
		return nil, errors.New("not an object")
	}
	for _, key := range []string{"id", "title", "findings_note", "size", "trees_note", "boundary"} {
		if v := get(doc, key); v != nil {
			if _, ok := v.(jsonio.String); !ok {
				return nil, errors.New(key + " is not a string")
			}
		}
	}
	if id, _ := get(doc, "id").(jsonio.String); id == "" || get(doc, "title") == nil {
		return nil, errors.New("id and title are required")
	}
	switch get(doc, "depends_note").(type) {
	case nil, jsonio.Null, jsonio.String:
	default:
		return nil, errors.New("depends_note is not a string")
	}
	switch get(doc, "trees_plural").(type) {
	case nil, jsonio.Bool:
	default:
		return nil, errors.New("trees_plural is not a boolean")
	}
	for _, key := range []string{"lead", "flags", "notes"} {
		if v := get(doc, key); v != nil && !isTextList(v) {
			return nil, errors.New(key + " is not a list of strings")
		}
	}
	badSections := errors.New("sections is not a list of heading and body")
	sections := jsonio.Array{}
	if v := get(doc, "sections"); v != nil {
		list, ok := v.(jsonio.Array)
		if !ok {
			return nil, badSections
		}
		for _, v := range list {
			section, _ := v.(jsonio.Object)
			heading, ok := get(section, "heading").(jsonio.String)
			body := get(section, "body")
			if body == nil {
				body = jsonio.String("")
			}
			if _, isText := body.(jsonio.String); !ok || !isText {
				return nil, badSections
			}
			sections = append(sections, jsonio.Object{{Key: "heading", Value: heading}, {Key: "body", Value: body}})
		}
	}
	out := (&model.Slice{}).ToDict()
	for i, m := range out {
		if m.Key == "sections" {
			out[i].Value = sections
		} else if v := get(doc, m.Key); v != nil {
			out[i].Value = v
		}
	}
	return out, nil
}

func isTextList(v jsonio.Value) bool {
	list, ok := v.(jsonio.Array)
	for _, e := range list {
		_, isText := e.(jsonio.String)
		ok = ok && isText
	}
	return ok
}

// byHeading keys sections by heading and occurrence; the second "A" is called
// "A[2]".
func byHeading(v jsonio.Value) []record {
	list, _ := v.(jsonio.Array)
	seen := map[string]int{}
	out := make([]record, 0, len(list))
	for _, v := range list {
		section, _ := v.(jsonio.Object)
		heading, _ := get(section, "heading").(jsonio.String)
		name := string(heading)
		seen[name]++
		n := seen[name]
		key := strconv.Itoa(n) + "\x00" + name
		if n > 1 {
			name += "[" + strconv.Itoa(n) + "]"
		}
		out = append(out, record{key, name, v})
	}
	return out
}

// mergeNotes merges the free-text notes as multisets: base notes neither side
// removed, then ours' additions, then those of theirs that ours did not add.
func mergeNotes(base, ours, theirs jsonio.Value) jsonio.Value {
	if v, ok := settled(base, ours, theirs); ok {
		return v
	}
	texts := func(v jsonio.Value) []jsonio.String {
		list, _ := v.(jsonio.Array)
		out := make([]jsonio.String, len(list))
		for i, e := range list {
			out[i], _ = e.(jsonio.String)
		}
		return out
	}
	count := func(list []jsonio.String) map[jsonio.String]int {
		out := map[jsonio.String]int{}
		for _, s := range list {
			out[s]++
		}
		return out
	}
	b, o, t := texts(base), texts(ours), texts(theirs)
	inBase, inOurs, inTheirs := count(b), count(o), count(t)
	out := jsonio.Array{}
	kept := map[jsonio.String]int{}
	for _, s := range b {
		if kept[s] < min(inBase[s], inOurs[s], inTheirs[s]) {
			kept[s]++
			out = append(out, s)
		}
	}
	// added are the occurrences of a side beyond those the base has.
	added := func(list []jsonio.String) []jsonio.String {
		seen := map[jsonio.String]int{}
		var out []jsonio.String
		for _, s := range list {
			if seen[s]++; seen[s] > inBase[s] {
				out = append(out, s)
			}
		}
		return out
	}
	mine := added(o)
	for _, s := range mine {
		out = append(out, s)
	}
	already := count(mine)
	for _, s := range added(t) {
		if already[s] > 0 {
			already[s]--
			continue
		}
		out = append(out, s)
	}
	return out
}
