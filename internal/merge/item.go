package merge

import (
	"strings"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
)

// Item merges one item file, the row of one item, with the rules the index
// applies to a row: fields by name, notes by id, readiness whole. An item both
// sides added differently is one conflict, as an entry is in the index. A
// conflict writes both rows as conflict markers and returns the paths that
// conflict; a clean merge is written the way the store writes an item file.
func Item(base, ours, theirs string) ([]string, error) {
	var texts [3]string
	for i, path := range []string{base, ours, theirs} {
		text, err := readText(path)
		if err != nil {
			return nil, err
		}
		texts[i] = text
	}
	// An empty base is an item both sides added: it has no base row.
	hasBase := strings.TrimSpace(texts[0]) != ""
	var rows [3]jsonio.Object
	var ids [3]string
	for i, side := range []string{"base", "ours", "theirs"} {
		if i == 0 && !hasBase {
			continue
		}
		row, rowID, err := readRow(side, texts[i])
		if err != nil {
			return nil, err
		}
		rows[i], ids[i] = row, rowID
	}
	id := ids[1]
	for i, side := range []string{"base", "ours", "theirs"} {
		if i == 0 && !hasBase {
			continue
		}
		if ids[i] != id {
			return nil, &serr.SlicerError{Code: "corrupt", Message: "the " + side + " version of the item file holds item " +
				ids[i] + ", not " + id + "; nothing was merged and the file is unchanged"}
		}
	}
	m := &tree{}
	m.special = m.indexRules
	at := []string{"items", id}
	var left, right jsonio.Value
	if !hasBase && !equal(rows[1], rows[2]) {
		left, right = m.conflict(at, rows[1], rows[2])
	} else {
		var b jsonio.Value
		if hasBase {
			b = rows[0]
		}
		left, right = m.value(at, b, rows[1], rows[2])
	}
	if len(m.conflicts) > 0 {
		a, err := jsonio.Encode(left)
		if err != nil {
			return nil, err
		}
		z, err := jsonio.Encode(right)
		if err != nil {
			return nil, err
		}
		return m.conflicts, jsonio.WriteAtomic(ours, []byte(markers(string(a), string(z), nil)))
	}
	item, err := model.ItemFromDict(left)
	if err != nil {
		// Each side is a row; their merge need not be. The whole row is kept
		// on both sides, as one conflict.
		return []string{"items/" + id}, jsonio.WriteAtomic(ours, []byte(wholeFile(texts[1], texts[2])))
	}
	data, err := jsonio.Encode(item.PersistedDict())
	if err != nil {
		return nil, err
	}
	return nil, jsonio.WriteAtomic(ours, data)
}

// readRow decodes one side's item file, which must hold one item, and returns
// the row and the id of its item.
func readRow(side, text string) (jsonio.Object, string, error) {
	corrupt := func(why string) error {
		return &serr.SlicerError{Code: "corrupt", Message: "the " + side + " version of the item file is not an item (" +
			why + "); nothing was merged and the file is unchanged"}
	}
	v, err := jsonio.Decode([]byte(text))
	if err != nil {
		return nil, "", corrupt(err.Error())
	}
	row, ok := v.(jsonio.Object)
	if !ok {
		return nil, "", corrupt("not an object")
	}
	item, err := model.ItemFromDict(row)
	if err != nil {
		return nil, "", corrupt(err.Error())
	}
	return row, item.ID, nil
}
