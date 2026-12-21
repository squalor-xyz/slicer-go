package ops

import (
	"reflect"

	"github.com/squalor-xyz/slicer-go/internal/ids"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// RenumberPair is a provisional id and the official id that replaces it.
type RenumberPair struct{ From, To string }

// RenumberResult lists the renumbered items' pairs in index order.
type RenumberResult struct{ Renumbered []RenumberPair }

// renumberPlan is one item's slice as it was read, as renumber rewrites it, and
// the item's readiness after the rewrite.
type renumberPlan struct {
	oldID, newID  string
	oldPath       string // the slice file under oldID, "" when there is none
	before, after *model.Slice
	ready         bool   // the item's digest matched its spec before the rewrite
	digest        string // the digest of after, set when ready
}

// Renumber gives each provisional id (ids.IsProvisional) the next free official
// id, in index order, and rewrites the references to it inside .slicer/ that
// are listed here, as whole-id mentions (ids.RewriteMentions). Rewritten: the
// index's id, dependency, parent and discovered-from fields by exact lookup;
// the item titles, short titles, reasons, readiness notes, findings, trees, note
// texts and note retraction reasons; and the slices' id, file name, title, lead,
// section headings and bodies, notes, boundary, depends, findings and trees
// notes. Everything else keeps the old id, among it the goals, non-goals,
// preamble, epilogue, catalog, release target headings, intros and outros. An
// item that was ready keeps its readiness: its digest is re-stamped to the
// rewritten spec. Each renumbered item gets one "renumber" history line, and the
// existing history is left as it is. Ids outside .slicer/ keep the provisional
// id.
//
// The ids come from ids.Allocate above IDFloor, so sibling worktrees' counters
// are skipped. With dryRun the pairs are returned and nothing changes. Every
// slice is read before anything is written, so an unreadable one refuses the
// renumber first. The caller holds the project lock.
func Renumber(st *store.State, dryRun bool) (*RenumberResult, error) {
	result := &RenumberResult{Renumbered: []RenumberPair{}}
	var provisional []string
	for n := range st.Index.Items {
		if id := st.Index.Items[n].ID; ids.IsProvisional(st.Index, id) {
			provisional = append(provisional, id)
		}
	}
	if len(provisional) == 0 {
		return result, nil
	}
	// Allocate on a copy, so a dry run leaves next_id where it is.
	next := *st.Index
	floor := IDFloor(st)
	renames := map[string]string{}
	for _, old := range provisional {
		id, err := ids.Allocate(&next, nil, floor)
		if err != nil {
			return nil, err
		}
		renames[old] = id
		result.Renumbered = append(result.Renumbered, RenumberPair{From: old, To: id})
	}

	planAt := make([]*renumberPlan, len(st.Index.Items))
	for n := range st.Index.Items {
		it := &st.Index.Items[n]
		if !it.HasSlice {
			continue
		}
		before, ok, err := st.Slices.Get(it.ID)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		plan := &renumberPlan{oldID: it.ID, newID: renamedID(it.ID, renames), oldPath: st.FindSliceFile(it.ID),
			before: before, after: renumberSlice(before, renames)}
		if it.Readiness != nil && it.Readiness.Digest == model.SpecDigest(before) {
			plan.ready = true
			plan.digest = model.SpecDigest(plan.after)
		}
		planAt[n] = plan
	}
	if dryRun {
		return result, nil
	}

	// The index goes first: slice files are placed by their item's status, and
	// the new ids must be in it when they are.
	st.Index.NextID = next.NextID
	for n := range st.Index.Items {
		it := &st.Index.Items[n]
		if p := planAt[n]; p != nil && p.ready {
			it.Readiness.Digest = p.digest
		}
		it.ID = renamedID(it.ID, renames)
		it.Parent = renamedID(it.Parent, renames)
		it.DiscoveredFrom = renamedID(it.DiscoveredFrom, renames)
		for d := range it.DependsOn {
			it.DependsOn[d] = renamedID(it.DependsOn[d], renames)
		}
		it.Title = ids.RewriteMentions(it.Title, renames)
		if short, ok := it.ShortTitle.(jsonio.String); ok {
			it.ShortTitle = jsonio.String(ids.RewriteMentions(string(short), renames))
		}
		it.Reason = ids.RewriteMentions(it.Reason, renames)
		if it.Readiness != nil {
			it.Readiness.Note = ids.RewriteMentions(it.Readiness.Note, renames)
		}
		// syncSlice copies these onto the slice's FindingsNote and TreesNote,
		// so they follow the rewrite too.
		if findings, ok := it.Findings.(jsonio.String); ok {
			it.Findings = jsonio.String(ids.RewriteMentions(string(findings), renames))
		}
		for tree := range it.Trees {
			it.Trees[tree] = ids.RewriteMentions(it.Trees[tree], renames)
		}
		for r := range it.NoteRecords {
			it.NoteRecords[r].Text = ids.RewriteMentions(it.NoteRecords[r].Text, renames)
			it.NoteRecords[r].RetractedReason = ids.RewriteMentions(it.NoteRecords[r].RetractedReason, renames)
		}
	}
	for _, p := range planAt {
		if p == nil {
			continue
		}
		if p.newID != p.oldID {
			if p.oldPath != "" {
				dst, err := st.SlicePath(p.newID)
				if err != nil {
					return nil, err
				}
				if err := st.MoveSlice(p.oldPath, dst); err != nil {
					return nil, err
				}
			}
			if _, err := st.Slices.Delete(p.oldID); err != nil {
				return nil, err
			}
		}
		if p.newID != p.oldID || !reflect.DeepEqual(p.before, p.after) {
			if _, err := st.SaveSlice(p.after); err != nil {
				return nil, err
			}
		}
	}
	if err := st.SaveIndex(); err != nil {
		return nil, err
	}
	for _, pair := range result.Renumbered {
		if err := Record(st, pair.To, "renumber", pair.From, pair.To, "", ""); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// renamedID returns id's official id when renumber gives id one, else id.
func renamedID(id string, renames map[string]string) string {
	if to, ok := renames[id]; ok {
		return to
	}
	return id
}

// renumberSlice returns a copy of sl with its id mapped by renames and its
// texts rewritten as whole-id mentions. A nil list stays nil, so an unchanged
// slice compares equal to its copy.
func renumberSlice(sl *model.Slice, renames map[string]string) *model.Slice {
	out := *sl
	out.ID = renamedID(sl.ID, renames)
	out.Title = ids.RewriteMentions(sl.Title, renames)
	out.Lead = rewriteTexts(sl.Lead, renames)
	out.Notes = rewriteTexts(sl.Notes, renames)
	out.Boundary = ids.RewriteMentions(sl.Boundary, renames)
	out.FindingsNote = ids.RewriteMentions(sl.FindingsNote, renames)
	out.TreesNote = ids.RewriteMentions(sl.TreesNote, renames)
	if sl.DependsNote != nil {
		text := ids.RewriteMentions(*sl.DependsNote, renames)
		out.DependsNote = &text
	}
	if sl.Sections != nil {
		out.Sections = make([]model.Section, len(sl.Sections))
		for n, s := range sl.Sections {
			out.Sections[n] = model.Section{Heading: ids.RewriteMentions(s.Heading, renames), Body: ids.RewriteMentions(s.Body, renames)}
		}
	}
	return &out
}

// rewriteTexts returns list with each text rewritten, a nil list staying nil.
func rewriteTexts(list []string, renames map[string]string) []string {
	if list == nil {
		return nil
	}
	out := make([]string, len(list))
	for n, text := range list {
		out[n] = ids.RewriteMentions(text, renames)
	}
	return out
}
