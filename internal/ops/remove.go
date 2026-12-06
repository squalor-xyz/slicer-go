package ops

import (
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/ids"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/queries"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// `remove --reason` and `retire` mark an item obsolete and keep its id;
// `remove --purge` deletes it outright (Python ops.retire and ops.purge).

// PurgeResult is what a purge did and whether the id came back.
type PurgeResult struct {
	ID          string
	IDFreed     bool
	Reason      string
	FileRemoved bool
}

// guard refuses, with code state, a removal the item's dependents, slivers,
// discovered-from sources or done status block, unless force is set.
func guard(st *store.State, id, action string, force bool) error {
	reasons, err := queries.Blockers(st, id, action == "purge")
	if err != nil {
		return err
	}
	if len(reasons) > 0 && !force {
		return stateErr("state", "cannot %s %s: %s. Pass --force.", action, id, strings.Join(reasons, "; "))
	}
	return nil
}

// Retire marks an item obsolete, keeping its id and saying why. The id stays
// claimed and the row keeps rendering, because a commit or a review that cites
// it must still resolve to something that explains itself. The slice file
// moves to the retired folder and the history records the status change with
// the stripped reason as its note. A blank reason is refused, as is a project
// with no retired status, and a blocked item without force.
func Retire(st *store.State, id, reason string, force bool) (*model.Item, error) {
	reason = pytext.Strip(reason)
	if reason == "" {
		return nil, stateErr("state", "retiring needs a reason; pass --reason")
	}
	cfg := st.Config
	if err := noStatusRole(cfg.RetiredStatus, "retired", "retired_status"); err != nil {
		return nil, err
	}
	if err := guard(st, id, "retire", force); err != nil {
		return nil, err
	}
	it, err := requireItem(st.Index, id)
	if err != nil {
		return nil, err
	}
	previous := it.Status
	it.Reason = reason
	if err := moveTo(st, it, cfg.RetiredStatus); err != nil {
		return nil, err
	}
	if err := commit(st, []change{{id, "retire", previous, it.Status, it.Reason}}, ""); err != nil {
		return nil, err
	}
	return it, nil
}

// Purge deletes an item outright, for something that should never have
// existed. The id is only reclaimed (next_id lowered to its number) when this
// was the last one allocated and nothing refers to it: an id that was
// published would otherwise make an old citation resolve to the wrong slice,
// so any other id stays burned. The index is saved first and the slice file
// deleted second, so a crash between leaves at worst an orphan file, never an
// index naming a slice that is gone; under a staged mutation the delete waits
// until the render succeeded. The history records the status the item had and
// the reason for the id's fate.
func Purge(st *store.State, id string, force bool) (*PurgeResult, error) {
	if err := guard(st, id, "purge", force); err != nil {
		return nil, err
	}
	it, err := requireItem(st.Index, id)
	if err != nil {
		return nil, err
	}
	status := it.Status
	path := st.FindSliceFile(id)

	kept := st.Index.Items[:0:0]
	for _, other := range st.Index.Items {
		if other.ID != id {
			kept = append(kept, other)
		}
	}
	st.Index.Items = kept

	freed, why := queries.ReclaimCheck(st, id)
	if freed {
		number, _ := ids.ParseID(id, st.Index.IDPrefix)
		st.Index.NextID = number
	}
	if err := st.SaveIndex(); err != nil {
		return nil, err
	}
	removed := false
	if path != "" {
		if err := st.DeleteFile(path); err != nil {
			return nil, err
		}
		removed = true
	}
	if err := Record(st, id, "purge", status, "", why, ""); err != nil {
		return nil, err
	}
	return &PurgeResult{ID: id, IDFreed: freed, Reason: why, FileRemoved: removed}, nil
}
