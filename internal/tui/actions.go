package tui

// What the keys change. Every write goes through the same ops the CLI calls.

import (
	"bytes"
	"slices"
	"strconv"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/outline"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

const (
	severityInfo    = "info"
	severitySuccess = "success"
	severityError   = "error"
)

// result is what an action reports back to the view.
type result struct {
	message, severity string
	edit              *entry // open the editor on this
	retract           *entry // ask why this note is retracted
}

func info(message string) result    { return result{message: message, severity: severityInfo} }
func success(message string) result { return result{message: message, severity: severitySuccess} }
func failed(err error) result       { return result{message: err.Error(), severity: severityError} }

const proseRefusal = "that key applies to a slice, not to a prose block"

// write runs one mutation under the project lock, on state read after the lock
// was taken, so changes made elsewhere to other items and fields are kept. An
// editor save still replaces the text it edited, even if that text changed
// meanwhile. A held lock is reported at once: the view must not freeze waiting
// for it. op calls begin before its first write; a call that turns out to
// change nothing does not.
func (m *Model) write(op func(st *store.State, begin func() error) (result, error)) result {
	release, err := store.ProjectLock(m.root, 0)
	if err != nil {
		return failed(err)
	}
	defer release()
	vcs.ClearCache()
	st, err := store.Load(m.root)
	if err != nil {
		return failed(err)
	}
	healed := ""
	res, err := op(st, func() error {
		if err := vcs.RequireNoMerge(st.Root); err != nil {
			return err
		}
		healed = healRender(st)
		return nil
	})
	if err != nil {
		res = failed(err)
		// A refused op may have changed the state it was given.
		if fresh, loadErr := store.Load(m.root); loadErr == nil {
			st = fresh
		}
	}
	m.st = st
	if healed != "" {
		res.message += "; " + healed
	}
	return res
}

// healRender regenerates a stale or conflicted render, as every locked CLI
// write does first. It returns the status line text, "" when the render was
// current. A render that cannot be written is a warning, not a refusal.
func healRender(st *store.State) string {
	if !isDir(st.RenderDir()) {
		return ""
	}
	failure := func(err error) string {
		return "could not regenerate the stale render: " + err.Error() + "; press r"
	}
	expected, err := render.Plan(st)
	if err != nil {
		return failure(err)
	}
	diff, err := render.Compare(expected, st.RenderDir())
	if err != nil {
		return failure(err)
	}
	if !diff.Stale() {
		return ""
	}
	healed, err := render.WriteAtomic(expected, st.RenderDir(), diff)
	if err != nil {
		return failure(err)
	}
	slices.Sort(healed)
	return "regenerated stale render files before this write: " + strings.Join(healed, ", ")
}

// renderDrifted reports whether the render differs from what `r` would write.
// A plan or read that fails counts: the render cannot be confirmed current.
func renderDrifted(st *store.State) bool {
	expected, err := render.Plan(st)
	if err != nil {
		return true
	}
	diff, err := render.Compare(expected, st.RenderDir())
	return err != nil || diff.Stale()
}

// act applies an action to the selected row.
func (m *Model) act(action, target string) result {
	switch action {
	case "edit":
		available := entries(m.st, target)
		switch {
		case len(available) == 0:
			return info("nothing to edit here")
		case isProse(m.st, target):
			return editing(available[0])
		case m.focusRight && m.entryAt < len(available):
			return editing(available[m.entryAt])
		}
		return info("select a field or section with tab, then press e")
	case "add":
		return result{message: "type a title, save to add (empty cancels)", severity: severityInfo,
			edit: &entry{kind: newItemEntry, name: "new item"}}
	case "render":
		return m.render()
	}
	if isProse(m.st, target) {
		return info(proseRefusal)
	}
	return m.write(func(st *store.State, begin func() error) (result, error) {
		return itemAction(st, begin, action, target)
	})
}

func editing(chosen entry) result {
	return result{message: "editing " + chosen.name, severity: severityInfo, edit: &chosen}
}

func (m *Model) render() result {
	release, err := store.ProjectLock(m.root, 0)
	if err != nil {
		return failed(err)
	}
	defer release()
	st, err := store.Load(m.root)
	if err != nil {
		return failed(err)
	}
	m.st = st
	return writeRender(st)
}

// writeRender writes the render of st; the caller holds the project lock.
func writeRender(st *store.State) result {
	expected, err := render.Plan(st)
	if err != nil {
		return failed(err)
	}
	diff, err := render.Compare(expected, st.RenderDir())
	if err != nil {
		return failed(err)
	}
	written, err := render.Write(expected, st.RenderDir(), diff)
	if err != nil {
		return failed(err)
	}
	message := "rendered " + strconv.Itoa(len(written)) + " file(s)"
	if len(written) > 0 {
		return success(message)
	}
	return info(message)
}

// itemAction is a key that changes one item.
func itemAction(st *store.State, begin func() error, action, target string) (result, error) {
	var at int
	for at = 0; at < len(st.Index.Items) && st.Index.Items[at].ID != target; at++ {
	}
	if at == len(st.Index.Items) {
		return info("no item selected"), nil
	}
	it := &st.Index.Items[at]
	one := []string{target}
	// run begins the write and reports success only when changed says so.
	run := func(message string, op func() error, changed func() bool) (result, error) {
		if err := begin(); err != nil {
			return result{}, err
		}
		if err := op(); err != nil {
			return result{}, err
		}
		if changed != nil && !changed() {
			return info(message), nil
		}
		return success(message), nil
	}
	previous, held := it.Status, it.ClaimOwner != ""
	moved := func() bool { return st.Index.Get(target).Status != previous }
	move := func(message string, before, after *string, to *int) (result, error) {
		return run(message, func() error {
			_, err := ops.Move(st, target, before, after, to)
			return err
		}, nil)
	}
	switch action {
	case "start":
		return run(target+" started", func() error { _, err := ops.Start(st, one, "", ""); return err }, moved)
	case "done":
		return run(target+" done", func() error { _, err := ops.Done(st, one, "", ""); return err }, moved)
	case "park":
		return run(target+" parked", func() error { _, err := ops.Park(st, one, ""); return err }, moved)
	case "unpark":
		return run(target+" reopened", func() error { _, err := ops.Unpark(st, one, ""); return err }, moved)
	case "release":
		message := target + " released"
		if !held {
			message = target + " has no claim"
		}
		return run(message, func() error { _, err := ops.Release(st, one, ""); return err },
			func() bool { return held })
	case "reorder_down":
		if at+1 < len(st.Index.Items) {
			return move(target+" moved down", nil, &st.Index.Items[at+1].ID, nil)
		}
		return info("already last"), nil
	case "reorder_up":
		if at > 0 {
			return move(target+" moved up", &st.Index.Items[at-1].ID, nil, nil)
		}
		return info("already first"), nil
	case "reorder_top":
		if at > 0 {
			first := 1
			return move(target+" moved to top", nil, nil, &first)
		}
		return info("already first"), nil
	case "promote":
		return run(target+" promoted", func() error {
			_, err := ops.Promote(st, target, ops.PromoteOptions{})
			return err
		}, nil)
	}
	return result{}, nil
}

// moveTo moves the selected item to a typed position.
func (m *Model) moveTo(target, text string) result {
	to, err := strconv.Atoi(text)
	if err != nil {
		return failed(err)
	}
	return m.write(func(st *store.State, begin func() error) (result, error) {
		for n, it := range st.Index.Items {
			if it.ID == target && n+1 == to {
				return info("already at " + text), nil
			}
		}
		if err := begin(); err != nil {
			return result{}, err
		}
		landed, err := ops.Move(st, target, nil, nil, &to)
		if err != nil {
			return result{}, err
		}
		return success(target + " moved to " + strconv.Itoa(landed)), nil
	})
}

// noteWrite is what the note prompt does with its text.
func (m *Model) noteWrite(action, target, noteID, text string) result {
	return m.write(func(st *store.State, begin func() error) (result, error) {
		if err := begin(); err != nil {
			return result{}, err
		}
		one := []string{target}
		var message string
		var err error
		switch action {
		case "retract":
			_, err = ops.RetractNote(st, target, noteID, text, nil)
			message = "note retracted; press r to render"
		case "handoff":
			_, err = ops.Handoff(st, one, "", text)
			message = target + " handed off for review"
		case "reject":
			_, err = ops.Reject(st, one, text, "", "")
			message = target + " rejected"
		}
		return success(message), err
	})
}

// apply stores what the editor saved. A nil body means the editor failed.
func (m *Model) apply(request entry, body *string) result {
	switch {
	case body == nil:
		return result{message: "editor exited non-zero; nothing changed", severity: severityError}
	case *body == request.body:
		return info(request.name + " unchanged")
	}
	text, target := *body, request.target
	blank := pytext.Strip(text) == ""
	return m.write(func(st *store.State, begin func() error) (result, error) {
		// run begins the write and then makes it.
		run := func(res result, op func() error) (result, error) {
			if err := begin(); err != nil {
				return result{}, err
			}
			return res, op()
		}
		updated := success("updated " + request.name + "; press r to render")
		switch request.kind {
		case newItemEntry:
			if blank {
				return info("cancelled"), nil
			}
			if err := begin(); err != nil {
				return result{}, err
			}
			it, err := ops.Add(st, pytext.Strip(text), ops.AddOptions{IDFloor: ops.IDFloor(st)})
			if err != nil {
				return result{}, err
			}
			return success("added " + it.ID), nil
		case proseEntry:
			return run(updated, func() error { return ops.EditProse(st, target, text) })
		case leadEntry:
			// The blank-line split `edit --lead` uses; an empty body clears it.
			return run(updated, func() error {
				_, err := ops.EditLead(st, target, outline.Blocks(strings.Split(text, "\n")))
				return err
			})
		case boundaryEntry:
			return run(updated, func() error { _, err := ops.EditBoundary(st, target, text); return err })
		case sectionEntry:
			return run(updated, func() error {
				_, err := ops.EditSection(st, target, request.name, text, false)
				return err
			})
		case fieldEntry:
			return editField(st, begin, request, text)
		case noteEntry:
			if !blank {
				return run(success("updated note; press r to render"),
					func() error { return ops.SetNote(st, target, request.noteID, text) })
			}
			// An emptied note is retracted, never deleted: the reason comes
			// from the note prompt.
			if it := st.Index.Get(target); it != nil && slices.ContainsFunc(it.NoteRecords,
				func(n model.NoteRecord) bool { return n.ID == request.noteID && n.Retracted() }) {
				return result{message: "note already retracted; nothing changed", severity: severityError}, nil
			}
			return result{message: "give a reason to retract the note", severity: severityInfo, retract: &request}, nil
		case newNoteEntry:
			if blank {
				return info("cancelled"), nil
			}
			return run(success("added note; press r to render"), func() error {
				_, err := ops.AddNote(st, target, text, nil, "", "")
				return err
			})
		}
		return result{}, nil
	})
}

// itemBytes is an item as stored, to tell whether an edit changed it.
func itemBytes(st *store.State, id string) []byte {
	it := st.Index.Get(id)
	if it == nil {
		return nil
	}
	b, err := jsonio.EncodeCompact(it.ToDict())
	if err != nil {
		return nil
	}
	return b
}

func editField(st *store.State, begin func() error, request entry, text string) (result, error) {
	f := fields[slices.IndexFunc(fields, func(f field) bool { return f.label == request.name })]
	value, err := f.parse(f.key, text)
	if err != nil {
		return result{}, err
	}
	before := itemBytes(st, request.target)
	if err := begin(); err != nil {
		return result{}, err
	}
	if _, err := ops.SetFieldsMany(st, []string{request.target}, []ops.Field{{Key: f.key, Value: value}}, nil, nil); err != nil {
		return result{}, err
	}
	if bytes.Equal(before, itemBytes(st, request.target)) {
		return info(request.name + " unchanged"), nil
	}
	return success("updated " + request.name + "; press r to render"), nil
}
